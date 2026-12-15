// Package spec extracts operations from Swagger 2.0 / OpenAPI 3.x documents.
// It walks the document generically instead of fully validating it, so large
// or slightly broken real-world specs (Azure DevOps, Gitea) still import.
package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"sparekey-mcp/internal/store"
)

type Result struct {
	Title    string     `json:"title"`
	Version  string     `json:"version"`
	BasePath string     `json:"base_path"` // 2.0 basePath or 3.x servers[0] path
	Server   string     `json:"server"`    // first server URL if absolute
	Ops      []store.Op `json:"-"`
}

var methods = []string{"get", "post", "put", "patch", "delete"}

func Parse(doc []byte) (*Result, error) {
	var m map[string]any
	if err := json.Unmarshal(doc, &m); err != nil {
		if err2 := yaml.Unmarshal(doc, &m); err2 != nil {
			return nil, errors.New("spec is neither JSON nor YAML")
		}
	}
	if m == nil {
		return nil, errors.New("empty spec")
	}
	r := &Result{}
	if info, ok := m["info"].(map[string]any); ok {
		r.Title, _ = info["title"].(string)
		r.Version = fmt.Sprint(info["version"])
	}
	if bp, ok := m["basePath"].(string); ok {
		r.BasePath = bp
		if h, ok := m["host"].(string); ok {
			scheme := "https"
			if ss, ok := m["schemes"].([]any); ok && len(ss) > 0 {
				scheme = fmt.Sprint(ss[0])
			}
			r.Server = scheme + "://" + h + bp
		}
	}
	if servers, ok := m["servers"].([]any); ok && len(servers) > 0 {
		if s0, ok := servers[0].(map[string]any); ok {
			u, _ := s0["url"].(string)
			r.Server = u
			if i := strings.Index(u, "://"); i >= 0 {
				if j := strings.Index(u[i+3:], "/"); j >= 0 {
					r.BasePath = u[i+3+j:]
				}
			} else {
				r.BasePath = u
			}
		}
	}
	paths, ok := m["paths"].(map[string]any)
	if !ok {
		return nil, errors.New("spec has no paths")
	}
	for p, v := range paths {
		item, ok := v.(map[string]any)
		if !ok || !strings.HasPrefix(p, "/") {
			continue
		}
		shared := params(m, item["parameters"])
		for _, meth := range methods {
			opv, ok := item[meth].(map[string]any)
			if !ok {
				continue
			}
			op := store.Op{Method: strings.ToUpper(meth), Path: p}
			op.Summary, _ = opv["summary"].(string)
			if op.Summary == "" {
				op.Summary, _ = opv["operationId"].(string)
			}
			if r := []rune(op.Summary); len(r) > 140 {
				op.Summary = string(r[:140]) + "…"
			}
			ps := append(append([]string{}, shared...), params(m, opv["parameters"])...)
			if rb := resolve(m, opv["requestBody"]); rb != nil {
				var schema any
				if content, ok := rb["content"].(map[string]any); ok {
					for _, ct := range []string{"application/json", "application/x-www-form-urlencoded", "multipart/form-data"} {
						if mt, ok := content[ct].(map[string]any); ok {
							schema = mt["schema"]
							break
						}
					}
				}
				ps = append(ps, bodyFields(m, schema))
			}
			op.Params = strings.Join(ps, ", ")
			r.Ops = append(r.Ops, op)
		}
	}
	sort.Slice(r.Ops, func(i, j int) bool {
		if r.Ops[i].Path != r.Ops[j].Path {
			return r.Ops[i].Path < r.Ops[j].Path
		}
		return r.Ops[i].Method < r.Ops[j].Method
	})
	if len(r.Ops) == 0 {
		return nil, errors.New("spec has no operations")
	}
	return r, nil
}

func resolve(root map[string]any, v any) map[string]any {
	pm, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	ref, ok := pm["$ref"].(string)
	if !ok {
		return pm
	}
	if !strings.HasPrefix(ref, "#/") {
		return nil
	}
	var cur any = root
	for _, part := range strings.Split(ref[2:], "/") {
		mm, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = mm[strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")]
	}
	out, _ := cur.(map[string]any)
	return out
}

func params(root map[string]any, v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, p := range arr {
		pm := resolve(root, p)
		if pm == nil {
			continue
		}
		name, _ := pm["name"].(string)
		in, _ := pm["in"].(string)
		if in == "header" || name == "" {
			continue
		}
		if in == "body" {
			out = append(out, bodyFields(root, pm["schema"]))
			continue
		}
		req, _ := pm["required"].(bool)
		s := name + "(" + in
		if req {
			s += ",req"
		}
		out = append(out, s+")")
	}
	return out
}

// bodyFields summarises a JSON body schema as body{field*,other} (* = required).
func bodyFields(root map[string]any, schema any) string { return bodyFieldsN(root, schema, 0) }

// bodyFieldsN stops at a small depth so a self-referencing schema (an array
// of itself) cannot recurse forever.
func bodyFieldsN(root map[string]any, schema any, depth int) string {
	sc := resolve(root, schema)
	if sc == nil || depth > 8 {
		return "body"
	}
	if items, ok := sc["items"]; ok && sc["type"] == "array" {
		return "body[" + strings.TrimPrefix(bodyFieldsN(root, items, depth+1), "body") + "]"
	}
	props, _ := sc["properties"].(map[string]any)
	if len(props) == 0 {
		return "body"
	}
	req := map[string]bool{}
	if rl, ok := sc["required"].([]any); ok {
		for _, x := range rl {
			if n, ok := x.(string); ok {
				req[n] = true
			}
		}
	}
	names := make([]string, 0, len(props))
	for k := range props {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if req[names[i]] != req[names[j]] {
			return req[names[i]]
		}
		return names[i] < names[j]
	})
	more := ""
	if len(names) > 12 {
		more, names = fmt.Sprintf(",+%d more", len(names)-12), names[:12]
	}
	for i, n := range names {
		if req[n] {
			names[i] = n + "*"
		}
	}
	return "body{" + strings.Join(names, ",") + more + "}"
}
