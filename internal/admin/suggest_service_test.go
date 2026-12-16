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
	if st, out := r.do(boss, "POST", "/api/service-suggestions/"+list[0].ID+"/accept", `{"service_id":"`+sid+`","grant_key":true}`); st != 200 || out["paths"].(float64) != 1 {
		t.Fatalf("accept: %d %v", st, out)
	}
	if p, _ := r.s.E.S.SuggestedList(sid); len(p) != 1 || p[0].KeyID != kid {
		t.Fatalf("paths not moved: %+v", p)
	}
	if ok, _ := r.s.E.S.KeySees(kid, sid); !ok {
		t.Fatal("key not granted")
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
}
