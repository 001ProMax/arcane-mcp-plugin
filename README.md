# Arcane MCP Plugin

A native Arcane plugin that exposes the instance's OpenAPI operations as Model Context Protocol (MCP) tools over Streamable HTTP.

**No need to keep the MCP plugin in step with the API.** This plugin is built on Arcane's built-in OpenAPI document: it reads the running instance's `/api/openapi.json` at runtime and projects it into MCP tools, rather than hard-coding a fixed set of operations. When Arcane adds, changes or removes endpoints, the exposed tools follow automatically, so the plugin does not need to be updated and redeployed for every Arcane API change. Only the small MCP translation layer is versioned here; the API surface itself always comes straight from Arcane.

## MCP Architecture

Choose the exposed tool surface with `toolSurface`:

| Value | Tools |
| --- | --- |
| `dynamic` (default) | `arcane_find_action` and `arcane_execute_action`, which cover every operation through search and execution. |
| `meta` | One `arcane_<domain>` tool per API domain. |
| `individual` | One `arcane_<domain>_<operation>` tool per API operation. |

State-changing actions (anything other than `GET`, `HEAD` or `OPTIONS`) require `confirm=true`. JSON, multipart and URL-encoded request bodies are supported, and binary responses are returned as Base64 together with their content type.

Authentication: the plugin stores no credentials — each MCP request must present an Arcane API key via `X-Api-Key` or `Authorization: Bearer ...`, which the plugin forwards (without retaining it) so access is limited to that key's permissions. `/mcp` is an approved public route that relies on this key, so requests without one get `401`. The OpenAPI document is read once, unauthenticated, from `/api/openapi.json`.

## Configure

The plugin reads `arcaneBaseURL` from its `config` to fetch `/api/openapi.json`; a Store/registry install does not set it. Add a `config` block under the plugin ID in `/app/data/plugins.yaml`:

```yaml
plugins:
  arcane-mcp:
    enabled: true
    publicRoutes:
      - /mcp
    config:
      arcaneBaseURL: http://127.0.0.1:3552
```

`arcaneBaseURL` is the required manager URL reachable from inside the Arcane container (usually `http://127.0.0.1:3552`). On the manager, `config` changes apply within about a minute without a restart.

`toolSurface` is optional and selects the exposed tools:

| Value | Tools |
| --- | --- |
| `dynamic` (default) | `arcane_find_action` and `arcane_execute_action` — search, then execute any operation. |
| `meta` | One `arcane_<domain>` tool per API domain. |
| `individual` | One `arcane_<domain>_<operation>` tool per API operation. |

## Installation

### Install from Plugin Registry

The `Release` workflow publishes `index.json` and a combined `arcane-mcp-<version>.zip` that contains every target, so the repository itself is a valid Arcane plugin registry:

1. In Arcane, open **Manage Registries → Add Registry** and enter this registry index:

   ```text
   https://github.com/001ProMax/arcane-mcp-plugin/releases/latest/download/index.json
   ```

2. Install **Arcane MCP** from the plugin store (a single plugin, so the install review opens directly) and approve `/mcp` as a public route.

Arcane selects the matching `bin/<os>-<arch>` from the combined package for each host, and later releases appear as updates. To install without a registry, upload a per-platform ZIP from the release page instead.

### Manual Installation

1. In Arcane, open **Plugins → Store → Upload ZIP**.
2. Select a release archive — the combined `arcane-mcp-<version>.zip`, or a per-platform `arcane-mcp-<target>-<version>.zip` — and install it.

### Build from Source

Build a package with the official Arcane CLI (the source stores no version; the build reads it from `ARCANE_PLUGIN_VERSION`), then upload it via **Plugins → Store → Upload ZIP**:

```sh
ARCANE_PLUGIN_VERSION=<version> arcane-cli plugin build . --target linux-amd64 -o "release/arcane-mcp-linux-amd64-<version>.zip"
```

Set `--target` to your host (for example `linux-amd64`, `linux-arm64`, `darwin-arm64`).

## Connect an MCP Client

Add the `/mcp` endpoint as a Streamable HTTP MCP server and send the Arcane API key as `X-Api-Key`:

```
https://<ARCANE_HOST>/api/plugins/arcane-mcp/mcp
```

Quick check without an MCP client:

```sh
curl -s https://<ARCANE_HOST>/api/plugins/arcane-mcp/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H 'X-Api-Key: YOUR_ARCANE_API_KEY' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

Keep the key only in the client config and use HTTPS on untrusted networks.

## Development

See [`DEV.md`](DEV.md).

## References

- [jmrplens/arcane-mcp](https://github.com/jmrplens/arcane-mcp) — community MCP server for Arcane. This plugin follows its catalog-first approach of projecting one action catalog into the `dynamic`, `meta` and `individual` surfaces, but builds the catalog from the running instance instead of generating it at build time.
- [Arcane plugin documentation](https://getarcane.app/docs/plugins)
- [Official MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk)

## License

Released under the [MIT License](LICENSE).
