package core

import (
	"context"
	"strings"
	"testing"

	"sparekey-mcp/internal/rules"
)

// A default deny names the allowed endpoint that nearly matches, and only
// one this caller can see in search.
func TestDenyNamesNearMiss(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := context.Background()
	set := func(rs ...rules.Rule) {
		t.Helper()
		if err := e.S.ReplaceRules(ctx, a.ID, rs); err != nil {
			t.Fatal(err)
		}
	}
	allow := func(m, p string) rules.Rule { return rules.Rule{Method: m, Pattern: p, Effect: rules.Allow} }
	set(allow("GET", "/raw/{filename}"), allow("GET", "/models/{id}/files"), allow("POST", "/raw/{filename}"))

	err := call(e, "k1", "api", "/raw/files/x.stl")
	if err == nil || !strings.Contains(err.Error(), "closest allowed endpoint is GET /raw/{filename}, but {filename} matches one path segment only") ||
		!strings.Contains(err.Error(), "e.g. to /raw/**") {
		t.Fatalf("span: %v", err)
	}
	err = call(e, "k1", "api", "/models/7/images")
	if err == nil || !strings.Contains(err.Error(), "closest allowed endpoint is GET /models/{id}/files, which does not cover") {
		t.Fatalf("prefix: %v", err)
	}
	if err := call(e, "k1", "api", "/users/1"); err == nil || strings.Contains(err.Error(), "closest") {
		t.Fatalf("unrelated path: %v", err)
	}
	// Other methods are not near misses.
	_, err = e.Call(WithKey(ctx, "k1"), "agent", CallInput{Service: "api", Method: "DELETE", Path: "/raw/files/x.stl"})
	if err == nil || strings.Contains(err.Error(), "closest") {
		t.Fatalf("other method: %v", err)
	}
	// Under a broad deny-all, the hint still comes, since /raw/** would win.
	set(allow("GET", "/raw/{filename}"), rules.Rule{Method: "*", Pattern: "/**", Effect: rules.Deny})
	if err := call(e, "k1", "api", "/raw/files/x.stl"); err == nil || !strings.Contains(err.Error(), "/raw/**") {
		t.Fatalf("broad deny: %v", err)
	}
	// Not when a more specific deny would still block the widened rule.
	set(allow("GET", "/raw/{filename}"), rules.Rule{Method: "GET", Pattern: "/raw/files/**", Effect: rules.Deny})
	if err := call(e, "k1", "api", "/raw/files/x.stl"); err == nil || strings.Contains(err.Error(), "widen") {
		t.Fatalf("specific deny: %v", err)
	}
	// A rule the key's own limits hide is never named.
	set(allow("GET", "/raw/{filename}"), allow("GET", "/items/*"))
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{allow("GET", "/items/1")}); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/raw/files/x.stl"); err == nil || strings.Contains(err.Error(), "closest") {
		t.Fatalf("hidden by key: %v", err)
	}
	if err := call(e, "k2", "api", "/raw/files/x.stl"); err == nil || !strings.Contains(err.Error(), "{filename} matches one path segment") {
		t.Fatalf("other key: %v", err)
	}
	// A key limited to a rule with a placeholder gets the hint too.
	if err := e.S.ReplaceKeyRules(ctx, a.ID, "k1", []rules.Rule{allow("GET", "/raw/{filename}")}); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/raw/files/x.stl"); err == nil || !strings.Contains(err.Error(), "agent key") || !strings.Contains(err.Error(), "{filename} matches one path segment") {
		t.Fatalf("key rule: %v", err)
	}
}
