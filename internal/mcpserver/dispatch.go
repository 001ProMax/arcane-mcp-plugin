package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"

	"getarcane.dev/types/v3/plugin"
	"github.com/001ProMax/arcane-mcp-plugin/internal/catalog"
	"github.com/001ProMax/arcane-mcp-plugin/internal/openapi"
	"github.com/001ProMax/arcane-mcp-plugin/internal/upstream"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// callTool routes one MCP tool call to the matching surface handler.
func callTool(ctx context.Context, pctx plugin.Context, apiKey string, c *catalog.Catalog, surface, name string, raw json.RawMessage) *mcp.CallToolResult {
	switch surface {
	case catalog.SurfaceDynamic:
		return callDynamicTool(ctx, pctx, apiKey, c, name, raw)
	case catalog.SurfaceMeta:
		return callMetaTool(ctx, pctx, apiKey, c, name, raw)
	case catalog.SurfaceIndividual:
		return callIndividualTool(ctx, pctx, apiKey, c, name, raw)
	default:
		return errorResult(catalog.ValidateSurface(surface).Error())
	}
}

func callDynamicTool(ctx context.Context, pctx plugin.Context, apiKey string, c *catalog.Catalog, name string, raw json.RawMessage) *mcp.CallToolResult {
	switch name {
	case "arcane_find_action":
		var input struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := unmarshalArguments(raw, &input); err != nil {
			return errorResult(err.Error())
		}
		if strings.TrimSpace(input.Query) == "" {
			return errorResult("arcane_find_action requires a non-empty query")
		}
		return textResult(c.Find(input.Query, input.Limit))
	case "arcane_execute_action":
		var input struct {
			ActionID  string         `json:"actionId"`
			Arguments map[string]any `json:"arguments"`
			Confirm   bool           `json:"confirm"`
		}
		if err := unmarshalArguments(raw, &input); err != nil {
			return errorResult(err.Error())
		}
		if input.ActionID == "" {
			return errorResult("arcane_execute_action requires actionId and arguments")
		}
		return executeAction(ctx, pctx, apiKey, c, input.ActionID, input.Arguments, input.Confirm)
	default:
		return errorResult("unknown tool for dynamic surface")
	}
}

func callMetaTool(ctx context.Context, pctx plugin.Context, apiKey string, c *catalog.Catalog, name string, raw json.RawMessage) *mcp.CallToolResult {
	domain, ok := c.DomainByTool[name]
	if !ok {
		return errorResult("unknown tool for meta surface")
	}
	var input struct {
		Action  string         `json:"action"`
		Params  map[string]any `json:"params"`
		Confirm bool           `json:"confirm"`
	}
	if err := unmarshalArguments(raw, &input); err != nil {
		return errorResult(err.Error())
	}
	if input.Action == "" {
		return errorResult("domain tool requires action and params")
	}
	index, exists := c.ByID[input.Action]
	if !exists || c.Operations[index].Domain != domain {
		return errorResult("actionId does not belong to tool domain " + domain)
	}
	return executeOperation(ctx, pctx, apiKey, c.Operations[index], input.Params, input.Confirm)
}

func callIndividualTool(ctx context.Context, pctx plugin.Context, apiKey string, c *catalog.Catalog, name string, raw json.RawMessage) *mcp.CallToolResult {
	index, ok := c.ByToolName[name]
	if !ok {
		return errorResult("unknown tool for individual surface")
	}
	var args map[string]any
	if err := unmarshalArguments(raw, &args); err != nil {
		return errorResult(err.Error())
	}
	if args == nil {
		args = map[string]any{}
	}
	confirm, _ := args["confirm"].(bool)
	delete(args, "confirm")
	return executeOperation(ctx, pctx, apiKey, c.Operations[index], args, confirm)
}

func executeAction(ctx context.Context, pctx plugin.Context, apiKey string, c *catalog.Catalog, actionID string, args map[string]any, confirm bool) *mcp.CallToolResult {
	index, ok := c.ByID[actionID]
	if !ok {
		return errorResult(catalog.ActionNotFound(actionID))
	}
	return executeOperation(ctx, pctx, apiKey, c.Operations[index], args, confirm)
}

func executeOperation(ctx context.Context, pctx plugin.Context, apiKey string, op openapi.Operation, args map[string]any, confirm bool) *mcp.CallToolResult {
	if op.Mutating() && !confirm {
		return errorResult("this action changes Arcane state; set confirm=true after reviewing the action and arguments")
	}
	payload, status, contentType, err := upstream.Call(ctx, configString(pctx.Config, "arcaneBaseURL"), apiKey, op, args)
	if err != nil {
		return errorResult(err.Error())
	}
	lower := strings.ToLower(contentType)
	if !strings.Contains(lower, "json") && !strings.HasPrefix(lower, "text/") {
		encoded, _ := json.Marshal(map[string]string{"contentType": contentType, "base64": base64.StdEncoding.EncodeToString(payload)})
		payload = encoded
	}
	return &mcp.CallToolResult{IsError: status >= 400, Content: []mcp.Content{&mcp.TextContent{Text: string(payload)}}}
}

func unmarshalArguments(raw json.RawMessage, target any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return json.Unmarshal(raw, target)
}

func textResult(value any) *mcp.CallToolResult {
	data, err := json.Marshal(value)
	if err != nil {
		return errorResult("could not encode result: " + err.Error())
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}
}

func errorResult(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: message}}}
}
