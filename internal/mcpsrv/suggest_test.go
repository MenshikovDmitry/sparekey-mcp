package mcpsrv

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/store"
)

// suggest_service answers with a review link (opening it changes nothing)
// and, with wait, reports the user's decision once they make it.
func TestSuggestServiceReviewLinkAndWait(t *testing.T) {
	e, _, _ := fileRig(t)
	ct, st := mcp.NewInMemoryTransports()
	srv := newServer(e, Options{AdminURL: "https://sparekey.example.com"}, false)
	ss, err := srv.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	c, err := mcp.NewClient(&mcp.Implementation{Name: "t"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	call := func(args map[string]any) string {
		r, err := c.CallTool(context.Background(), &mcp.CallToolParams{Name: "suggest_service", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r.Content[0].(*mcp.TextContent).Text
	}
	out := call(map[string]any{"name": "gitea", "base_url": "https://git.example.com/api/v1", "paths": []any{map[string]any{"method": "GET", "path": "/repos/search"}}})
	ps, _ := e.S.SuggestedServices("")
	if len(ps) != 1 || !strings.Contains(out, "https://sparekey.example.com/#/proposal/"+ps[0].ID) || !strings.Contains(out, "pending") {
		t.Fatalf("first call: %s", out)
	}
	// A wait that runs out says so; a check needs only the name.
	if out = call(map[string]any{"name": "gitea", "wait": 2}); !strings.Contains(out, "Still waiting for the user's review after 2s") || !strings.Contains(out, "#/proposal/"+ps[0].ID) {
		t.Fatalf("timed-out wait: %s", out)
	}
	go func() {
		time.Sleep(3 * time.Second)
		svc := &store.Service{Name: "gitea", BaseURL: "https://git.example.com/api/v1", AuthType: "bearer"}
		e.S.SaveService(svc)
		e.S.DeleteSuggestedService("", ps[0].ID)
	}()
	start := time.Now()
	out = call(map[string]any{"name": "gitea", "wait": 20})
	if !strings.Contains(out, "created") || strings.Contains(out, "review_url") || time.Since(start) > 10*time.Second {
		t.Fatalf("after accept: %s", out)
	}
	if out = call(map[string]any{"name": "gitea"}); !strings.Contains(out, "created") {
		t.Fatalf("check after create: %s", out)
	}
	if out = call(map[string]any{"name": "nosuch"}); !strings.Contains(out, "give base_url") {
		t.Fatalf("check of unknown name: %s", out)
	}
	// suggest_paths links to the service's review step while something
	// waits there, also when the path was already waiting; with nothing
	// pending, no link.
	sp := func(path string) string {
		r, _ := c.CallTool(context.Background(), &mcp.CallToolParams{Name: "suggest_paths", Arguments: map[string]any{"service": "gitea", "paths": []any{map[string]any{"method": "GET", "path": path}}}})
		return r.Content[0].(*mcp.TextContent).Text
	}
	for i := 0; i < 2; i++ {
		if txt := sp("/user"); !strings.Contains(txt, "https://sparekey.example.com/#/service/") || !strings.Contains(txt, "/review") {
			t.Fatalf("suggest_paths %d: %s", i, txt)
		}
	}
	if txt := sp("/bad%2Fpath"); strings.Contains(txt, "review_url") {
		t.Fatalf("suggest_paths with nothing pending: %s", txt)
	}

	// Deny keeps nothing: a waiting agent hears "denied" and may propose
	// it again.
	call(map[string]any{"name": "junk", "base_url": "https://junk.example.com"})
	ps, _ = e.S.SuggestedServices("")
	go func() {
		time.Sleep(2 * time.Second)
		e.S.DeleteSuggestedService("", ps[0].ID)
	}()
	if out = call(map[string]any{"name": "junk", "wait": 20}); !strings.Contains(out, "denied") {
		t.Fatalf("after deny: %s", out)
	}
	if out = call(map[string]any{"name": "junk", "base_url": "https://junk.example.com"}); !strings.Contains(out, "pending") {
		t.Fatalf("propose again after deny: %s", out)
	}
}
