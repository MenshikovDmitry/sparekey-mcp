package mcpsrv

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// authRig serves /mcp over HTTP with one user owning the file rig's service.
func authRig(t *testing.T) (srv *httptest.Server, newKey func(readOnly bool) (plain, id string), revoke func(id string)) {
	e, svc, _ := fileRig(t)
	u, err := e.S.UpsertUser("owner", "x", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.S.DB.Exec(`UPDATE services SET owner_id=? WHERE id=?`, u.ID, svc.ID); err != nil {
		t.Fatal(err)
	}
	srv = httptest.NewServer(Handler(e, Options{ResourceMetadataURL: "https://mcp.example.com/.well-known/oauth-protected-resource/mcp", SetupURL: "https://mcp.example.com/setup"}))
	t.Cleanup(srv.Close)
	newKey = func(ro bool) (string, string) {
		plain, k := NewAgentKey(u.ID, "test")
		if err := e.S.AddAgentKey(k); err != nil {
			t.Fatal(err)
		}
		if ro {
			if err := e.S.SetKeyReadOnly(u.ID, k.ID, true); err != nil {
				t.Fatal(err)
			}
		}
		return plain, k.ID
	}
	revoke = func(id string) { e.S.RevokeAgentKey(u.ID, id) }
	return
}

func rawMCP(t *testing.T, url, method, token string) (*http.Response, string) {
	req, _ := http.NewRequest(method, url+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(b)
}

// A client is told why its credentials failed, and SSE clients are told to
// switch transport.
func TestAuthErrorsSayWhy(t *testing.T) {
	srv, newKey, revoke := authRig(t)
	key, id := newKey(false)

	resp, body := rawMCP(t, srv.URL, "POST", "")
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate"), `resource_metadata="https://mcp.example.com/`) ||
		strings.Contains(resp.Header.Get("WWW-Authenticate"), "error=") || !strings.Contains(body, "Bearer kh_") ||
		!strings.Contains(body, `"setup_guide":"https://mcp.example.com/setup"`) {
		t.Fatalf("no token: %d %q %s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
	}
	// a key with the right id but the wrong secret says nothing about the key
	bad := key[:len(key)-4] + "AAAA"
	if resp, body := rawMCP(t, srv.URL, "POST", bad); resp.StatusCode != 401 || !strings.Contains(body, "unknown agent key") {
		t.Fatalf("wrong secret: %d %s", resp.StatusCode, body)
	}
	if resp, _ := rawMCP(t, srv.URL, "POST", key); resp.StatusCode != 200 {
		t.Fatalf("good key: %d", resp.StatusCode)
	}
	resp, body = rawMCP(t, srv.URL, "GET", key)
	if resp.StatusCode != 405 || resp.Header.Get("Allow") != "POST" || !strings.Contains(body, "Streamable HTTP") {
		t.Fatalf("GET: %d %s", resp.StatusCode, body)
	}
	revoke(id)
	resp, body = rawMCP(t, srv.URL, "POST", key)
	var e map[string]string
	json.Unmarshal([]byte(body), &e)
	if resp.StatusCode != 401 || e["error"] != "invalid_token" || !strings.Contains(e["error_description"], "agent key revoked") ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), `error_description="agent key revoked`) {
		t.Fatalf("revoked: %d %q %s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
	}
	// a revoked key is refused before the method is looked at
	if resp, _ := rawMCP(t, srv.URL, "GET", key); resp.StatusCode != 401 {
		t.Fatalf("GET with revoked key: %d", resp.StatusCode)
	}
}

// A read-only key gets only reading tools, and can't write even by name.
func TestReadOnlyKey(t *testing.T) {
	srv, newKey, _ := authRig(t)
	ro, _ := newKey(true)
	rw, _ := newKey(false)
	tools := func(key string) (string, *mcp.ClientSession) {
		ctx := context.Background()
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp",
			HTTPClient: &http.Client{Transport: bearer{key}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		res, err := cs.ListTools(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, tl := range res.Tools {
			if tl.Title == "" {
				t.Errorf("tool %s has no title", tl.Name)
			}
			names = append(names, tl.Name)
		}
		return strings.Join(names, " "), cs
	}
	all, rwc := tools(rw)
	for _, n := range []string{"http_get", "http_write", "http_request", "upload_url"} {
		if !strings.Contains(all, n) {
			t.Errorf("full key lacks %s: %s", n, all)
		}
	}
	got, roc := tools(ro)
	if strings.Contains(got, "http_write") || strings.Contains(got, "http_request") || strings.Contains(got, "upload_url") || !strings.Contains(got, "http_get") {
		t.Fatalf("read-only tools: %s", got)
	}
	call := func(cs *mcp.ClientSession, name string, args map[string]any) (bool, string) {
		r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			return true, err.Error()
		}
		return r.IsError, r.Content[0].(*mcp.TextContent).Text
	}
	if isErr, out := call(roc, "http_get", map[string]any{"service": "api", "path": "/created"}); isErr {
		t.Fatalf("read-only GET: %s", out)
	}
	if isErr, out := call(roc, "http_write", map[string]any{"service": "api", "method": "POST", "path": "/upload"}); !isErr {
		t.Fatalf("read-only key wrote: %s", out)
	}
	if isErr, out := call(rwc, "http_write", map[string]any{"service": "api", "method": "GET", "path": "/created"}); !isErr || !strings.Contains(out, "use http_get") {
		t.Fatalf("http_write GET: %s", out)
	}
	if isErr, out := call(rwc, "http_write", map[string]any{"service": "api", "method": "POST", "path": "/upload", "body": map[string]any{"a": 1}}); isErr {
		t.Fatalf("http_write POST: %s", out)
	}
	if isErr, out := call(rwc, "search", map[string]any{"service": "api"}); isErr || !strings.Contains(out, "POST") {
		t.Fatalf("full search: %s", out)
	}
	if isErr, out := call(roc, "search", map[string]any{"service": "api"}); isErr || strings.Contains(out, "POST") {
		t.Fatalf("read-only search should hide writes: %s", out)
	}
}

type bearer struct{ key string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	return http.DefaultTransport.RoundTrip(r)
}
