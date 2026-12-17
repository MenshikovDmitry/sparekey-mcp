package core

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"sparekey-mcp/internal/rules"
)

func TestAlwaysAllow(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	if err := e.S.ReplaceRules(ctx, a.ID, []rules.Rule{
		{Method: "GET", Pattern: "/items/*", Effect: rules.Allow},
		{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask},
	}); err != nil {
		t.Fatal(err)
	}
	var pa *PendingApproval
	if err := askCall(e, "k1", nil); !errors.As(err, &pa) || !strings.HasSuffix(pa.URL, "/#/approvals/"+pa.ID) && pa.URL != "" {
		t.Fatalf("held: %v", err)
	}
	if _, err := e.AlwaysAllow(ctx, "someone-else", pa.ID, "x"); err == nil {
		t.Fatal("another user made a rule")
	}
	x, err := e.AlwaysAllow(ctx, "", pa.ID, "admin")
	if err != nil || x.State != Approved {
		t.Fatalf("always: %+v %v", x, err)
	}
	rs, _ := e.S.Rules(a.ID)
	if d := rules.Decide(rs, "DELETE", "/items/1", false); d == nil || d.Effect != rules.Allow || d.Pattern != "/items/1" {
		t.Fatalf("rule %+v", d)
	}
	if d := rules.Decide(rs, "DELETE", "/items/2", false); d == nil || d.Effect != rules.Ask {
		t.Fatalf("other items must still ask: %+v", d)
	}
	// The approved call goes through, and so does the next one, with no ask.
	for i := 0; i < 2; i++ {
		if err := askCall(e, "k1", nil); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	if _, err := e.AlwaysAllow(ctx, "", pa.ID, "admin"); err == nil {
		t.Fatal("decided twice")
	}
}

func TestAlwaysAllowNotForWildcardPath(t *testing.T) {
	if rules.Literal("/items/*") || rules.Literal("/items/{id}") || rules.Literal("/a/**") || !rules.Literal("/items/1") || !rules.Literal("/") {
		t.Fatal("Literal")
	}
}

func TestApprovalNote(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	e.S.ReplaceRules(ctx, a.ID, []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask}})
	var mu sync.Mutex
	var notes []Note
	e.Notify = func(_ string, n Note) { mu.Lock(); notes = append(notes, n); mu.Unlock() }
	askCall(e, "k1", nil)
	askCall(e, "k1", map[string]any{"why": strings.Repeat("x", 700)})
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(notes) != 2 {
		t.Fatalf("notes %+v", notes)
	}
	byWhole := map[bool]Note{}
	for _, n := range notes {
		byWhole[n.Whole] = n
		if n.Approval == "" || n.URL != "/#/approvals/"+n.Approval {
			t.Fatalf("note %+v", n)
		}
	}
	if _, ok := byWhole[true]; !ok {
		t.Fatal("a bodyless call should show whole")
	}
	if _, ok := byWhole[false]; !ok {
		t.Fatal("a call with a body is not whole")
	}
	for _, x := range e.Approvals("") {
		if x.Body == "" {
			if x.Truncated || x.BodyFull != "" || !x.CanAlways {
				t.Fatalf("no body: %+v", x)
			}
			continue
		}
		if !x.Truncated || x.FullCut || !strings.HasSuffix(x.Body, "…") || len(x.BodyFull) < 700 {
			t.Fatalf("long body: truncated %v full_cut %v len %d", x.Truncated, x.FullCut, len(x.BodyFull))
		}
	}
}

// A key's own ask rule wins over a service allow, so a service rule would
// change nothing: Always allow is not offered.
func TestAlwaysAllowNotForKeyAsk(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	e.S.ReplaceRules(ctx, a.ID, []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Allow}})
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask}}); err != nil {
		t.Fatal(err)
	}
	var pa *PendingApproval
	if err := askCall(e, "k1", nil); !errors.As(err, &pa) {
		t.Fatalf("held: %v", err)
	}
	if l := e.Approvals(""); len(l) != 1 || l[0].CanAlways {
		t.Fatalf("%+v", l)
	}
	if _, err := e.AlwaysAllow(ctx, "", pa.ID, "admin"); err == nil {
		t.Fatal("made a service rule for a key ask")
	}
}
