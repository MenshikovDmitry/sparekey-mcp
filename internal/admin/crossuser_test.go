package admin

import (
	"net/http"
	"strings"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// User B (and a signed-out caller) hits every admin API
// route with user A's ids; A's data must be unchanged and never leak.
func TestCrossUserAndSignedOut(t *testing.T) {
	r := newRig(t, false)
	alice, _, _ := r.browser(ssotest.User{Sub: "a", Email: "a@example.org", Verified: true, Username: "alice", Groups: []string{"users"}})
	bob, _, _ := r.browser(ssotest.User{Sub: "b2", Email: "b@example.org", Verified: true, Username: "bob", Groups: []string{"users"}})

	st, svc := r.do(alice, "POST", "/api/services", `{"name":"alicesvc","base_url":"https://api.example.com","auth_type":"bearer"}`)
	if st != 200 {
		t.Fatalf("create svc %d %v", st, svc)
	}
	sid := svc["id"].(string)
	if st, out := r.do(alice, "PUT", "/api/services/"+sid+"/secret/token", `{"value":"dummy-token-aaaa"}`); st != 200 {
		t.Logf("put secret %d %v (may need envelope)", st, out)
	}
	if st, _ := r.do(alice, "PUT", "/api/services/"+sid+"/rules", `[{"method":"GET","pattern":"/x","effect":"allow"}]`); st != 200 {
		t.Fatalf("rules %d", st)
	}
	st, key := r.do(alice, "POST", "/api/keys", `{"name":"alicekey"}`)
	if st != 200 {
		t.Fatalf("key %d", st)
	}
	kid := key["id"].(string)
	if st, _ := r.do(alice, "PUT", "/api/keys/"+kid+"/services", `{"all":false,"services":["`+sid+`"]}`); st != 200 {
		t.Fatalf("key services %d", st)
	}

	routes := []struct{ m, p, b string }{
		{"GET", "/api/services/{s}", ""},
		{"PUT", "/api/services/{s}", `{"name":"pwned","base_url":"https://api.example.com","auth_type":"none"}`},
		{"PUT", "/api/services/{s}/secret/token", `{"value":"bob-token"}`},
		{"PUT", "/api/services/{s}/off", `{"off":true}`},
		{"PUT", "/api/services/{s}/expiry", `{"expires":1}`},
		{"POST", "/api/services/{s}/spec", `{"spec":"{}"}`},
		{"GET", "/api/services/{s}/tree", ""},
		{"PUT", "/api/services/{s}/rules", `[{"method":"*","pattern":"/**","effect":"allow"}]`},
		{"PUT", "/api/services/{s}/notes", `{"method":"GET","path":"/x","note":"bob"}`},
		{"POST", "/api/services/{s}/check", `{}`},
		{"DELETE", "/api/services/{s}/discovered", ""},
		{"GET", "/api/services/{s}/probe-plan", ""},
		{"POST", "/api/services/{s}/probe", `{}`},
		{"POST", "/api/services/{s}/suggested/approve", `{"items":[]}`},
		{"POST", "/api/services/{s}/declined/allow", `{}`},
		{"GET", "/api/services/{s}/keys", ""},
		{"POST", "/api/services/{s}/access", `{"keys":["{k}"]}`},
		{"PUT", "/api/services/{s}/keys/{k}/rules", `[]`},
		{"PUT", "/api/keys/{k}/expiry", `{"expires":1}`},
		{"PUT", "/api/keys/{k}/name", `{"name":"pwned"}`},
		{"PUT", "/api/keys/{k}/services", `{"all":true}`},
		{"DELETE", "/api/keys/{k}", ""},
		{"DELETE", "/api/services/{s}", ""},
		{"GET", "/api/audit?service={s}", ""},
		{"GET", "/api/users", ""},
		{"POST", "/api/users/{k}/disable", `{}`},
		{"PUT", "/api/oauth/paused", `{"paused":true}`},
		{"POST", "/api/oauth/disconnect-all", `{}`},
	}
	for _, who := range []struct {
		name string
		c    *http.Client
	}{{"bob", bob}, {"anon", &http.Client{}}} {
		for _, rt := range routes {
			p := strings.NewReplacer("{s}", sid, "{k}", kid).Replace(rt.p)
			b := strings.NewReplacer("{s}", sid, "{k}", kid).Replace(rt.b)
			st, out := r.do(who.c, rt.m, p, b)
			body := toJSON(out)
			if strings.Contains(body, "alicesvc") || strings.Contains(body, "alicekey") {
				t.Errorf("%s %s %s leaked: %d %s", who.name, rt.m, p, st, body)
			}
			if who.name == "anon" && st != 401 {
				t.Errorf("anon %s %s: %d", rt.m, p, st)
			}
		}
	}
	// Alice's data is untouched.
	st, got := r.do(alice, "GET", "/api/services/"+sid, "")
	if st != 200 || got["name"] != "alicesvc" || got["off"] == true || got["auth_type"] != "bearer" {
		t.Errorf("alice svc changed: %d %s", st, toJSON(got))
	}
	k, _ := r.s.E.S.AgentKey(kid)
	if k.Revoked || k.Name != "alicekey" || k.Expires != 0 {
		t.Errorf("alice key changed: %+v", k)
	}
	rs, _ := r.s.E.S.Rules(sid)
	if len(rs) != 1 || rs[0].Pattern != "/x" {
		t.Errorf("alice rules changed: %+v", rs)
	}
	ksv, _ := r.s.E.S.KeySees(kid, sid)
	if !ksv {
		t.Errorf("alice key lost its service")
	}
	if n, _ := r.s.E.S.PathNotes(sid); len(n) != 0 {
		t.Errorf("bob wrote a note on alice's service: %+v", n)
	}
}
