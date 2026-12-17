package admin

import (
	"strings"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// An approved suggestion keeps the agent's purpose on its rule, credited to
// the agent. The credit lasts only while the text is the agent's: the UI
// can't move it to a rule or text the agent didn't write.
func TestRulePurpose(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"x","base_url":"https://x.example.com","auth_type":"bearer"}`)
	sid := svc["id"].(string)
	if _, _, err := r.s.E.S.AddSuggested(sid, "claude", "", []store.Suggested{
		{Method: "GET", Path: "/issues", Note: "lists issues", Purpose: "read open issues for the weekly summary"},
		{Method: "POST", Path: "/issues", Note: "creates an issue"}}); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"GET","path":"/issues"},{"method":"POST","path":"/issues"}]}`); st != 200 {
		t.Fatalf("approve: %d", st)
	}
	rs, _ := r.s.E.S.Rules(sid)
	by := map[string]string{}
	for _, x := range rs {
		by[x.Method] = x.Purpose + " | " + x.PurposeBy
	}
	if by["GET"] != "read open issues for the weekly summary | claude" || by["POST"] != "creates an issue | claude" {
		t.Fatalf("rules after approval: %q", by)
	}

	put := func(body string) map[string]string {
		t.Helper()
		if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/rules", body); st != 200 {
			t.Fatalf("put rules: %d", st)
		}
		rs, _ := r.s.E.S.Rules(sid)
		out := map[string]string{}
		for _, x := range rs {
			out[x.Method+" "+x.Pattern] = x.Purpose + " | " + x.PurposeBy
		}
		return out
	}
	// Saved back unchanged: still the agent's.
	got := put(`[{"method":"GET","pattern":"/issues","effect":"allow","purpose":"read open issues for the weekly summary","purpose_by":"claude"},
		{"method":"POST","pattern":"/issues","effect":"deny","purpose":"edited by me","purpose_by":"claude"},
		{"method":"GET","pattern":"/users","effect":"allow","purpose":"forged","purpose_by":"claude"}]`)
	if got["GET /issues"] != "read open issues for the weekly summary | claude" {
		t.Errorf("unchanged purpose lost its author: %q", got)
	}
	if got["POST /issues"] != "edited by me | " || got["GET /users"] != "forged | " {
		t.Errorf("edited or new purpose still credited to the agent: %q", got)
	}
	// Capped like any agent text.
	got = put(`[{"method":"GET","pattern":"/issues","effect":"allow","purpose":"` + strings.Repeat("y", 300) + `"}]`)
	if v := got["GET /issues"]; len(v) != 200+len(" | ") {
		t.Errorf("purpose not capped: %d", len(v))
	}
}
