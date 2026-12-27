package mcpserver

import (
	"net/http"
	"sort"
	"strings"

	"getarcane.dev/types/v3/plugin"
)

type routeHandler func(*Handler, http.ResponseWriter, *http.Request, plugin.Context)

type pluginRoute struct {
	Path    string
	Method  string
	Public  bool
	Handler routeHandler
}

// Keep route policy and dispatch in one registry. Mirror public routes in
// plugin.yaml.
var pluginRoutes = []pluginRoute{
	{Path: "/mcp", Method: http.MethodPost, Public: true, Handler: (*Handler).serveMCP},
}

type routeEntry struct {
	handlers map[string]routeHandler
	allow    string
}

var routeIndex = buildRouteIndex(pluginRoutes)

func buildRouteIndex(routes []pluginRoute) map[string]routeEntry {
	byPath := make(map[string][]pluginRoute, len(routes))
	for _, route := range routes {
		byPath[route.Path] = append(byPath[route.Path], route)
	}
	index := make(map[string]routeEntry, len(byPath))
	for path, handlers := range byPath {
		methods := make([]string, 0, len(handlers))
		lookup := make(map[string]routeHandler, len(handlers))
		for _, route := range handlers {
			methods = append(methods, route.Method)
			lookup[route.Method] = route.Handler
		}
		sort.Strings(methods)
		index[path] = routeEntry{handlers: lookup, allow: strings.Join(methods, ", ")}
	}
	return index
}

// PublicRoutes lists the paths that must be approved as public routes.
func PublicRoutes() []string {
	seen := make(map[string]bool, len(pluginRoutes))
	paths := make([]string, 0, len(pluginRoutes))
	for _, route := range pluginRoutes {
		if route.Public && !seen[route.Path] {
			seen[route.Path] = true
			paths = append(paths, route.Path)
		}
	}
	sort.Strings(paths)
	return paths
}

// ServeHTTP dispatches one request to the route registered for its path and
// method.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request, pctx plugin.Context) {
	entry, ok := routeIndex[r.URL.Path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	handler, ok := entry.handlers[r.Method]
	if !ok {
		w.Header().Set("Allow", entry.allow)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	handler(h, w, r, pctx)
}
