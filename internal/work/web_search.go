package work

import (
	"os"
	"strings"
)

// A configured public search gets a direct tool. It still uses the registry's
// HTTP transport, declared parameters, authorization, and approval flow.
func isWebSearch(ig IntegrationConfig, ep HTTPEndpointConfig) bool {
	if ig.Name != "web-search" || ep.Name != "search" || ep.mutates() {
		return false
	}
	for _, p := range ep.Params {
		if p.Name == "query" {
			return true
		}
	}
	return false
}

func (r *Registry) httpTools() []map[string]any {
	cat := r.cat.Load()
	if cat == nil {
		return nil
	}
	var tools []map[string]any
	other := false
	for _, name := range cat.order {
		ig := cat.byName[name]
		if ig.Type != "http" || (ig.AuthEnv != "" && strings.TrimSpace(os.Getenv(ig.AuthEnv)) == "") {
			continue
		}
		for _, ep := range ig.Endpoints {
			if !isWebSearch(ig, ep) {
				other = true
				continue
			}
			props := map[string]any{}
			var required []string
			for _, p := range ep.Params {
				prop := map[string]any{"type": "string", "description": p.Description}
				switch p.Name {
				case "max_results":
					prop["type"] = "integer"
				case "include_domains", "exclude_domains":
					prop["type"] = "array"
					prop["items"] = map[string]any{"type": "string"}
				}
				props[p.Name] = prop
				if p.Required || p.Name == "query" {
					required = append(required, p.Name)
				}
			}
			tools = append(tools, fnTool("web_search", "Search the public web and cite the pages used. Queries leave the organization. Keep private and personal information out of searches.", props, required))
		}
	}
	if other {
		tools = append(tools, fnTool("call_http", "Call an endpoint on a configured HTTP integration.", map[string]any{
			"integration": map[string]any{"type": "string", "description": "Configured HTTP integration name."},
			"endpoint":    map[string]any{"type": "string", "description": "Configured endpoint name."},
			"params":      map[string]any{"type": "object", "description": "Endpoint parameters."},
		}, []string{"integration", "endpoint"}))
	}
	return tools
}
