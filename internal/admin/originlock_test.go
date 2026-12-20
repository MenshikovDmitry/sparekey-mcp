package admin

import (
	"net/http"
	"strings"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// A service's scheme, host and port are fixed at creation, so a typo or a
// stolen session can't point the stored token at another server. The path
// can change, and the credential stays.
func TestServiceOriginLocked(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	body := func(base string) string {
		return `{"name":"api","base_url":"` + base + `","auth_type":"bearer","allow_http":true}`
	}
	st, svc := r.do(boss, "POST", "/api/services", body("https://api.example.com/v1"))
	if st != 200 {
		t.Fatalf("create: %d %v", st, svc)
	}
	sid := svc["id"].(string)
	if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/secret/token", `{"value":"dummy-token-value"}`); st != 200 {
		t.Fatalf("token: %d %v", st, out)
	}
	for _, b := range []string{"https://evil.example.net/v1", "http://api.example.com/v1", "https://api.example.com:8443/v1", "https://api.example.com.evil.net/v1"} {
		st, out := r.do(boss, "PUT", "/api/services/"+sid, body(b))
		if st != 400 || !strings.Contains(out["error"].(string), "new service") {
			t.Errorf("%s: %d %v", b, st, out)
		}
	}
	// Same origin, written differently, new path: saved, token kept.
	st, svc = r.do(boss, "PUT", "/api/services/"+sid, body("https://API.example.com:443/v2/"))
	if st != 200 || svc["base_url"] != "https://API.example.com:443/v2" || len(svc["secrets_set"].([]any)) != 1 {
		t.Fatalf("same origin: %d %v", st, svc)
	}
}

// "Don't show again" on the trust note is saved per user.
func TestTrustNotePerUser(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	pal, _, _ := r.browser(ssotest.User{Sub: "p", Email: "pal@example.com", Verified: true})
	hidden := func(c *http.Client) bool {
		_, m := r.do(c, "GET", "/api/me", "")
		return m["trust_note_hidden"] == true
	}
	if hidden(boss) {
		t.Fatal("hidden before asked")
	}
	if st, out := r.do(boss, "PUT", "/api/me/trust-note", `{"hidden":true}`); st != 200 {
		t.Fatalf("hide: %d %v", st, out)
	}
	if !hidden(boss) || hidden(pal) {
		t.Fatal("not saved for this user only")
	}
	r.do(boss, "PUT", "/api/me/trust-note", `{"hidden":false}`)
	if hidden(boss) {
		t.Fatal("can't show again")
	}
}
