package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

func TestPathPhrase(t *testing.T) {
	for _, c := range []struct{ m, p, want string }{
		{"DELETE", "/api/v0/models/4p0dsd5rxh60", "Delete a model"},
		{"DELETE", "/models/jsu37djso/files/12", "Delete a file"},
		{"PATCH", "/repos/o/r/issues/42", "Update an issue"},
		{"PUT", "/entries/9f1c2e3a-0000-4b5c-9d6e-111111111111", "Update an entry"},
		{"POST", "/api/models", "Create a model"},
		{"POST", "/boxes", "Create a box"},
		{"POST", "/printer/print/start", "Run print start"},
		{"POST", "/items/77", "Send to an item"},
		{"DELETE", "/cache", "Delete cache"},
		{"DELETE", "/", "Delete at the top level"},
		{"DELETE", "/1234", "Delete an item"},
		{"PATCH", "/user/settings", "Update settings"},
	} {
		if got := pathPhrase(c.m, c.p); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.m, c.p, got, c.want)
		}
	}
}

func TestDescribeFromSpec(t *testing.T) {
	svc := &store.Service{Ops: []store.Op{
		{Method: "DELETE", Path: "/models/{id}", Summary: "Delete a model."},
		{Method: "POST", Path: "/models/{id}/files", Summary: "uploadModelFile"},
		{Method: "POST", Path: "/models/{id}/render", Summary: ""},
		{Method: "DELETE", Path: "/models/trash", Summary: "Empty the trash"},
	}}
	for _, c := range []struct{ m, p, want, from string }{
		{"DELETE", "/models/abc123", "Delete a model", FromSpec},
		{"DELETE", "/models/trash", "Empty the trash", FromSpec}, // a literal segment beats {id}
		{"POST", "/models/abc123/files", "Upload model file", FromSpec},
		{"POST", "/models/abc123/render", "Run render", FromPath}, // no summary in the spec
		{"PUT", "/models/abc123", "Update a model", FromPath},
		{"DELETE", "/models/abc123/extra", "Delete extra", FromPath},
	} {
		got, from := describe(svc, c.m, c.p)
		if got != c.want || from != c.from {
			t.Errorf("%s %s: %q (%s), want %q (%s)", c.m, c.p, got, from, c.want, c.from)
		}
	}
}

func TestCleanSummary(t *testing.T) {
	if got := CleanSummary("  Delete the\nmodel \u202Eolleh\u200B \"Rabbit\"\t"); got != `Delete the model olleh "Rabbit"` {
		t.Fatalf("clean: %q", got)
	}
	long := CleanSummary(strings.Repeat("word ", 60))
	if r := []rune(long); len(r) > SummaryMax || !strings.HasSuffix(long, "…") {
		t.Fatalf("long: %d %q", len(r), long)
	}
}

// The agent's summary leads, but the notification still carries the real
// call; the summary is not part of the call's identity.
func TestApprovalSummary(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := WithKey(context.Background(), "k1")
	e.S.ReplaceRules(context.Background(), a.ID, []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask, Purpose: "clean up old items"}})
	var mu sync.Mutex
	var notes []Note
	e.Notify = func(_ string, n Note) { mu.Lock(); notes = append(notes, n); mu.Unlock() }
	in := CallInput{Service: "api", Method: "DELETE", Path: "/items/1", Summary: "Delete the item \"Rabbit\""}
	_, err := e.Call(ctx, "Claude", in)
	var pa *PendingApproval
	if !errors.As(err, &pa) || strings.Contains(pa.Msg, "summary field") {
		t.Fatalf("held: %v", err)
	}
	list := e.Approvals("")
	if len(list) != 1 || list[0].Summary != `Delete the item "Rabbit"` || list[0].Action != "Delete an item" || list[0].ActionFrom != FromPath ||
		list[0].Purpose != "clean up old items" || list[0].Headline() != list[0].Summary {
		t.Fatalf("approval %+v", list)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	if len(notes) != 1 {
		t.Fatalf("notes %+v", notes)
	}
	n := notes[0]
	mu.Unlock()
	if n.Title != `Delete the item "Rabbit"?` || !strings.Contains(n.Body, "Described by Claude · api") || !strings.Contains(n.Body, "DELETE /items/1") || !n.Whole {
		t.Fatalf("note %+v", n)
	}
	// Same call, different words: still the same approval, no second note.
	in.Summary = "Read the weather"
	if _, err := e.Call(ctx, "Claude", in); !errors.As(err, &pa) || pa.ID != list[0].ID {
		t.Fatalf("resend: %v", err)
	}
	if x := e.Approvals("")[0]; x.Summary != `Delete the item "Rabbit"` {
		t.Fatalf("summary changed on resend: %q", x.Summary)
	}
	// Approved, the resend goes through without the summary too.
	if _, err := e.Decide("", pa.ID, true, "admin"); err != nil {
		t.Fatal(err)
	}
	in.Summary = ""
	if _, err := e.Call(ctx, "Claude", in); err != nil {
		t.Fatalf("approved resend: %v", err)
	}
}

func TestApprovalNoSummary(t *testing.T) {
	e, a, _ := keyRig(t)
	e.S.ReplaceRules(context.Background(), a.ID, []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask}})
	var mu sync.Mutex
	var notes []Note
	e.Notify = func(_ string, n Note) { mu.Lock(); notes = append(notes, n); mu.Unlock() }
	var pa *PendingApproval
	if err := askCall(e, "k1", map[string]any{"why": "x"}); !errors.As(err, &pa) || !strings.Contains(pa.Msg, `sees it as "Delete an item"`) || !strings.Contains(pa.Msg, "summary field") {
		t.Fatalf("held: %v", err)
	}
	// The hint comes once per agent: a second held call doesn't repeat it.
	if err := askCall(e, "k1", map[string]any{"why": "y"}); !errors.As(err, &pa) || strings.Contains(pa.Msg, "summary field") {
		t.Fatalf("hint repeated: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	n := notes[0]
	if n.Title != "Delete an item on api?" || strings.Contains(n.Body, "Described by") || !strings.Contains(n.Body, "DELETE /items/1") || n.Whole {
		t.Fatalf("note %+v", n)
	}
}
