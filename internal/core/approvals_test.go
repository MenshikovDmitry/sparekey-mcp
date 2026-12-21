package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sparekey-mcp/internal/rules"
)

func askCall(e *Engine, key string, body any) error {
	_, err := e.Call(WithKey(context.Background(), key), "agent", CallInput{Service: "api", Method: "DELETE", Path: "/items/1", Body: body})
	return err
}

func TestAskApproveOnce(t *testing.T) {
	e, a, _ := keyRig(t)
	var notes atomic.Int32
	e.Notify = func(string, Note) { notes.Add(1) }
	if err := e.S.ReplaceRules(context.Background(), a.ID, []rules.Rule{
		{Method: "GET", Pattern: "/items/*", Effect: rules.Allow},
		{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask},
	}); err != nil {
		t.Fatal(err)
	}
	err := askCall(e, "k1", map[string]any{"token": "abc", "why": "cleanup"})
	var pa *PendingApproval
	if !errors.As(err, &pa) || pa.State != Pending || !strings.Contains(err.Error(), "check_approval") {
		t.Fatalf("held: %v", err)
	}
	// The same call again is still the same pending approval, with no new note.
	if err := askCall(e, "k1", map[string]any{"why": "cleanup", "token": "abc"}); !errors.As(err, &pa) || pa.ID == "" {
		t.Fatalf("retry: %v", err)
	}
	list := e.Approvals("")
	if len(list) != 1 || list[0].Method != "DELETE" || strings.Contains(list[0].Body, "abc") {
		t.Fatalf("list %+v", list)
	}
	time.Sleep(50 * time.Millisecond)
	if n := notes.Load(); n != 1 {
		t.Fatalf("notes %d", n)
	}
	// Another key's identical call is a separate approval.
	if err := askCall(e, "k2", map[string]any{"why": "cleanup", "token": "abc"}); !errors.As(err, &pa) || pa.ID == list[0].ID {
		t.Fatalf("other key shares the approval: %v", err)
	}
	// Another user can't decide it.
	if _, err := e.Decide("someone-else", list[0].ID, true, "x"); err == nil {
		t.Fatal("another user approved")
	}
	if _, err := e.Decide("", list[0].ID, true, "admin"); err != nil {
		t.Fatal(err)
	}
	ctx := WithKey(context.Background(), "k1")
	if x, err := e.CheckApproval(ctx, list[0].ID, 0); err != nil || x.State != Approved {
		t.Fatalf("check: %+v %v", x, err)
	}
	if _, err := e.CheckApproval(WithKey(context.Background(), "k2"), list[0].ID, 0); err == nil {
		t.Fatal("another key read the approval")
	}
	// A different body is a different call.
	if err := askCall(e, "k1", map[string]any{"why": "other"}); !errors.As(err, &pa) {
		t.Fatalf("changed body went through: %v", err)
	}
	if err := askCall(e, "k1", map[string]any{"why": "cleanup", "token": "abc"}); err != nil {
		t.Fatalf("approved call: %v", err)
	}
	if err := askCall(e, "k1", map[string]any{"why": "cleanup", "token": "abc"}); !errors.As(err, &pa) {
		t.Fatalf("approval used twice: %v", err)
	}
	// GET stays allowed without asking.
	if err := call(e, "k1", "api", "/items/1"); err != nil {
		t.Fatal(err)
	}
	logs, _ := e.S.AuditList("", "", "ask", 50)
	if len(logs) == 0 {
		t.Fatal("no ask audit row")
	}
	if logs, _ := e.S.AuditList("", "", "approve", 50); len(logs) != 1 {
		t.Fatalf("approve audit rows %d", len(logs))
	}
}

func TestAskDeny(t *testing.T) {
	e, a, _ := keyRig(t)
	e.S.ReplaceRules(context.Background(), a.ID, []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask}})
	askCall(e, "k1", nil)
	id := e.Approvals("")[0].ID
	if _, err := e.Decide("", id, false, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Decide("", id, true, "admin"); err == nil {
		t.Fatal("decided twice")
	}
	var d *Denied
	if err := askCall(e, "k1", nil); !errors.As(err, &d) || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("denied call: %v", err)
	}
}

func TestKeyAskNarrows(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	// A key's ask turns an allowed call into ask for that key only.
	e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "GET", Pattern: "/items/2", Effect: rules.Ask}})
	var pa *PendingApproval
	if err := call(e, "k1", "api", "/items/2"); !errors.As(err, &pa) {
		t.Fatalf("key ask: %v", err)
	}
	if err := call(e, "k1", "api", "/items/3"); err != nil {
		t.Fatalf("ask only touches its path: %v", err)
	}
	if err := call(e, "k2", "api", "/items/2"); err != nil {
		t.Fatalf("other key: %v", err)
	}
	// It never opens what the service doesn't allow.
	e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "DELETE", Pattern: "/items/2", Effect: rules.Ask}})
	if err := askCall(e, "k1", nil); errors.As(err, &pa) || err == nil {
		t.Fatalf("key ask widened: %v", err)
	}
}

func TestAskCap(t *testing.T) {
	e, a, _ := keyRig(t)
	e.S.ReplaceRules(context.Background(), a.ID, []rules.Rule{{Method: "DELETE", Pattern: "/items/*", Effect: rules.Ask}})
	for i := range MaxPendingPerAgent {
		askCall(e, "k1", i)
	}
	var d *Denied
	if err := askCall(e, "k1", "one more"); !errors.As(err, &d) || !strings.Contains(err.Error(), "your calls") {
		t.Fatalf("agent cap: %v", err)
	}
	// One looping agent doesn't block the user's other agents.
	var pa *PendingApproval
	if err := askCall(e, "k2", "other agent"); !errors.As(err, &pa) {
		t.Fatalf("other agent blocked: %v", err)
	}
	// The user-wide cap still holds across agents (connected apps here).
	n := MaxPendingPerAgent + 1
	for i := 0; n < MaxPendingPerUser; i++ {
		ctx := WithCaller(context.Background(), fmt.Sprintf("app%d", i/MaxPendingPerAgent))
		if _, err := e.Call(ctx, "app", CallInput{Service: "api", Method: "DELETE", Path: "/items/1", Body: i}); errors.As(err, &pa) {
			n++
		}
	}
	ctx := WithCaller(context.Background(), "app-last")
	if _, err := e.Call(ctx, "app", CallInput{Service: "api", Method: "DELETE", Path: "/items/1", Body: "x"}); !errors.As(err, &d) || !strings.Contains(err.Error(), "already waiting") {
		t.Fatalf("user cap: %v", err)
	}
}

func TestCredentialExpiry(t *testing.T) {
	e, a, _ := keyRig(t)
	if err := e.S.SetCredExpires("", a.ID, time.Now().Add(-time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	var d *Denied
	if err := call(e, "k1", "api", "/items/1"); !errors.As(err, &d) || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expired credential: %v", err)
	}
	e.S.SetCredExpires("", a.ID, time.Now().Add(time.Hour).UnixMilli())
	if err := call(e, "k1", "api", "/items/1"); err != nil {
		t.Fatal(err)
	}
}

func TestBodyPreview(t *testing.T) {
	got := bodyPreview([]byte(`{"name":"x","api_key":"s3cret","n":5,"Password":12}`), false, func(s string) string { return strings.ReplaceAll(s, "x", "[x]") })
	if strings.Contains(got, "s3cret") || strings.Contains(got, "12") || !strings.Contains(got, `"[x]"`) {
		t.Fatalf("preview %s", got)
	}
	if bodyPreview([]byte("abc"), true, nil) != "(file, 3 bytes)" {
		t.Fatal("file preview")
	}
}
