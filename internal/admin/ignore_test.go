package admin

import (
	"context"
	"testing"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// Ignore drops suggestions as if they were never made: no rule, no
// decline, and the agent can suggest them again at once.
func TestIgnoreSuggestions(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	other, _, _ := r.browser(ssotest.User{Sub: "o", Email: "o@example.org", Verified: true, Groups: []string{"users"}})
	_, me := r.do(boss, "GET", "/api/me", "")
	owner := me["user"].(map[string]any)["id"].(string)
	ctx := core.WithOwner(context.Background(), owner)

	// Paths on a service.
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"notes","base_url":"https://notes.example.com","auth_type":"bearer"}`)
	sid := svc["id"].(string)
	r.s.E.S.AddSuggested(sid, "agent", "", []store.Suggested{{Method: "GET", Path: "/notes"}, {Method: "DELETE", Path: "/notes/{id}"}, {Method: "POST", Path: "/notes"}})
	if st, _ := r.do(other, "POST", "/api/services/"+sid+"/suggested/ignore", `{"all":true}`); st != 404 {
		t.Fatalf("another user ignored them: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/ignore", `{"items":[{"method":"DELETE","path":"/notes/{id}"}]}`); st != 200 {
		t.Fatal("ignore one", st)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/ignore", `{}`); st != 400 {
		t.Fatal("ignore nothing", st)
	}
	if l, _ := r.s.E.S.SuggestedList(sid); len(l) != 2 {
		t.Fatalf("left: %+v", l)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/ignore", `{"all":true}`); st != 200 {
		t.Fatal("ignore all", st)
	}
	if l, _ := r.s.E.S.SuggestedList(sid); len(l) != 0 {
		t.Fatalf("left after ignore all: %+v", l)
	}
	if dl, _ := r.s.E.S.DeclinedList(sid); len(dl) != 0 {
		t.Fatalf("ignore declined: %+v", dl)
	}
	if rs, _ := r.s.E.S.Rules(sid); len(rs) != 0 {
		t.Fatalf("ignore made rules: %+v", rs)
	}
	res, err := r.s.E.Suggest(ctx, "agent", core.SuggestInput{Service: "notes", Paths: []core.SuggestItem{{Method: "DELETE", Path: "/notes/{id}"}}})
	if err != nil || res.Pending != 1 {
		t.Fatalf("suggest again after ignore: %+v %v", res, err)
	}

	// A proposed service.
	if res, err := r.s.E.SuggestService(ctx, "agent", core.ServiceSuggestInput{Name: "junk", BaseURL: "https://junk.example.com"}); err != nil || res.Status != "pending" {
		t.Fatal(res, err)
	}
	list, _ := r.s.E.S.SuggestedServices(owner)
	if len(list) != 1 {
		t.Fatalf("proposals: %+v", list)
	}
	if st, _ := r.do(other, "POST", "/api/service-suggestions/"+list[0].ID+"/ignore", `{}`); st != 404 {
		t.Fatalf("another user ignored it: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/service-suggestions/"+list[0].ID+"/ignore", `{}`); st != 200 {
		t.Fatal("ignore proposal", st)
	}
	if d, _ := r.s.E.S.DeclinedServices(owner); len(d) != 0 {
		t.Fatalf("ignore declined the proposal: %+v", d)
	}
	if res, err := r.s.E.SuggestService(ctx, "agent", core.ServiceSuggestInput{Name: "junk", BaseURL: "https://junk.example.com"}); err != nil || res.Status != "pending" {
		t.Fatalf("propose again after ignore: %+v %v", res, err)
	}
}
