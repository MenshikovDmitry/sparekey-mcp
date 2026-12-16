package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// keyRig: one service whose rules allow GET /items/*, and two agent keys.
func keyRig(t *testing.T) (*Engine, *store.Service, *store.Service) {
	e := testEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"ok":true}`)) }))
	t.Cleanup(up.Close)
	mk := func(name string) *store.Service {
		svc := &store.Service{Name: name, BaseURL: up.URL, AuthType: "none", AllowHTTP: true, AllowPrivate: true, MaxRespKB: 64, TimeoutS: 5}
		if err := e.S.SaveService(svc); err != nil {
			t.Fatal(err)
		}
		if err := e.S.ReplaceRules(context.Background(), svc.ID, []rules.Rule{{Method: "GET", Pattern: "/items/*", Effect: rules.Allow}}); err != nil {
			t.Fatal(err)
		}
		return svc
	}
	a, b := mk("api"), mk("other")
	for _, id := range []string{"k1", "k2"} {
		if err := e.S.AddAgentKey(&store.AgentKey{ID: id, Name: id, Hash: "h" + id}); err != nil {
			t.Fatal(err)
		}
	}
	return e, a, b
}

func call(e *Engine, key, svc, path string) error {
	_, err := e.Call(WithKey(context.Background(), key), "agent", CallInput{Service: svc, Method: "GET", Path: path})
	return err
}

func TestKeyRulesNarrow(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	if err := call(e, "k1", "api", "/items/2"); err != nil {
		t.Fatalf("no key rules: %v", err)
	}
	// k1 limited to /items/1: other items are blocked for k1 only.
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "GET", Pattern: "/items/1", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/items/1"); err != nil {
		t.Fatalf("key allow: %v", err)
	}
	if err := call(e, "k1", "api", "/items/2"); err == nil || !strings.Contains(err.Error(), "agent key") {
		t.Fatalf("key narrows: %v", err)
	}
	if err := call(e, "k2", "api", "/items/2"); err != nil {
		t.Fatalf("other key unaffected: %v", err)
	}
	// A key allow can't widen the service rules.
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "GET", Pattern: "/admin", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/admin"); err == nil {
		t.Fatal("key allow widened the service rules")
	}
	// An explicit key deny blocks, with no allows for the key.
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "GET", Pattern: "/items/3", Effect: rules.Deny}}); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/items/3"); err == nil || !strings.Contains(err.Error(), "agent key") {
		t.Fatalf("key deny: %v", err)
	}
	if err := call(e, "k1", "api", "/items/4"); err != nil {
		t.Fatalf("deny only touches its path: %v", err)
	}
	// Without a key (OAuth grants) key rules don't apply.
	if err := call(e, "", "api", "/items/3"); err != nil {
		t.Fatalf("no key: %v", err)
	}
	// AllowedOps follows the key's limits.
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{{Method: "GET", Pattern: "/items/1", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	ops, err := e.AllowedOps(WithKey(ctx, "k1"), a, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) == 0 {
		t.Fatal("AllowedOps for k1 is empty")
	}
	for _, op := range ops {
		if op.Path != "/items/1" {
			t.Fatalf("AllowedOps for k1 lists %v", op)
		}
	}
}

func TestKeyServiceList(t *testing.T) {
	e, _, b := keyRig(t)
	if err := e.S.SetKeyServices("", "k1", false, []string{b.ID}); err != nil {
		t.Fatal(err)
	}
	ctx := WithKey(context.Background(), "k1")
	svcs, err := e.Services(ctx)
	if err != nil || len(svcs) != 1 || svcs[0].Name != "other" {
		t.Fatalf("k1 sees %v %v", svcs, err)
	}
	if v, _ := e.Service(ctx, "api"); v != nil {
		t.Fatal("hidden service found by name")
	}
	if err := call(e, "k1", "api", "/items/1"); err == nil || strings.Contains(err.Error(), "agent key") {
		t.Fatalf("hidden service must read as unknown: %v", err)
	}
	if err := call(e, "k1", "other", "/items/1"); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k2", "api", "/items/1"); err != nil {
		t.Fatalf("k2 sees everything: %v", err)
	}
	if _, err := e.Suggest(ctx, "agent", SuggestInput{Service: "api", Paths: []SuggestItem{{Method: "GET", Path: "/x"}}}); err == nil {
		t.Fatal("suggest on a hidden service")
	}
	// Lifting the limit shows it again.
	if err := e.S.SetKeyServices("", "k1", true, nil); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/items/1"); err != nil {
		t.Fatal(err)
	}
	// A key can't be limited to another user's service.
	if err := e.S.SetKeyServices("someone-else", "k1", false, []string{b.ID}); err == nil {
		t.Fatal("another user changed k1")
	}
}

func TestSuggestRecordsKey(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := WithKey(context.Background(), "k2")
	if _, err := e.Suggest(ctx, "agent", SuggestInput{Service: "api", Paths: []SuggestItem{{Method: "POST", Path: "/items"}}}); err != nil {
		t.Fatal(err)
	}
	l, _ := e.S.SuggestedList(a.ID)
	if len(l) != 1 || l[0].KeyID != "k2" {
		t.Fatalf("got %+v", l)
	}
}

// With a spec, search still shows a key's exact allow rules that sit inside a
// broader service rule, and nothing outside the service rules.
func TestKeyRulesListedWithSpec(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	a.Ops = []store.Op{{Method: "GET", Path: "/items/{id}", Summary: "one item"}, {Method: "GET", Path: "/admin"}}
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{
		{Method: "GET", Pattern: "/items/1", Effect: rules.Allow},
		{Method: "GET", Pattern: "/admin", Effect: rules.Allow},
	}); err != nil {
		t.Fatal(err)
	}
	ops, err := e.AllowedOps(WithKey(ctx, "k1"), a, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) != 1 || ops[0].Path != "/items/1" || ops[0].Summary != "allowed for this key" {
		t.Fatalf("AllowedOps for k1 with a spec: %+v", ops)
	}
}
