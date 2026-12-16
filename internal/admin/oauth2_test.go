package admin

import (
	"fmt"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// An oauth2 service keeps its token settings, refuses bad ones, takes the
// client ID and secret as write-only credentials, and drops them when the
// token URL moves to another origin (the secret would go somewhere new).
func TestServiceClientCredentials(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	body := func(tokenURL, scope, auth string) string {
		return fmt.Sprintf(`{"name":"cc","base_url":"https://api.example.com","auth_type":"oauth2","token_url":%q,"token_scope":%q,"token_auth":%q}`, tokenURL, scope, auth)
	}
	st, svc := r.do(boss, "POST", "/api/services", body(" https://idp.example.com/oauth/token ", "read   write", ""))
	if st != 200 || svc["token_url"] != "https://idp.example.com/oauth/token" || svc["token_scope"] != "read write" || svc["token_auth"] != "basic" {
		t.Fatalf("create: %d %v", st, svc)
	}
	sid := svc["id"].(string)
	for _, b := range []string{body("http://idp.example.com/t", "", ""), body("https://u:p@idp.example.com/t", "", ""), body("https://idp.example.com/t", "a\\b", ""), body("https://idp.example.com/t", "", "jwt")} {
		if st, _ := r.do(boss, "PUT", "/api/services/"+sid, b); st != 400 {
			t.Errorf("accepted %s: %d", b, st)
		}
	}
	for _, f := range []string{"client_id", "client_secret"} {
		if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/secret/"+f, `{"value":"dummy-`+f+`-value"}`); st != 200 {
			t.Fatalf("set %s: %d %v", f, st, out)
		}
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/secret/token", `{"value":"dummy"}`); st == 200 {
		t.Fatal("oauth2 service took a token field")
	}
	// Same origin, new path and scope: credentials stay.
	st, svc = r.do(boss, "PUT", "/api/services/"+sid, body("https://idp.example.com/v2/token", "read", "body"))
	if st != 200 || len(svc["secrets_set"].([]any)) != 2 || svc["token_auth"] != "body" {
		t.Fatalf("same origin: %d %v", st, svc)
	}
	// Another origin: credentials go.
	st, svc = r.do(boss, "PUT", "/api/services/"+sid, body("https://evil.example.net/token", "read", "body"))
	if st != 200 || len(svc["secrets_set"].([]any)) != 0 {
		t.Fatalf("new origin kept the secret: %d %v", st, svc)
	}
	// Switching to bearer clears the token settings.
	st, svc = r.do(boss, "PUT", "/api/services/"+sid, `{"name":"cc","base_url":"https://api.example.com","auth_type":"bearer","token_url":"https://idp.example.com/t"}`)
	if st != 200 || svc["token_url"] != "" {
		t.Fatalf("bearer kept token_url: %d %v", st, svc)
	}
}
