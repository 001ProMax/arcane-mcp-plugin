package main

import (
	"net/http"
	"os"
	"strings"

	"getarcane.dev/types/v3/plugin"
	"getarcane.dev/types/v3/plugin/web"
	"github.com/001ProMax/arcane-mcp-plugin/internal/mcpserver"
)

const pluginID = "arcane-mcp"

// pluginVersion is injected at build time through the ARCANE_PLUGIN_VERSION
// environment variable (the release tag), so no version is hard-coded in the
// source. Local builds fall back to "dev".
var pluginVersion = resolveVersion()

func resolveVersion() string {
	if version := strings.TrimSpace(os.Getenv("ARCANE_PLUGIN_VERSION")); version != "" {
		return version
	}
	return "dev"
}

func main() {
	handler := mcpserver.New(pluginID, pluginVersion)
	plugin.Register(plugin.Plugin{
		ID:      pluginID,
		Name:    "Arcane MCP",
		Version: pluginVersion,
		HTTP: web.Serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			handler.ServeHTTP(w, r, web.PluginContext(r))
		})),
		PublicRoutes: mcpserver.PublicRoutes(),
	})
}
