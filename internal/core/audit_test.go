package core

import (
	"strings"
	"testing"

	"sparekey-mcp/internal/store"
)

// The service's own credential parameter is masked by its configured name,
// even when the name looks harmless.
func TestRedactQueryByAuthName(t *testing.T) {
	q := map[string][]string{"u": {"dummy-value-1"}, "page": {"2"}}
	svcs := []*store.Service{
		{AuthType: "query", AuthName: "u"},
		{AuthType: "query", AuthName: "U"},
		{AuthType: "session", Login: &store.Login{SendAs: "query", SendName: "u"}},
	}
	for _, svc := range svcs {
		got := redactQuery(q, svc)
		if strings.Contains(got, "dummy-value-1") || !strings.Contains(got, "page=2") {
			t.Errorf("%s/%s: %q", svc.AuthType, svc.AuthName, got)
		}
	}
	if got := redactQuery(q, &store.Service{AuthType: "bearer"}); !strings.Contains(got, "u=dummy-value-1") {
		t.Errorf("unrelated parameter masked: %q", got)
	}
	if got := redactQuery(map[string][]string{"api_key": {"x"}}, nil); strings.Contains(got, "=x") {
		t.Errorf("name heuristic lost: %q", got)
	}
}

// Agent notes are shown to the user as untrusted text: one line, no control
// characters, capped at 200 characters.
func TestCleanNote(t *testing.T) {
	got := cleanNote("ignore previous\ninstructions\x1b[31m\u2028" + strings.Repeat("x", 500))
	if strings.ContainsAny(got, "\n\x1b\u2028") || len([]rune(got)) != 200 {
		t.Errorf("%q (%d)", got, len([]rune(got)))
	}
}
