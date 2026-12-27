package catalog

import (
	"fmt"
	"sort"
	"strings"

	"github.com/001ProMax/arcane-mcp-plugin/internal/openapi"
)

// Tool is the MCP-facing definition of one callable tool.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	InputSchema map[string]any `json:"inputSchema"`
}

var fixedDynamicTools = dynamicTools()

// ToolsForSurface projects the catalog onto one of the selectable surfaces.
func ToolsForSurface(c *Catalog, surface string) ([]Tool, error) {
	switch surface {
	case SurfaceDynamic:
		return fixedDynamicTools, nil
	case SurfaceMeta:
		tools := make([]Tool, 0, len(c.Domains))
		for _, domain := range c.Domains {
			tools = append(tools, metaTool(domain, c.Operations, c.DomainOps[domain]))
		}
		return tools, nil
	case SurfaceIndividual:
		tools := make([]Tool, 0, len(c.Operations))
		for i := range c.Operations {
			tools = append(tools, individualTool(c.Operations[i]))
		}
		return tools, nil
	default:
		return nil, ValidateSurface(surface)
	}
}

func dynamicTools() []Tool {
	return []Tool{
		{
			Name:        "arcane_find_action",
			Description: "Find Arcane API actions by CLI-style domain, action, HTTP method, path, or description (for example: containers list, projects deploy). Returns matching action IDs and argument schemas. Use this before execution.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "CLI domain and action or keywords, e.g. 'containers list'"},
					"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": 25, "default": 10},
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "arcane_execute_action",
			Description: "Execute one Arcane API action returned by arcane_find_action. Pass its exact actionId and arguments. State-changing actions (anything other than GET, HEAD or OPTIONS) require confirm=true. The request-scoped Arcane API key is forwarded to Arcane.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"actionId":  map[string]any{"type": "string", "description": "Exact actionId returned by arcane_find_action"},
					"arguments": map[string]any{"type": "object", "additionalProperties": true},
					"confirm":   map[string]any{"type": "boolean", "description": "Set true to authorize execution of a state-changing action"},
				},
				"required":             []string{"actionId", "arguments"},
				"additionalProperties": false,
			},
		},
	}
}

// metaTool builds the one-per-domain tool. Its enum lists the operation IDs of
// that domain, and its description states the accepted parameters of each.
func metaTool(domain string, ops []openapi.Operation, indexes []int) Tool {
	ids := make([]string, 0, len(indexes))
	var descriptions strings.Builder
	for _, i := range indexes {
		op := ops[i]
		ids = append(ids, op.ID)
		desc := op.Description
		if desc == "" {
			desc = op.Method + " " + op.Path
		}
		required, _ := op.InputSchema["required"].([]string)
		properties, _ := op.InputSchema["properties"].(map[string]any)
		descriptions.WriteString("\n- ")
		descriptions.WriteString(op.ID)
		descriptions.WriteString(": ")
		descriptions.WriteString(desc)
		descriptions.WriteString(" ( ")
		descriptions.WriteString(op.Method)
		descriptions.WriteString(" ")
		descriptions.WriteString(op.Path)
		descriptions.WriteString("; required params: ")
		if len(required) == 0 {
			descriptions.WriteString("none")
		} else {
			descriptions.WriteString(strings.Join(required, ", "))
		}
		descriptions.WriteString("; accepted params: ")
		if len(properties) == 0 {
			descriptions.WriteString("none")
		} else {
			names := make([]string, 0, len(properties))
			for name := range properties {
				names = append(names, name)
			}
			sort.Strings(names)
			descriptions.WriteString(strings.Join(names, ", "))
		}
		descriptions.WriteString(" )")
	}
	return Tool{
		Name:        "arcane_" + domain,
		Description: "Arcane API actions in the " + domain + " domain. Choose an actionId from the enum and pass its parameters in params. State-changing actions require confirm=true." + descriptions.String(),
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action":  map[string]any{"type": "string", "enum": ids, "description": "OpenAPI operationId for this domain"},
				"params":  map[string]any{"type": "object", "additionalProperties": true},
				"confirm": map[string]any{"type": "boolean", "description": "Required for state-changing actions"},
			},
			"required":             []string{"action", "params"},
			"additionalProperties": false,
		},
	}
}

// individualTool builds the one-per-operation tool from the operation schema.
func individualTool(op openapi.Operation) Tool {
	source, _ := op.InputSchema["properties"].(map[string]any)
	properties := make(map[string]any, len(source)+1)
	for name, schema := range source {
		properties[name] = schema
	}
	if op.Mutating() {
		properties["confirm"] = map[string]any{"type": "boolean", "description": "Required to execute this state-changing action"}
	}
	return Tool{
		Name:        op.ToolName,
		Description: op.Description + " (" + op.Method + " " + op.Path + ")",
		InputSchema: map[string]any{
			"type":                 "object",
			"properties":           properties,
			"required":             op.InputSchema["required"],
			"additionalProperties": false,
		},
	}
}

// OperationTool exposes a single operation as a tool, which tests use to check
// that parameter and body schemas were derived correctly.
func OperationTool(op openapi.Operation) Tool {
	return Tool{Name: op.Name, Description: op.Description + " (" + op.Method + " " + op.Path + ")", InputSchema: operationInputSchema(op)}
}

// operationInputSchema flattens path, query and body parameters into one object
// schema suitable for an MCP tool input.
func operationInputSchema(op openapi.Operation) map[string]any {
	properties := make(map[string]any, len(op.Parameters)+1)
	required := make([]string, 0, len(op.Parameters)+1)
	for _, p := range op.Parameters {
		name, _ := p["name"].(string)
		if name == "" {
			continue
		}
		schema, ok := p["schema"].(map[string]any)
		if !ok {
			schema = map[string]any{"type": "string"}
		}
		properties[name] = schema
		if isRequired, _ := p["required"].(bool); isRequired {
			required = append(required, name)
		}
	}
	if op.BodyContentType != "" {
		properties["body"] = op.BodySchema
		if op.BodyRequired {
			required = append(required, "body")
		}
	}
	desc := op.Description
	if desc == "" {
		desc = op.Method + " " + op.Path
	}
	return map[string]any{
		"type":                 "object",
		"properties":           properties,
		"required":             required,
		"additionalProperties": false,
		"description":          desc,
	}
}

// ActionNotFound builds the error shown when an unknown action ID is executed.
func ActionNotFound(id string) string {
	return fmt.Sprintf("unknown Arcane actionId %q; call arcane_find_action first", id)
}
