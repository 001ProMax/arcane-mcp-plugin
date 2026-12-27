package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"getarcane.dev/types/v3/plugin"
	"github.com/001ProMax/arcane-mcp-plugin/internal/catalog"
	"github.com/001ProMax/arcane-mcp-plugin/internal/openapi"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxRequestBytes     = 8 << 20
	openAPITimeout      = 45 * time.Second
	defaultSurfaceValue = catalog.SurfaceDynamic
)

// requestState carries the per-request Arcane context into tool handlers. The
// MCP server is built once per surface, so handlers cannot close over these.
type requestState struct {
	pctx   plugin.Context
	apiKey string
}

type requestStateKey struct{}

// surfaceState is the immutable snapshot served to every MCP request for one
// OpenAPI base URL and tool surface. Building it is expensive (one OpenAPI
// fetch, catalog build and server registration), so it is built once and read
// through an atomic pointer afterwards.
type surfaceState struct {
	key     string
	catalog *catalog.Catalog
	server  *mcp.Server
}

// Handler serves the plugin's MCP endpoint and owns the per-configuration cache
// of the built server.
type Handler struct {
	id         string
	version    string
	streamable *mcp.StreamableHTTPHandler
	active     atomic.Pointer[surfaceState]
	mu         sync.Mutex
}

// New returns a handler that reports the given plugin identity to MCP clients.
func New(id, version string) *Handler {
	h := &Handler{id: id, version: version}
	h.streamable = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		if state := h.active.Load(); state != nil {
			return state.server
		}
		return nil
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return h
}

func (h *Handler) serveMCP(w http.ResponseWriter, r *http.Request, pctx plugin.Context) {
	apiKey := RequestAPIKey(r)
	if apiKey == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if _, err := h.ensureSurface(r.Context(), pctx); err != nil {
		http.Error(w, "could not load Arcane OpenAPI: "+err.Error(), http.StatusBadGateway)
		return
	}
	r = r.WithContext(context.WithValue(r.Context(), requestStateKey{}, requestState{pctx: pctx, apiKey: apiKey}))
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBytes)
	h.streamable.ServeHTTP(w, r)
}

func surfaceKey(pctx plugin.Context) string {
	return strings.TrimRight(configString(pctx.Config, "arcaneBaseURL"), "/") + "|" + configSurface(pctx.Config)
}

// ensureSurface returns the cached snapshot for this configuration, building it
// on first use. It is rebuilt only when the base URL or surface changes.
func (h *Handler) ensureSurface(ctx context.Context, pctx plugin.Context) (*surfaceState, error) {
	key := surfaceKey(pctx)
	if state := h.active.Load(); state != nil && state.key == key {
		return state, nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if state := h.active.Load(); state != nil && state.key == key {
		return state, nil
	}
	surface := configSurface(pctx.Config)
	if err := catalog.ValidateSurface(surface); err != nil {
		return nil, err
	}
	c, err := h.buildCatalog(ctx, pctx)
	if err != nil {
		return nil, err
	}
	tools, err := catalog.ToolsForSurface(c, surface)
	if err != nil {
		return nil, err
	}
	state := &surfaceState{key: key, catalog: c}
	state.server = h.newServer(c, surface, tools)
	h.active.Store(state)
	return state, nil
}

// buildCatalog fetches and indexes the OpenAPI document for this base URL.
// Other surfaces for the same base URL reuse the catalog from the cached
// snapshot instead of fetching it again.
func (h *Handler) buildCatalog(ctx context.Context, pctx plugin.Context) (*catalog.Catalog, error) {
	base := strings.TrimRight(configString(pctx.Config, "arcaneBaseURL"), "/")
	if cached := h.catalogFor(base); cached != nil {
		return cached, nil
	}
	loadCtx, cancel := context.WithTimeout(ctx, openAPITimeout)
	defer cancel()
	operations, err := openapi.Fetch(loadCtx, base)
	if err != nil {
		return nil, err
	}
	return catalog.Build(operations)
}

// catalogFor returns the catalog cached for a base URL, if any surface has
// already built one.
func (h *Handler) catalogFor(base string) *catalog.Catalog {
	state := h.active.Load()
	if state == nil || state.catalog == nil {
		return nil
	}
	if strings.SplitN(state.key, "|", 2)[0] == base {
		return state.catalog
	}
	return nil
}

// newServer registers every tool of one surface once. Handlers read the Arcane
// context and API key from the request context because the server is shared
// across requests.
func (h *Handler) newServer(c *catalog.Catalog, surface string, tools []catalog.Tool) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: h.id, Version: h.version}, nil)
	for _, spec := range tools {
		name := spec.Name
		server.AddTool(&mcp.Tool{Name: name, Description: spec.Description, InputSchema: spec.InputSchema},
			func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				state, ok := ctx.Value(requestStateKey{}).(requestState)
				if !ok {
					return nil, errors.New("missing request state")
				}
				var raw json.RawMessage
				if req.Params != nil {
					raw = req.Params.Arguments
				}
				return callTool(ctx, state.pctx, state.apiKey, c, surface, name, raw), nil
			})
	}
	return server
}

func configString(config map[string]any, key string) string {
	if config == nil {
		return ""
	}
	value, _ := config[key].(string)
	return strings.TrimSpace(value)
}

func configSurface(config map[string]any) string {
	surface := strings.ToLower(configString(config, "toolSurface"))
	if surface == "" {
		return defaultSurfaceValue
	}
	return surface
}
