package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sparekey-mcp/internal/rules"
)

// Rules with query conditions (Synology-style APIs that pick the
// operation by query parameter): calls, the body bypass, handle re-checks
// and Always allow.
func TestQueryRules(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	if err := e.S.ReplaceRules(ctx, a.ID, []rules.Rule{
		{Method: "*", Pattern: "/entry.cgi?api=List&method=list", Effect: rules.Allow},
		{Method: "*", Pattern: "/entry.cgi?api=List&method=*", Effect: rules.Ask},
	}); err != nil {
		t.Fatal(err)
	}
	kctx := WithKey(ctx, "k1")
	do := func(m string, q map[string]any, body any) error {
		_, err := e.Call(kctx, "agent", CallInput{Service: "api", Method: m, Path: "/entry.cgi", Query: q, Body: body})
		return err
	}
	list := map[string]any{"api": "List", "method": "list", "version": 2}
	if err := do("GET", list, nil); err != nil {
		t.Fatalf("allowed: %v", err)
	}
	if err := do("GET", nil, nil); err == nil {
		t.Fatal("no query passed")
	}
	if err := do("GET", map[string]any{"api": "List", "method": []any{"list", "delete"}}, nil); err == nil || isAsk(err) {
		t.Fatalf("repeated name meets no condition: %v", err)
	}
	// The body can't set a checked name: servers read it there too.
	for _, b := range []any{"method=delete", map[string]any{"method": "delete"}} {
		if err := do("POST", list, b); err == nil || !strings.Contains(err.Error(), "only in query") {
			t.Fatalf("body %v: %v", b, err)
		}
	}
	if _, err := e.Call(kctx, "agent", CallInput{Service: "api", Method: "POST", Path: "/entry.cgi", Query: list, RawBody: []byte("x"), FormNames: []string{"Method"}}); err == nil {
		t.Fatal("form field passed")
	}
	if err := do("POST", list, map[string]any{"name": "a"}); err != nil {
		t.Fatalf("other body: %v", err)
	}
	// Handles re-check with their query.
	if !e.StillAllowed(kctx, "api", "GET", "/entry.cgi", list) || e.StillAllowed(kctx, "api", "GET", "/entry.cgi", nil) {
		t.Fatal("StillAllowed ignores the query")
	}
	// Always allow keeps the conditions, with this call's values.
	var pa *PendingApproval
	del := map[string]any{"api": "List", "method": "delete"}
	if err := do("GET", del, nil); !errors.As(err, &pa) {
		t.Fatalf("held: %v", err)
	}
	if _, err := e.AlwaysAllow(ctx, "", pa.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	rs, _ := e.S.Rules(a.ID)
	if !hasRule(rs, rules.Rule{Method: "GET", Pattern: "/entry.cgi?api=List&method=delete"}) {
		t.Fatalf("rules: %+v", rs)
	}
	if err := do("GET", del, nil); err != nil {
		t.Fatalf("after always: %v", err)
	}
	if err := do("GET", map[string]any{"api": "List", "method": "rename"}, nil); !isAsk(err) {
		t.Fatalf("other methods must still ask: %v", err)
	}
}

func TestSuggestQueryPath(t *testing.T) {
	for _, p := range []string{"/webapi/entry.cgi?api=SYNO.FileStation.List&method=list", "/x/{id}?op=*"} {
		if _, err := suggestPath(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{"/x?a", "/x?a=b c", "/x/*?a=1"} {
		if _, err := suggestPath(p); err == nil {
			t.Errorf("%s: accepted", p)
		}
	}
}

func isAsk(err error) bool {
	var pa *PendingApproval
	return errors.As(err, &pa)
}
