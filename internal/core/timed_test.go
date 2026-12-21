package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"sparekey-mcp/internal/rules"
)

func del(e *Engine, key, path string, body any) error {
	_, err := e.Call(WithKey(context.Background(), key), "agent", CallInput{Service: "api", Method: "DELETE", Path: path, Body: body})
	return err
}

func held(t *testing.T, err error) *PendingApproval {
	t.Helper()
	var pa *PendingApproval
	if !errors.As(err, &pa) {
		t.Fatalf("not held: %v", err)
	}
	return pa
}

func timedRig(t *testing.T) (*Engine, string) {
	e, a, _ := keyRig(t)
	if err := e.S.ReplaceRules(context.Background(), a.ID, []rules.Rule{
		{Method: "GET", Pattern: "/items/*", Effect: rules.Allow},
		{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask},
		{Method: "POST", Pattern: "/items/*", Effect: rules.Ask},
		{Method: "DELETE", Pattern: "/items/locked", Effect: rules.Deny},
	}); err != nil {
		t.Fatal(err)
	}
	return e, a.ID
}

func TestAllowFor(t *testing.T) {
	e, _ := timedRig(t)
	ctx := context.Background()
	pa := held(t, del(e, "k1", "/items/1", "a"))
	if _, _, err := e.AllowFor(ctx, "", pa.ID, 3*time.Minute, "admin"); err == nil {
		t.Fatal("odd duration accepted")
	}
	if _, _, err := e.AllowFor(ctx, "someone-else", pa.ID, 10*time.Minute, "x"); err == nil {
		t.Fatal("another user allowed it")
	}
	x, g, err := e.AllowFor(ctx, "", pa.ID, 10*time.Minute, "admin")
	if err != nil || x.State != Approved || g.Used != 1 || g.Rule != "DELETE /items/*" {
		t.Fatalf("allow for: %+v %+v %v", x, g, err)
	}
	// The held call goes through once, on its own approval: the count stays.
	if err := del(e, "k1", "/items/1", "a"); err != nil {
		t.Fatal(err)
	}
	// Other ids and bodies under the same rule go through without asking.
	for i := 2; i < 5; i++ {
		if err := del(e, "k1", fmt.Sprintf("/items/%d", i), i); err != nil {
			t.Fatalf("covered call %d: %v", i, err)
		}
	}
	if l := e.TimedList(""); len(l) != 1 || l[0].Used != 4 {
		t.Fatalf("list %+v", l)
	}
	// Not for another agent, another method or a denied path.
	held(t, del(e, "k2", "/items/2", "b"))
	if _, err := e.Call(WithKey(ctx, "k1"), "agent", CallInput{Service: "api", Method: "POST", Path: "/items/2"}); err == nil {
		t.Fatal("POST went through")
	}
	var d *Denied
	if err := del(e, "k1", "/items/locked", nil); !errors.As(err, &d) {
		t.Fatalf("deny rule opened: %v", err)
	}
	logs, _ := e.S.AuditList("", "", "", 100)
	found := false
	for _, l := range logs {
		found = found || strings.Contains(l.Rule, "allowed for a while: "+g.ID)
	}
	if !found {
		t.Fatal("no audit row names the timed allow")
	}
}

func TestAllowForCap(t *testing.T) {
	e, _ := timedRig(t)
	pa := held(t, del(e, "k1", "/items/1", "a"))
	if _, _, err := e.AllowFor(context.Background(), "", pa.ID, time.Hour, "admin"); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < TimedMaxCalls; i++ {
		if err := del(e, "k1", fmt.Sprintf("/items/x%d", i), nil); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}
	held(t, del(e, "k1", "/items/over", nil))
}

func TestAllowForReleasesWaiting(t *testing.T) {
	e, _ := timedRig(t)
	ids := []string{}
	for i := range 3 {
		ids = append(ids, held(t, del(e, "k1", fmt.Sprintf("/items/%d", i), i)).ID)
	}
	other := held(t, del(e, "k2", "/items/9", nil)).ID
	if l := e.Approvals(""); len(l) != 4 {
		t.Fatalf("list %d", len(l))
	} else {
		for _, x := range l {
			if x.ID == ids[0] && x.Like != 2 {
				t.Fatalf("like %d", x.Like)
			}
		}
	}
	if _, g, err := e.AllowFor(context.Background(), "", ids[1], 10*time.Minute, "admin"); err != nil || g.Used != 3 {
		t.Fatalf("%+v %v", g, err)
	}
	for _, x := range e.Approvals("") {
		want := Approved
		if x.ID == other {
			want = Pending
		}
		if x.State != want {
			t.Fatalf("%s is %s", x.ID, x.State)
		}
	}
}

func TestAllowForEnds(t *testing.T) {
	ctx := context.Background()
	start := func(t *testing.T) (*Engine, string, string) {
		e, svc := timedRig(t)
		pa := held(t, del(e, "k1", "/items/1", nil))
		_, g, err := e.AllowFor(ctx, "", pa.ID, 10*time.Minute, "admin")
		if err != nil {
			t.Fatal(err)
		}
		if err := del(e, "k1", "/items/2", nil); err != nil {
			t.Fatal(err)
		}
		return e, svc, g.ID
	}
	t.Run("end now", func(t *testing.T) {
		e, _, id := start(t)
		if err := e.EndTimed("someone-else", id, "x"); err == nil {
			t.Fatal("another user ended it")
		}
		if err := e.EndTimed("", id, "admin"); err != nil {
			t.Fatal(err)
		}
		held(t, del(e, "k1", "/items/3", nil))
	})
	t.Run("rules change", func(t *testing.T) {
		e, svc, _ := start(t)
		rs, _ := e.S.Rules(svc)
		rs = append(rs, rules.Rule{Method: "GET", Pattern: "/other", Effect: rules.Allow})
		if err := e.S.ReplaceRules(ctx, svc, rs); err != nil {
			t.Fatal(err)
		}
		if l := e.TimedList(""); l[0].Ended == 0 || l[0].Why != "rules changed" {
			t.Fatalf("list %+v", l)
		}
		held(t, del(e, "k1", "/items/3", nil))
	})
	t.Run("key rules change", func(t *testing.T) {
		e, svc, _ := start(t)
		if err := e.S.ReplaceKeyRules(ctx, svc, "k1", []rules.Rule{{Method: "GET", Pattern: "/items/9", Effect: rules.Deny}}); err != nil {
			t.Fatal(err)
		}
		held(t, del(e, "k1", "/items/3", nil))
	})
	t.Run("deny", func(t *testing.T) {
		e, _, _ := start(t)
		pa := held(t, e2post(e))
		if _, err := e.Decide("", pa.ID, false, "admin"); err != nil {
			t.Fatal(err)
		}
		held(t, del(e, "k1", "/items/3", nil))
	})
	t.Run("time", func(t *testing.T) {
		e, _, id := start(t)
		e.appr.mu.Lock()
		e.appr.timed[id].Expires = time.Now().Add(-time.Second).UnixMilli()
		e.appr.mu.Unlock()
		held(t, del(e, "k1", "/items/3", nil))
	})
}

func e2post(e *Engine) error {
	_, err := e.Call(WithKey(context.Background(), "k1"), "agent", CallInput{Service: "api", Method: "POST", Path: "/items/1"})
	return err
}

// Rules that changed after a call was held must not be undone by answering
// the old card: Always allow would write an allow more specific than a
// newly added deny.
func TestAnswerAfterRulesChanged(t *testing.T) {
	e, svc := timedRig(t)
	ctx := context.Background()
	pa := held(t, del(e, "k1", "/items/7", nil))
	pb := held(t, del(e, "k1", "/items/8", nil))
	rs, _ := e.S.Rules(svc)
	rs = append(rs, rules.Rule{Method: "DELETE", Pattern: "/items/7", Effect: rules.Deny})
	if err := e.S.ReplaceRules(ctx, svc, rs); err != nil {
		t.Fatal(err)
	}
	if _, err := e.AlwaysAllow(ctx, "", pa.ID, "admin"); !errors.Is(err, errRulesChanged) {
		t.Fatalf("always: %v", err)
	}
	if _, _, err := e.AllowFor(ctx, "", pb.ID, 10*time.Minute, "admin"); !errors.Is(err, errRulesChanged) {
		t.Fatalf("allow for: %v", err)
	}
	rs, _ = e.S.Rules(svc)
	if d := rules.Decide(rs, "DELETE", "/items/7", false); d == nil || d.Effect != rules.Deny {
		t.Fatalf("deny undone: %+v", d)
	}
	// Allow once still works: the call is checked against the rules again
	// when it is sent.
	if _, err := e.Decide("", pb.ID, true, "admin"); err != nil {
		t.Fatal(err)
	}
}
