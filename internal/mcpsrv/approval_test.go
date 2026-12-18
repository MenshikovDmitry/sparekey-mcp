package mcpsrv

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/rules"
)

// An "ask" rule holds the call, check_approval reports on it, and the same
// call goes through once the user approves it. An expired key is refused.
func TestAskOverMCP(t *testing.T) {
	e, svc, g := fileRig(t)
	u, err := e.S.UpsertUser("owner", "x", "admin")
	if err != nil {
		t.Fatal(err)
	}
	e.S.DB.Exec(`UPDATE services SET owner_id=? WHERE id=?`, u.ID, svc.ID)
	if err := e.S.ReplaceRules(context.Background(), svc.ID, []rules.Rule{{Method: "GET", Pattern: "/*", Effect: rules.Allow}, {Method: "POST", Pattern: "/upload", Effect: rules.Ask}}); err != nil {
		t.Fatal(err)
	}
	e.AdminURL = "https://sparekey.example.com"
	srv := httptest.NewServer(Handler(e, Options{}))
	t.Cleanup(srv.Close)
	plain, k := NewAgentKey(u.ID, "test")
	if err := e.S.AddAgentKey(k); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{plain}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	call := func(name string, args map[string]any) (bool, string) {
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r.IsError, r.Content[0].(*mcp.TextContent).Text
	}
	write := map[string]any{"service": "api", "method": "POST", "path": "/upload", "body": map[string]any{"a": 1}, "summary": "Upload the file \"cube.stl\""}
	isErr, out := call("http_write", write)
	if strings.Contains(out, "summary field") {
		t.Fatalf("summary given, still nagged: %s", out)
	}
	if l := e.Approvals(u.ID); len(l) != 1 || l[0].Summary != `Upload the file "cube.stl"` {
		t.Fatalf("summary not kept: %+v", l)
	}
	id := regexp.MustCompile(`ap_[0-9a-z]+`).FindString(out)
	if !isErr || !strings.Contains(out, "approval_pending") || id == "" || g.body != nil || !strings.Contains(out, "https://sparekey.example.com/#/approvals/"+id) {
		t.Fatalf("held: %s", out)
	}
	if _, out := call("list_services", nil); !strings.Contains(out, "/upload (asks the user)") {
		t.Fatalf("list_services: %s", out)
	}
	if _, out := call("check_approval", map[string]any{"approval_id": id}); !strings.Contains(out, "pending") || !strings.Contains(out, `Upload the file`) {
		t.Fatalf("check: %s", out)
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		e.Decide(u.ID, id, true, "owner")
	}()
	if _, out := call("check_approval", map[string]any{"approval_id": id, "wait": 5}); !strings.Contains(out, "approved") {
		t.Fatalf("waited check: %s", out)
	}
	if isErr, out := call("http_write", write); isErr || string(g.body) != `{"a":1}` {
		t.Fatalf("approved call: %s", out)
	}
	if isErr, out := call("check_approval", map[string]any{"approval_id": "ap_nope"}); !isErr || !strings.Contains(out, "not_found") {
		t.Fatalf("unknown id: %s", out)
	}

	e.S.SetKeyExpires(u.ID, k.ID, time.Now().Add(-time.Second).UnixMilli())
	resp, body := rawMCP(t, srv.URL, "POST", plain)
	if resp.StatusCode != 401 || !strings.Contains(resp.Header.Get("WWW-Authenticate")+body, "expired") {
		t.Fatalf("expired key: %d %s %s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)
	}
}
