package oauth

import (
	"net/url"
	"testing"
	"time"

	"sparekey-mcp/internal/sso/ssotest"
)

// Someone taken out of the allowed group at the provider loses the app at
// its next token refresh: sparekey asks the provider again.
func TestRefreshRechecksGroups(t *testing.T) {
	v := setup(t, time.Hour)
	v.as.SSO.Box = v.e.Box
	lena := ssotest.User{Sub: "u-lena", Email: "lena@example.com", Verified: true, Groups: []string{"sparekey-users"}}
	v.idp.SignIn(lena)
	client := v.register(t)
	q, _, _ := v.browser(v.authURL(client, challenge(verifier)), "allow")
	st, tok := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {verifier}})
	if st != 200 {
		t.Fatalf("token: %d %v", st, tok)
	}
	u, _ := v.st.UserByOIDC(v.idp.URL, "u-lena")
	if ct, _, _ := v.st.IDPRefresh(u.ID); ct == "" {
		t.Fatal("the provider's refresh token was not kept")
	}
	v.st.DB.Exec(`UPDATE users SET idp_checked=0 WHERE id=?`, u.ID) // make the last answer old
	// still in the group: the refresh works and the provider's token rotates
	st, tok = v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": {client}})
	if st != 200 {
		t.Fatalf("refresh while in the group: %d %v", st, tok)
	}
	lena.Groups = nil
	v.idp.Update(lena)
	v.st.DB.Exec(`UPDATE users SET idp_checked=0 WHERE id=?`, u.ID)
	st, out := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": {client}})
	if st != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("refresh after removal from the group: %d %v", st, out)
	}
	if s, _ := v.mcpStatus(t, tok["access_token"].(string)); s != 401 {
		t.Fatalf("access token still works after removal: %d", s)
	}
	if v.st.ActiveUser(u.ID) {
		t.Fatal("removed user is still active (agent keys would work)")
	}
}

// A failed token request counts against that client and address only, and
// successful ones not at all.
func TestTokenLimitFailuresOnly(t *testing.T) {
	v := setup(t, time.Hour)
	client := v.register(t)
	for i := 0; i < tokenLimit; i++ {
		v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"skr_nope"}, "client_id": {client}})
	}
	if st, _ := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"skr_nope"}, "client_id": {client}}); st != 429 {
		t.Fatalf("after %d failures: %d, want 429", tokenLimit, st)
	}
	// another address with the same public client id is not blocked
	if v.as.limited(client + " 203.0.113.9") {
		t.Fatal("failures from one address block another")
	}
}
