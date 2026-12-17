package mcpsrv

import (
	"context"
	"strings"
	"testing"

	"sparekey-mcp/internal/rules"
)

// A method filter narrows the matches, never what the service allows: a
// DELETE search on a read-only service must not say nothing is allowed.
func TestSearchMethodFilter(t *testing.T) {
	e, svc, _ := fileRig(t) // GET /*, GET /files/*, POST /upload
	ctx := context.Background()
	run := func(m string) string {
		t.Helper()
		res, err := search(ctx, e, searchIn{Service: "api", Method: m})
		if err != nil {
			t.Fatal(err)
		}
		return resultText(text(res))
	}
	out := run("DELETE")
	if !strings.Contains(out, "allowed_total: 3") || strings.Contains(out, "Nothing is allowed") ||
		!strings.Contains(out, "No allowed DELETE operation on this service; 3 other operations are allowed") {
		t.Fatalf("DELETE: %s", out)
	}
	if out := run("*"); !strings.Contains(out, "matches: 3") || strings.Contains(out, "hint") {
		t.Fatalf("*: %s", out)
	}
	if out := run("head"); !strings.Contains(out, "matches: 2") || strings.Contains(out, "/upload") {
		t.Fatalf("head: %s", out)
	}
	if out := run("post"); !strings.Contains(out, "matches: 1") || !strings.Contains(out, "/upload") {
		t.Fatalf("post: %s", out)
	}
	// A "*" rule allows every method, so it is a DELETE match.
	if err := e.S.ReplaceRules(ctx, svc.ID, []rules.Rule{{Method: "*", Pattern: "/notes/**", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	if out := run("DELETE"); !strings.Contains(out, "matches: 1") || !strings.Contains(out, "/notes/**") {
		t.Fatalf("DELETE under a * rule: %s", out)
	}
	// Nothing at all allowed: the usual hint, whatever the filter.
	if err := e.S.ReplaceRules(ctx, svc.ID, nil); err != nil {
		t.Fatal(err)
	}
	if out := run("DELETE"); !strings.Contains(out, "allowed_total: 0") || !strings.Contains(out, "Nothing is allowed on this service yet") {
		t.Fatalf("empty: %s", out)
	}
}
