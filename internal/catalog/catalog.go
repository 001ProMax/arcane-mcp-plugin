package catalog

import (
	"fmt"
	"sort"
	"strings"

	"github.com/001ProMax/arcane-mcp-plugin/internal/openapi"
)

// Surface names accepted by plugins.<id>.config.toolSurface.
const (
	SurfaceDynamic    = "dynamic"
	SurfaceMeta       = "meta"
	SurfaceIndividual = "individual"
)

// ValidateSurface reports whether a configured surface name is recognised.
func ValidateSurface(surface string) error {
	switch surface {
	case SurfaceDynamic, SurfaceMeta, SurfaceIndividual:
		return nil
	default:
		return fmt.Errorf("invalid toolSurface %q; expected dynamic, meta, or individual", surface)
	}
}

// Catalog is the in-memory index over one OpenAPI document. It is immutable
// once built, so every surface can read it without locking.
type Catalog struct {
	Operations   []openapi.Operation
	ByID         map[string]int
	ByToolName   map[string]int
	DomainByTool map[string]string
	Domains      []string
	DomainOps    map[string][]int
	SearchText   []string
	IDText       []string
	NameText     []string
}

// Build indexes operations by action ID and tool name and derives their input
// schemas. It rejects operations that cannot be addressed or classified.
func Build(ops []openapi.Operation) (*Catalog, error) {
	c := &Catalog{
		Operations:   ops,
		ByID:         make(map[string]int, len(ops)),
		ByToolName:   make(map[string]int, len(ops)),
		DomainByTool: make(map[string]string),
		DomainOps:    make(map[string][]int, len(ops)),
		SearchText:   make([]string, len(ops)),
		IDText:       make([]string, len(ops)),
		NameText:     make([]string, len(ops)),
	}
	for i := range c.Operations {
		op := &c.Operations[i]
		if op.ID == "" {
			return nil, fmt.Errorf("OpenAPI operation at %s %s has no stable action ID", op.Method, op.Path)
		}
		if op.Domain == "" {
			return nil, fmt.Errorf("OpenAPI operation %q has no inferable domain", op.ID)
		}
		if _, exists := c.ByID[op.ID]; exists {
			return nil, fmt.Errorf("duplicate OpenAPI operationId %q", op.ID)
		}
		c.ByID[op.ID] = i
		c.SearchText[i] = strings.ToLower(strings.Join([]string{op.ID, op.Name, op.Domain, op.Method, op.Path, op.Description}, " "))
		c.IDText[i] = strings.ToLower(op.ID)
		c.NameText[i] = strings.ToLower(op.Name)
		c.DomainOps[op.Domain] = append(c.DomainOps[op.Domain], i)
		op.InputSchema = operationInputSchema(*op)
	}

	c.Domains = make([]string, 0, len(c.DomainOps))
	for domain := range c.DomainOps {
		c.Domains = append(c.Domains, domain)
	}
	sort.Strings(c.Domains)

	used := make(map[string]bool, len(c.Operations))
	for _, domain := range c.Domains {
		c.DomainByTool["arcane_"+domain] = domain
		for _, index := range c.DomainOps[domain] {
			op := &c.Operations[index]
			name := "arcane_" + domain + "_" + op.Name
			if used[name] {
				name = fmt.Sprintf("%s_%d", name, index+1)
			}
			used[name] = true
			op.ToolName = name
			c.ByToolName[name] = index
		}
	}
	return c, nil
}

// Find scores operations against free-text terms and returns the best matches
// in a stable order. Terms are matched with OR semantics so a multi-word query
// still returns partial matches instead of nothing; operations that match more
// terms, or match an action ID or name, rank higher.
func (c *Catalog) Find(query string, limit int) []map[string]any {
	query = strings.ToLower(strings.TrimSpace(query))
	if limit <= 0 || limit > 25 {
		limit = 10
	}
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return []map[string]any{}
	}
	type match struct{ index, score int }
	matches := make([]match, 0, len(c.SearchText))
	for i, searchable := range c.SearchText {
		score, matched := 0, 0
		for _, term := range terms {
			switch {
			case strings.Contains(c.IDText[i], term):
				score += 3
				matched++
			case strings.Contains(c.NameText[i], term):
				score += 3
				matched++
			case strings.Contains(searchable, term):
				score++
				matched++
			}
		}
		if matched > 0 {
			matches = append(matches, match{index: i, score: score})
		}
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score > matches[j].score
		}
		a, b := c.Operations[matches[i].index], c.Operations[matches[j].index]
		if a.Method != b.Method {
			return a.Method < b.Method
		}
		return a.Path < b.Path
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	results := make([]map[string]any, 0, len(matches))
	for _, item := range matches {
		op := c.Operations[item.index]
		results = append(results, map[string]any{
			"actionId":             op.ID,
			"name":                 op.Name,
			"domain":               op.Domain,
			"method":               op.Method,
			"path":                 op.Path,
			"description":          op.Description,
			"inputSchema":          op.InputSchema,
			"requiresConfirmation": op.Mutating(),
		})
	}
	return results
}
