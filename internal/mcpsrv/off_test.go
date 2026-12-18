package mcpsrv

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/rules"
)

// An agent sees a switched-off service as off in list_services and search,
// and its calls are refused with that reason.
func TestServiceOffOverMCP(t *testing.T) {
	e, svc, _ := fileRig(t)
	u, err := e.S.UpsertUser("owner", "x", "admin")
	if err != nil {
		t.Fatal(err)
	}
	e.S.DB.Exec(`UPDATE services SET owner_id=? WHERE id=?`, u.ID, svc.ID)
	if err := e.S.ReplaceRules(context.Background(), svc.ID, []rules.Rule{{Method: "GET", Pattern: "/*", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	if err := e.S.SetServiceOff(u.ID, svc.ID, true); err != nil {
		t.Fatal(err)
	}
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
	if _, out := call("list_services", nil); !strings.Contains(out, "status") || !strings.Contains(out, "switched it off") {
		t.Fatalf("list_services: %s", out)
	}
	if _, out := call("search", map[string]any{"service": "api"}); !strings.Contains(out, "switched off") {
		t.Fatalf("search: %s", out)
	}
	if isErr, out := call("http_get", map[string]any{"service": "api", "path": "/x"}); !isErr || !strings.Contains(out, "switched off") {
		t.Fatalf("http_get: %s", out)
	}
}
