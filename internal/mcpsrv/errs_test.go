package mcpsrv

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/proxy"
)

func resultText(r *mcp.CallToolResult) string { return r.Content[0].(*mcp.TextContent).Text }

func TestStatusKinds(t *testing.T) {
	want := map[int]string{400: "bad_request", 401: "auth", 403: "forbidden", 404: "not_found", 405: "method_not_allowed",
		409: "conflict", 415: "unsupported_format", 422: "validation", 429: "rate_limited", 500: "api_error",
		502: "api_unavailable", 503: "api_unavailable", 504: "api_unavailable", 418: "client_error"}
	for st, k := range want {
		b := statusError("GET", st, map[string]string{"Retry-After": "30", "Allow": "GET, POST"}, nil, "")
		got, _ := b.get("kind")
		if got != k {
			t.Errorf("%d: kind %v, want %s", st, got, k)
		}
		ra, has := b.get("retry_after")
		if (st == 429 || st >= 500) != has || (has && ra != "30") {
			t.Errorf("%d: retry_after %v %v", st, ra, has)
		}
		retry, _ := b.get("retryable")
		if retry != (st == 429 || st >= 500) {
			t.Errorf("%d: retryable %v", st, retry)
		}
	}
	if b := statusError("GET", 405, map[string]string{"Allow": "GET"}, nil, ""); renderCompact(b) == "" || !strings.Contains(renderCompact(b), "allowed_methods: GET") {
		t.Errorf("405 lacks Allow: %s", renderCompact(b))
	}
}

// A server error on POST or PATCH may follow a write that happened; a
// retry hint there invites a duplicate.
func TestStatusRetryByMethod(t *testing.T) {
	for _, st := range []int{408, 500, 502, 503, 504} {
		for _, m := range []string{"GET", "HEAD", "PUT", "DELETE", "OPTIONS", "post", "PATCH"} {
			b := statusError(m, st, map[string]string{"Retry-After": "5"}, nil, "")
			retry, _ := b.get("retryable")
			hint, _ := b.get("hint")
			want := idempotent(m)
			if retry != want {
				t.Errorf("%s %d: retryable %v, want %v", m, st, retry, want)
			}
			if mayApplied := strings.Contains(hint.(string), "may or may not have been applied"); mayApplied == want {
				t.Errorf("%s %d: hint %q", m, st, hint)
			}
		}
	}
	for _, m := range []string{"POST", "PATCH"} {
		b := statusError(m, 429, nil, nil, "")
		if retry, _ := b.get("retryable"); retry != true {
			t.Errorf("%s 429: retryable %v", m, retry)
		}
	}
}

func TestErrorFields(t *testing.T) {
	cases := map[string][]string{
		`{"message":"The given data was invalid.","errors":{"amount":["must be positive"],"date":["is required","bad"]}}`: {"The given data was invalid.", "amount: must be positive", "date: is required, bad"},
		`{"errors":[{"detail":"can't be blank","source":{"pointer":"/data/attributes/name"}}]}`:                           {"name: can't be blank"},
		`{"detail":[{"loc":["body","items",0,"qty"],"msg":"field required"}]}`:                                            {"items.0.qty: field required"},
		`{"title":"Bad","detail":"nope","invalid-params":[{"name":"age","reason":"too low"}]}`:                            {"Bad", "age: too low"},
		`{"error":"invalid_grant"}`: {"invalid_grant"},
	}
	for body, want := range cases {
		v, err := decodeOrdered([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		out := renderCompact(statusError("POST", 422, nil, v, body))
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s\nmissing %q in:\n%s", body, w, out)
			}
		}
	}
	if out := renderCompact(statusError("GET", 502, nil, nil, "<html><head><title>502 Bad Gateway</title></head><body>nginx</body></html>")); !strings.Contains(out, "message: 502 Bad Gateway") {
		t.Errorf("html title: %s", out)
	}
}

func TestCallErr(t *testing.T) {
	cases := map[string]error{
		"kind: denied":              &core.Denied{Msg: "sparekey: GET /x is not allowed yet: ... suggest_paths"},
		"kind: timeout":             &proxy.UpstreamError{Kind: "timeout", Hint: "slow", Retryable: true, Detail: "dial 10.0.0.5:443"},
		"kind: refused":             errors.Join(errors.New("upstream"), &proxy.RequestError{Kind: "refused", Hint: "no"}),
		"kind: sparekey_error":      errors.New("boom\nstack"),
		"retryable: true":           &proxy.UpstreamError{Kind: "timeout", Hint: "slow", Retryable: true},
		"hint: sparekey: GET /x is": &core.Denied{Msg: "sparekey: GET /x is not allowed"},
	}
	for want, err := range cases {
		r := callErr(err)
		out := resultText(r)
		if !r.IsError || !strings.Contains(out, want) || strings.Contains(out, "10.0.0.5") || strings.Contains(out, "stack") {
			t.Errorf("%v -> %s", err, out)
		}
	}
}

func TestCallErrForWrites(t *testing.T) {
	cases := []struct {
		kind, method string
		retry        bool
	}{
		{"timeout", "POST", false},
		{"connection_reset", "PATCH", false},
		{"network", "post", false},
		{"timeout", "GET", true},
		{"connection_reset", "PUT", true},
		{"connection_refused", "POST", true}, // never reached the API
	}
	for _, c := range cases {
		out := resultText(callErrFor(&proxy.UpstreamError{Kind: c.kind, Hint: "h.", Retryable: true}, c.method))
		if got := strings.Contains(out, "retryable: true"); got != c.retry {
			t.Errorf("%s %s: retryable %v, want %v\n%s", c.method, c.kind, got, c.retry, out)
		}
		if !c.retry && !strings.Contains(out, "read the object back") {
			t.Errorf("%s %s: no read-back hint: %s", c.method, c.kind, out)
		}
	}
}

func TestSafeRecovers(t *testing.T) {
	h := safe(func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, any, error) {
		var m map[string]int
		m["x"] = 1 // panics
		return nil, nil, nil
	})
	r, _, err := h(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "t"}}, struct{}{})
	if err != nil || r == nil || !r.IsError || !strings.Contains(resultText(r), "kind: internal") {
		t.Fatalf("panic not turned into an error result: %v %v", r, err)
	}
}

func TestCutTextNegative(t *testing.T) {
	if s, _ := cutText("hello", -5, 3); s != "hel" {
		t.Errorf("negative offset: %q", s)
	}
	if s, _ := cutText("hello", 2, -1); s != "" {
		t.Errorf("negative size: %q", s)
	}
}
