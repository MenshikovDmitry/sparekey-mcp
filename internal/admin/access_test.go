package admin

import (
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// Adding a service to keys: a limited key gains it, an all-services key
// stays as it is, and another user's key is skipped.
func TestAddAccess(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Groups: []string{"users"}})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"api","base_url":"https://api.example.com","auth_type":"none"}`)
	sid := svc["id"].(string)
	_, k1 := r.do(boss, "POST", "/api/keys", `{"name":"limited"}`)
	_, k2 := r.do(boss, "POST", "/api/keys", `{"name":"all"}`)
	_, fk := r.do(friend, "POST", "/api/keys", `{"name":"fk"}`)
	lim, all, theirs := k1["id"].(string), k2["id"].(string), fk["id"].(string)
	r.do(boss, "PUT", "/api/keys/"+lim+"/services", `{"all":false,"services":[]}`)
	r.do(friend, "PUT", "/api/keys/"+theirs+"/services", `{"all":false,"services":[]}`)
	if st, out := r.do(boss, "POST", "/api/services/"+sid+"/access", `{"keys":["`+lim+`","`+all+`","`+theirs+`"]}`); st != 200 {
		t.Fatalf("access: %d %v", st, out)
	}
	for k, want := range map[string]bool{lim: true, all: true, theirs: false} {
		if sees, _ := r.s.E.S.KeySees(k, sid); sees != want {
			t.Errorf("key %s sees=%v, want %v", k, sees, want)
		}
	}
	if st, _ := r.do(friend, "POST", "/api/services/"+sid+"/access", `{"keys":["`+theirs+`"]}`); st != 404 {
		t.Fatalf("friend used boss's service: %d", st)
	}
}
