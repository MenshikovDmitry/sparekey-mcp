package spec

import (
	"testing"
)

func TestSelfReferencingSchema(t *testing.T) {
	root := map[string]any{"components": map[string]any{"schemas": map[string]any{
		"Loop": map[string]any{"type": "array", "items": map[string]any{"$ref": "#/components/schemas/Loop"}},
	}}}
	if got := bodyFields(root, map[string]any{"$ref": "#/components/schemas/Loop"}); got == "" {
		t.Fatal("empty")
	}
}

// Vendor JSON types, required headers and raw file bodies are what an agent
// needs to call an API like a tus upload server or a JSON-LD API.
func TestMediaTypesAndHeaders(t *testing.T) {
	doc := `{"openapi":"3.0.0","paths":{
	 "/models":{"get":{"responses":{"200":{"content":{"application/vnd.x.v0+json":{}}}}},
	  "post":{"requestBody":{"content":{"application/vnd.x.v0+json":{"schema":{"type":"object","required":["files"],"properties":{"files":{"type":"array"}}}}}},"responses":{"201":{"description":"ok"}}}},
	 "/plain":{"get":{"responses":{"200":{"content":{"application/json":{},"application/xml":{}}}}}},
	 "/upload":{"post":{"parameters":[{"in":"header","name":"Tus-Resumable","required":true},{"in":"header","name":"Upload-Metadata"},{"in":"header","name":"Content-Length","required":true}]}},
	 "/raw":{"put":{"requestBody":{"content":{"application/offset+octet-stream":{"schema":{"type":"string","format":"byte"}}}}}}}}`
	r, err := Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, op := range r.Ops {
		got[op.Method+" "+op.Path] = op.Params
	}
	want := map[string]string{
		"GET /models":  "accept(application/vnd.x.v0+json)",
		"POST /models": "body{files*}, content_type(application/vnd.x.v0+json)",
		"GET /plain":   "",
		"POST /upload": "Tus-Resumable(header,req)",
		"PUT /raw":     "body(file), content_type(application/offset+octet-stream)",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: got %q, want %q", k, got[k], w)
		}
	}
}
