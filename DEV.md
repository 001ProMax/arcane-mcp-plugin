# Arcane MCP development notes

## Project layout

The plugin is a Go module. Only the entry point lives in the repository root;
every other package sits under `internal/` and is linked into the same binary.

```
.
├── main.go                  plugin registration (package main)
├── release/
│   ├── amd64/plugin.yaml    Arcane manifest for linux-amd64
│   └── arm64/plugin.yaml    Arcane manifest for linux-arm64
└── internal/
    ├── openapi/             reads and parses the Arcane OpenAPI document
    ├── catalog/             operation index, tool definitions and search
    ├── upstream/            request encoding and Arcane API calls
    └── mcpserver/           HTTP routes, surface cache, MCP server and dispatch
```

| File | Responsibility |
| --- | --- |
| `main.go` | Registers the plugin ID, version and HTTP handler. |
| `internal/openapi/spec.go` | Parses OpenAPI paths into operations and infers domains. |
| `internal/openapi/schema.go` | Expands local JSON Schema references. |
| `internal/openapi/fetch.go` | Fetches the OpenAPI document over HTTP. |
| `internal/catalog/catalog.go` | Builds the immutable index and the action search. |
| `internal/catalog/tools.go` | Converts operations into MCP tool definitions per surface. |
| `internal/upstream/upstream.go` | Encodes JSON/form/multipart bodies and calls the Arcane API. |
| `internal/mcpserver/handler.go` | HTTP entry, request context, surface cache and server build. |
| `internal/mcpserver/routes.go` | Route registry, method dispatch and public-route generation. |
| `internal/mcpserver/dispatch.go` | Routes tool calls per surface and applies the confirmation rule. |
| `internal/mcpserver/auth.go` | Reads the request-scoped API key from supported headers. |

Build with the Go toolchain from the module root. The plugin binary is a single
executable, so `internal/` packages do not change the package format.

## MCP catalog and tool surfaces

MCP protocol handling uses the official Go SDK at
`github.com/modelcontextprotocol/go-sdk/mcp`. Arcane's plugin SDK remains
responsible for plugin registration and HTTP route hosting, while the MCP SDK
owns sessions, JSON-RPC, protocol negotiation and tool registration. Keep a
single MCP implementation (`internal/mcpserver`) and do not add a second
hand-written JSON-RPC layer.

One in-memory catalog is built from the installed Arcane instance's OpenAPI
document. There is no hand-maintained operation list or fixed domain list.
The plugin projects that catalog into three selectable MCP tool surfaces via
`plugins.<id>.config.toolSurface`:

| Value | Tool list | Dispatch |
| --- | --- | --- |
| `dynamic` (default) | `arcane_find_action`, `arcane_execute_action` | Search by CLI-style terms, then execute the exact OpenAPI operation ID. |
| `meta` | One generated `arcane_<domain>` tool per inferred domain | Select an operation ID from that tool's action enum and pass its arguments in `params`. |
| `individual` | One generated `arcane_<domain>_<operation>` tool per OpenAPI operation | Call the operation-specific tool with its generated input schema. |

Domain inference uses the first OpenAPI operation tag when present. Otherwise
it uses the first meaningful route segment after `/api/`, falling back to the
first meaningful route segment. Every operation must resolve to a domain; an
unclassifiable operation fails catalog construction instead of being hidden
under an `other` bucket. Missing operation IDs use the deterministic method
and route fallback already used by `parseOperations`.

All three surfaces share action IDs, parameter schemas, the API dispatcher and
the confirmation rule. A state-changing action requires `confirm: true`; Arcane
still enforces permissions using the API key on that request. OpenAPI does not
reliably identify semantic destructive risk, so the rule treats every operation
whose method is not the safe, idempotent `GET`, `HEAD` or `OPTIONS` as a state
change. This keeps read-only probes such as `HEAD /system/health` callable
without a confirmation prompt.

## OpenAPI loading and memory

The native plugin process stays alive while enabled. The first authenticated
MCP request loads `/api/openapi.json` without forwarding the request key,
parses it into one in-memory catalog, and builds only the configured
`toolSurface`. A failed request is returned clearly and is not cached, so the
next MCP request can retry.

The raw OpenAPI document is decoded from the response body and discarded once
the catalog is built. The process retains the parsed catalog, its operation
indexes and schemas, and the generated definitions for the active surface
only. Definitions for inactive surfaces are not constructed or cached. The
same catalog and active tool definitions are reused across MCP requests;
JSON-RPC response encoding still allocates response bytes.

No API key, raw document or catalog is written to disk. Each API operation
continues to use the API key from that MCP request. Updating the Arcane
container changes its OpenAPI document; restarting the plugin reloads it and
rebuilds the active surface. There is no TTL or runtime refresh mechanism.

Avoid moving this work into the plugin's `Run` hook. Arcane starts native
plugins before its own HTTP listener is up, so a startup fetch of
`/api/openapi.json` fails with connection refused and the plugin process is
killed. Loading on the first MCP request avoids that boot ordering, and the
OpenAPI route itself needs no API key.

`Handler` (`internal/mcpserver/handler.go`) holds one cached snapshot per
configuration, keyed by base URL and `toolSurface`:

- The snapshot carries the built `*mcp.Server`, its tool list and the catalog,
  and is read through an `atomic.Pointer`, so the hot path is lock free. It is
  rebuilt only when the base URL or `toolSurface` changes.
- The catalog is fetched once per base URL. Switching surface reuses the
  existing catalog and only rebuilds the tool definitions and server.

Because the MCP server is shared across requests, per-request values are
carried in the HTTP request context as `requestState` (Arcane plugin context
and API key) and read inside the tool handler. The SDK passes that context
through to handlers.

## Performance notes

The first request pays for the OpenAPI fetch and catalog build. Measured
against a live Arcane with 557 operations: catalog build about 53 ms.

Building an `mcp.Server` registers every tool, and `AddTool` re-marshals each
input schema, so building it per request was the dominant per-request cost.
Measured server construction cost, now paid once per surface instead of on
every request:

| Surface | Tools | Was per request |
| --- | --- | --- |
| `dynamic` | 2 | 0.06 ms |
| `meta` | 51 | 1.6 ms |
| `individual` | 557 | 25.2 ms |

Other hot-path choices: tool results are returned as SDK types directly
instead of being marshalled to `any` and re-parsed; dynamic tool arguments are
decoded straight from the raw JSON-RPC bytes; the `individual` surface removes
`confirm` from the already per-call argument map instead of copying it; HTTP
clients for Arcane calls and the OpenAPI fetch are shared so connections are
reused.

## Route maintenance

`routes.go` is the source of truth for route behavior. Each route entry declares
its path, HTTP method, whether it is public, and handler. The plugin's
`PublicRoutes` value is generated from those entries.

When adding or changing a route:

1. Add or update one entry in `pluginRoutes` in `routes.go`.
2. If it must bypass Arcane login, set `Public: true`; otherwise leave it
   protected. Public routes pass `Authorization` and `X-Api-Key` to the plugin.
3. Mirror the public path in both `release/<arch>/plugin.yaml` files under
   `publicRoutes`. Arcane requires
   each approved path to match the manifest declaration.
4. Update this table and the manifest's `publicRoutes`.
5. Rebuild and reinstall the package. Arcane may require a restart when package
   files change; YAML enablement/config changes are picked up separately.

Current routes:

| Method | Path | Purpose | Access |
| --- | --- | --- | --- |
| `POST` | `/mcp` | MCP Streamable HTTP JSON-RPC endpoint. | Public Arcane route; requires a request API key. |
| `GET` | `/mcp` | Explicitly returns `405` (`Allow: POST`); no SSE stream is offered. | Same path policy as above. |

## Credential flow

The plugin has no credential setting, environment variable, file or persistent
credential store. The MCP client supplies an Arcane API key in `X-Api-Key` or
`Authorization: Bearer ...`. The plugin reads that header for the current
request, forwards the same key to Arcane as `X-Api-Key`, and retains no
application-level copy after the request completes. Arcane remains responsible
for validating the key and enforcing its permissions.

The public `/mcp` route is therefore intentionally not anonymous: without a
client key it returns `401`. Use a least-privilege Arcane API key in the MCP
client configuration. Do not add API keys to plugin YAML, manifests, source,
logs or build artifacts.

## Build

```sh
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -o bin/linux-arm64 .
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o bin/linux-amd64 .
```

To produce an installable package locally, use the official Arcane CLI. The
source stores no version, so pass one through the environment, and build one
target per package:

```sh
ARCANE_PLUGIN_VERSION=<version> arcane-cli plugin build . --target linux-amd64 -o "dist/arcane-mcp-linux-amd64-<version>.zip"
```

MCP wire handling uses the official SDK. To verify a deployment, install and
enable the plugin, confirm `tools/list` matches the configured surface, then
search for and execute a harmless read-only action through an MCP client. A
`404` on `/api/plugins/arcane-mcp/mcp` means Arcane has not loaded the plugin
route yet.

## Arcane local installation

Arcane reads `/app/data/plugins.yaml` (or `.yml`) and
`/app/data/plugins/<id>/plugin.yaml` plus `bin/<os>-<arch>`. Missing plugin
settings leave the package disabled. Merge the example into the existing
settings file instead of replacing unrelated entries. No plugin credential is
needed; configure only `arcaneBaseURL`.

Public route approval is recorded in the Arcane install/settings flow and in
the package manifest. Check the Arcane install page before publishing or
reinstalling because a fresh install can require reviewing public routes again.

## References

- [Arcane plugins overview](https://getarcane.app/docs/plugins)
- [Arcane plugin installation and public routes](https://getarcane.app/docs/plugins/install)
- [Arcane plugin YAML configuration](https://getarcane.app/docs/plugins/configure)
- [Arcane plugin build guide](https://getarcane.app/docs/plugins/build)
- [Arcane plugin API](https://getarcane.app/docs/plugins/api)
- [Arcane API reference](https://getarcane.app/docs/reference/api)
- [MCP Streamable HTTP transport](https://modelcontextprotocol.io/specification/2025-03-26/basic/transports)
- [MCP authorization](https://modelcontextprotocol.io/specification/2025-03-26/basic/authorization)
- [Official MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)
- [jmrplens/arcane-mcp](https://github.com/jmrplens/arcane-mcp) — prior art: the catalog-first design behind the three tool surfaces. That project vendors the OpenAPI document and generates its catalog at build time, while this plugin builds the catalog from the live instance.
