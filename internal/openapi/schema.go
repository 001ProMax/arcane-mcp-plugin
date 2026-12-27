package openapi

import (
	"strings"
)

// inlineSchemaRefs copies a schema with local references expanded. Cyclic
// references become a placeholder object so the result stays finite.
func inlineSchemaRefs(document map[string]any, value any, seen map[string]bool) any {
	if list, ok := value.([]any); ok {
		out := make([]any, len(list))
		for i, item := range list {
			out[i] = inlineSchemaRefs(document, item, seen)
		}
		return out
	}
	obj, ok := value.(map[string]any)
	if !ok {
		return value
	}
	if ref, ok := obj["$ref"].(string); ok && strings.HasPrefix(ref, "#/") {
		if seen[ref] {
			return map[string]any{"type": "object", "description": "Recursive Arcane schema"}
		}
		seen[ref] = true
		resolved := resolveRef(document, obj)
		out := inlineSchemaRefs(document, resolved, seen)
		delete(seen, ref)
		return out
	}
	out := make(map[string]any, len(obj))
	for key, item := range obj {
		out[key] = inlineSchemaRefs(document, item, seen)
	}
	return out
}

// resolveRef follows local JSON references, merging sibling keys over the
// resolved object. Unknown or remote references are returned unchanged.
func resolveRef(document map[string]any, value any) any {
	seen := map[string]bool{}
	for {
		obj, ok := value.(map[string]any)
		if !ok {
			return value
		}
		ref, ok := obj["$ref"].(string)
		if !ok || !strings.HasPrefix(ref, "#/") || seen[ref] {
			return value
		}
		seen[ref] = true
		current := any(document)
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
			parent, ok := current.(map[string]any)
			if !ok {
				return value
			}
			current = parent[part]
		}
		resolved, ok := current.(map[string]any)
		if !ok {
			return value
		}
		merged := make(map[string]any, len(resolved)+len(obj))
		for key, item := range resolved {
			merged[key] = item
		}
		for key, item := range obj {
			if key != "$ref" {
				merged[key] = item
			}
		}
		value = merged
	}
}
