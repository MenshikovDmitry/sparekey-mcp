package admin

import (
	"context"
	"encoding/json"
	"io"
	"testing"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// An agent's proposed service waits for its owner, is invisible to other
// users, and on accept moves its paths into the new service's review list
// (never the new service's login path) and, if asked, lets the proposing
// key use the service.
func TestServiceSuggestions(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, me := r.do(boss, "GET", "/api/me", "")
	owner := me["user"].(map[string]any)["id"].(string)
	_, k := r.do(boss, "POST", "/api/keys", `{"name":"agent1"}`)
	kid := k["id"].(string)
	if st, _ := r.do(boss, "PUT", "/api/keys/"+kid+"/services", `{"all":false,"services":[]}`); st != 200 {
		t.Fatal("limit key", st)
	}
	ctx := core.WithKey(core.WithOwner(context.Background(), owner), kid)
	for _, n := range []string{"gitea", "junk"} {
		if res, err := r.s.E.SuggestService(ctx, "agent", core.ServiceSuggestInput{Name: n, BaseURL: "https://" + n + ".example.com/api", AuthType: "bearer",
			Paths: []core.SuggestItem{{Method: "GET", Path: "/repos/search"}, {Method: "POST", Path: "/Auth/Login"}}}); err != nil || res.Status != "pending" {
			t.Fatal(res, err)
		}
	}
	resp, _ := boss.Get(r.srv.URL + "/api/service-suggestions")
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var list []store.SuggestedService
	json.Unmarshal(b, &list)
	if len(list) != 2 || list[0].Name != "gitea" {
		t.Fatalf("list: %s", b)
	}
	other, _, _ := r.browser(ssotest.User{Sub: "o", Email: "o@example.com", Verified: true, Groups: []string{"users"}})
	if st, _ := r.do(other, "POST", "/api/service-suggestions/"+list[0].ID+"/decline", `{}`); st != 404 {
		t.Fatalf("another user declined it: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/service-suggestions/"+list[0].ID+"/accept", `{"service_id":"nope"}`); st != 400 {
		t.Fatalf("accept with no service: %d", st)
	}
	st, svc := r.do(boss, "POST", "/api/services", `{"name":"gitea","base_url":"https://gitea.example.com/api","auth_type":"session",
		"login":{"path":"/auth/login","token_from":"json","token_key":"t","send_as":"header","send_name":"X-T"}}`)
	if st != 200 {
		t.Fatal(st, svc)
	}
	sid := svc["id"].(string)
	if ok, _ := r.s.E.S.KeySees(kid, sid); ok {
		t.Fatal("limited key sees the new service before accept")
	}
	st, out := r.do(boss, "POST", "/api/service-suggestions/"+list[0].ID+"/accept", `{"service_id":"`+sid+`","grant_key":true}`)
	if st != 200 || out["paths"].(float64) != 1 {
		t.Fatalf("accept: %d %v", st, out)
	}
	// queued is what "Approve as suggested" sends back to approve: the
	// login path is not in it.
	q, _ := out["queued"].([]any)
	if len(q) != 1 || q[0].(map[string]any)["path"] != "/repos/search" {
		t.Fatalf("queued: %v", out["queued"])
	}
	if p, _ := r.s.E.S.SuggestedList(sid); len(p) != 1 || p[0].KeyID != kid {
		t.Fatalf("paths not moved: %+v", p)
	}
	if ok, _ := r.s.E.S.KeySees(kid, sid); !ok {
		t.Fatal("key not granted")
	}
	qb, _ := json.Marshal(map[string]any{"items": q})
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", string(qb)); st != 200 {
		t.Fatal("approve as suggested", st)
	}
	if rs, _ := r.s.E.S.Rules(sid); len(rs) != 1 || rs[0].Effect != "allow" {
		t.Fatalf("rules after approve as suggested: %+v", rs)
	}
	if st, _ := r.do(boss, "POST", "/api/service-suggestions/"+list[1].ID+"/decline", `{}`); st != 200 {
		t.Fatal("decline", st)
	}
	if left, _ := r.s.E.S.SuggestedServices(owner); len(left) != 0 {
		t.Fatalf("left: %+v", left)
	}
	if res, _ := r.s.E.SuggestService(ctx, "agent", core.ServiceSuggestInput{Name: "junk", BaseURL: "https://junk.example.com"}); res.Status != "declined" {
		t.Fatalf("re-proposed after decline: %+v", res)
	}
	// Review again: the declined proposal is listed and can be put back.
	resp, _ = boss.Get(r.srv.URL + "/api/service-suggestions/declined")
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var dl []store.SuggestedService
	json.Unmarshal(b, &dl)
	if len(dl) != 1 || dl[0].Name != "junk" {
		t.Fatalf("declined list: %s", b)
	}
	if st, _ := r.do(other, "POST", "/api/service-suggestions/"+dl[0].ID+"/restore", `{}`); st != 404 {
		t.Fatalf("another user restored it: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/service-suggestions/"+dl[0].ID+"/restore", `{}`); st != 200 {
		t.Fatal("restore", st)
	}
	if left, _ := r.s.E.S.SuggestedServices(owner); len(left) != 1 || left[0].Name != "junk" {
		t.Fatalf("not back for review: %+v", left)
	}
}

// A declined path can be allowed again from the service page: reads allow,
// changes ask.
func TestAllowDeclinedPath(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"notes","base_url":"https://notes.example.com","auth_type":"bearer"}`)
	sid := svc["id"].(string)
	r.s.E.S.AddSuggested(sid, "agent", "", []store.Suggested{{Method: "GET", Path: "/notes"}, {Method: "DELETE", Path: "/notes/{id}"}})
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/dismiss", `{"all":true}`); st != 200 {
		t.Fatal("dismiss", st)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/declined/allow", `{"method":"POST","path":"/other"}`); st != 400 {
		t.Fatalf("allowed a path that was never declined: %d", st)
	}
	for _, c := range []struct{ m, p, eff string }{{"GET", "/notes", "allow"}, {"DELETE", "/notes/{id}", "ask"}} {
		if st, out := r.do(boss, "POST", "/api/services/"+sid+"/declined/allow", `{"method":"`+c.m+`","path":"`+c.p+`"}`); st != 200 || out["effect"] != c.eff {
			t.Fatalf("%s %s: %d %v", c.m, c.p, st, out)
		}
	}
	if dl, _ := r.s.E.S.DeclinedList(sid); len(dl) != 0 {
		t.Fatalf("still declined: %+v", dl)
	}
	if rs, _ := r.s.E.S.Rules(sid); len(rs) != 2 {
		t.Fatalf("rules: %+v", rs)
	}
}

// The switch: off and on through the admin API, only for the owner.
func TestServiceOffAPI(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"notes","base_url":"https://notes.example.com","auth_type":"bearer"}`)
	sid := svc["id"].(string)
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/off", `{}`); st != 400 {
		t.Fatalf("no off field: %d", st)
	}
	if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/off", `{"off":true}`); st != 200 || out["off"].(float64) == 0 {
		t.Fatalf("off: %d %v", st, out)
	}
	other, _, _ := r.browser(ssotest.User{Sub: "o", Email: "o@example.com", Verified: true, Groups: []string{"users"}})
	if st, _ := r.do(other, "PUT", "/api/services/"+sid+"/off", `{"off":false}`); st != 404 {
		t.Fatalf("another user switched it: %d", st)
	}
	if st, out := r.do(boss, "GET", "/api/services/"+sid, ""); st != 200 || out["off"].(float64) == 0 {
		t.Fatalf("get: %d %v", st, out)
	}
	if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/off", `{"off":false}`); st != 200 || out["off"].(float64) != 0 {
		t.Fatalf("on: %d %v", st, out)
	}
}
