package admin

import (
	"testing"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// The review step saves in one call: each item's own effect wins over the
// batch effect, items without one fall back to the batch (and to Writes),
// and a bad effect refuses the whole call.
func TestApproveSuggestedPerItemEffect(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"notes","base_url":"https://notes.example.com","auth_type":"bearer"}`)
	sid := svc["id"].(string)
	r.s.E.S.AddSuggested(sid, "agent", "", []store.Suggested{
		{Method: "GET", Path: "/notes"}, {Method: "POST", Path: "/notes"}, {Method: "DELETE", Path: "/notes/{id}"},
		{Method: "GET", Path: "/tags"}, {Method: "PUT", Path: "/tags/{id}"}})

	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"GET","path":"/notes","effect":"deny"}]}`); st != 400 {
		t.Fatalf("effect deny accepted: %d", st)
	}
	if rs, _ := r.s.E.S.Rules(sid); len(rs) != 0 {
		t.Fatalf("a refused call made rules: %+v", rs)
	}
	st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"effect":"allow","items":[
		{"method":"GET","path":"/notes","effect":"ask"},
		{"method":"POST","path":"/notes","effect":"allow"},
		{"method":"DELETE","path":"/notes/{id}","effect":"ask"},
		{"method":"GET","path":"/tags"}]}`)
	if st != 200 {
		t.Fatal("approve", st)
	}
	want := map[string]rules.Effect{"GET /notes": rules.Ask, "POST /notes": rules.Allow, "DELETE /notes/{id}": rules.Ask, "GET /tags": rules.Allow}
	rs, _ := r.s.E.S.Rules(sid)
	if len(rs) != len(want) {
		t.Fatalf("rules: %+v", rs)
	}
	for _, x := range rs {
		if want[x.Method+" "+x.Pattern] != x.Effect {
			t.Fatalf("%s %s: %s, want %s", x.Method, x.Pattern, x.Effect, want[x.Method+" "+x.Pattern])
		}
	}
	// Without a batch effect, an item with none falls back to Writes: a
	// change asks.
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"PUT","path":"/tags/{id}"}]}`); st != 200 {
		t.Fatal("approve put", st)
	}
	if d := rules.Decide(must(r.s.E.S.Rules(sid)), "PUT", "/tags/1", false); d == nil || d.Effect != rules.Ask {
		t.Fatalf("PUT /tags/{id}: %+v", d)
	}
	if l, _ := r.s.E.S.SuggestedList(sid); len(l) != 0 {
		t.Fatalf("still on the review list: %+v", l)
	}
}

func must[T any](v T, _ error) T { return v }
