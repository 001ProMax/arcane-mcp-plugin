package openapi

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

// operation is one HTTP operation taken from the OpenAPI document.
type Operation struct {
	ID              string
	Name            string
	ToolName        string
	Domain          string
	Description     string
	Method          string
	Path            string
	BasePath        string
	BodyContentType string
	Parameters      []map[string]any
	BodySchema      map[string]any
	BodyRequired    bool
	InputSchema     map[string]any
}

// Mutating reports whether executing the operation can change Arcane state and
// therefore needs explicit confirmation. The safe, idempotent HTTP methods GET,
// HEAD and OPTIONS never change state, so they are exempt.
func (o Operation) Mutating() bool {
	switch o.Method {
	case "GET", "HEAD", "OPTIONS":
		return false
	default:
		return true
	}
}

var nameCleaner = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

var httpMethods = []string{"get", "post", "put", "patch", "delete", "head", "options"}

// parseOperations converts the OpenAPI paths object into a stable, sorted list
// of operations with their resolved parameter and body schemas.
func Parse(document map[string]any) []Operation {
	basePath := ""
	if servers, ok := document["servers"].([]any); ok && len(servers) > 0 {
		if server, ok := servers[0].(map[string]any); ok {
			if rawURL, ok := server["url"].(string); ok {
				if parsed, err := url.Parse(rawURL); err == nil {
					basePath = strings.TrimRight(parsed.Path, "/")
				}
			}
		}
	}
	paths, _ := document["paths"].(map[string]any)
	pathNames := make([]string, 0, len(paths))
	for name := range paths {
		pathNames = append(pathNames, name)
	}
	sort.Strings(pathNames)

	operations := make([]Operation, 0, len(pathNames))
	used := make(map[string]int, len(pathNames))
	for _, route := range pathNames {
		item, _ := paths[route].(map[string]any)
		for _, method := range httpMethods {
			raw, ok := item[method]
			if !ok {
				continue
			}
			definition, _ := raw.(map[string]any)
			operations = append(operations, parseOperation(document, route, method, item, definition, basePath, used))
		}
	}
	return operations
}

func parseOperation(document map[string]any, route, method string, item, definition map[string]any, basePath string, used map[string]int) Operation {
	id, _ := definition["operationId"].(string)
	if id == "" {
		id = fallbackOperationID(method, route)
	}
	name := nameCleaner.ReplaceAllString(id, "_")
	if name == "" || (name[0] >= '0' && name[0] <= '9') {
		name = "arcane_" + name
	}
	used[name]++
	if used[name] > 1 {
		name = fmt.Sprintf("%s_%d", name, used[name])
	}

	op := Operation{
		ID:       id,
		Name:     name,
		Method:   strings.ToUpper(method),
		Path:     route,
		BasePath: basePath,
		Domain:   InferDomain(definition["tags"], route),
	}
	op.Description, _ = definition["summary"].(string)
	if op.Description == "" {
		op.Description, _ = definition["description"].(string)
	}
	op.Parameters = parseParameters(document, item, definition)
	parseRequestBody(document, definition, &op)
	return op
}

func fallbackOperationID(method, route string) string {
	id := strings.ToLower(method) + "_" + strings.Trim(route, "/")
	id = strings.ReplaceAll(id, "/", "_")
	return strings.NewReplacer("{", "", "}", "").Replace(id)
}

// parseParameters merges path-level and operation-level parameters, resolving
// references and inlining their schemas.
func parseParameters(document, item, definition map[string]any) []map[string]any {
	byKey := map[string]map[string]any{}
	for _, source := range []any{item["parameters"], definition["parameters"]} {
		params, ok := source.([]any)
		if !ok {
			continue
		}
		for _, raw := range params {
			param, ok := resolveRef(document, raw).(map[string]any)
			if !ok {
				continue
			}
			name, _ := param["name"].(string)
			where, _ := param["in"].(string)
			if name == "" || where == "" {
				continue
			}
			if schema, ok := param["schema"]; ok {
				param["schema"] = inlineSchemaRefs(document, schema, map[string]bool{})
			}
			byKey[where+":"+name] = param
		}
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parameters := make([]map[string]any, 0, len(keys))
	for _, key := range keys {
		parameters = append(parameters, byKey[key])
	}
	return parameters
}

// parseRequestBody records the preferred body media type and its inlined schema.
func parseRequestBody(document, definition map[string]any, op *Operation) {
	requestBody, ok := resolveRef(document, definition["requestBody"]).(map[string]any)
	if !ok {
		return
	}
	op.BodyRequired, _ = requestBody["required"].(bool)
	content, _ := requestBody["content"].(map[string]any)
	if len(content) == 0 {
		return
	}
	mediaTypes := make([]string, 0, len(content))
	for mediaType := range content {
		mediaTypes = append(mediaTypes, mediaType)
	}
	sort.SliceStable(mediaTypes, func(i, j int) bool { return contentRank(mediaTypes[i]) < contentRank(mediaTypes[j]) })
	op.BodyContentType = mediaTypes[0]
	if media, ok := content[op.BodyContentType].(map[string]any); ok {
		if schema, ok := resolveRef(document, media["schema"]).(map[string]any); ok {
			op.BodySchema, _ = inlineSchemaRefs(document, schema, map[string]bool{}).(map[string]any)
		}
	}
	if op.BodySchema == nil {
		op.BodySchema = map[string]any{"type": "object", "additionalProperties": true}
	}
}

// inferOperationDomain prefers the first operation tag, then falls back to the
// first meaningful route segment. An empty result fails catalog construction so
// no operation is silently hidden.
func InferDomain(rawTags any, route string) string {
	if tags, ok := rawTags.([]any); ok {
		for _, raw := range tags {
			if tag, ok := raw.(string); ok {
				if domain := domainSlug(tag); domain != "" {
					return domain
				}
			}
		}
	}
	parts := strings.Split(strings.Trim(route, "/"), "/")
	for i, part := range parts {
		if strings.EqualFold(part, "api") {
			for _, candidate := range parts[i+1:] {
				if domain := domainSlug(candidate); domain != "" {
					return domain
				}
			}
			break
		}
	}
	for _, part := range parts {
		if strings.EqualFold(part, "api") {
			continue
		}
		if domain := domainSlug(part); domain != "" {
			return domain
		}
	}
	return ""
}

func domainSlug(value string) string {
	value = strings.ToLower(nameCleaner.ReplaceAllString(strings.TrimSpace(value), "_"))
	return strings.Trim(value, "_- ")
}

func contentRank(contentType string) int {
	lower := strings.ToLower(contentType)
	switch {
	case lower == "application/json" || strings.HasSuffix(lower, "+json"):
		return 0
	case lower == "multipart/form-data":
		return 1
	case lower == "application/x-www-form-urlencoded":
		return 2
	default:
		return 3
	}
}
