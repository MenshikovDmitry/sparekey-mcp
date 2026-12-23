package admin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

type rig struct {
	t   *testing.T
	idp *ssotest.IdP
	srv *httptest.Server
	s   *Server
}

func newRig(t *testing.T, local bool) *rig {
	idp := ssotest.New("sk", "dummy-secret")
	t.Cleanup(idp.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("cd", 32)))
	e, err := core.New(st, kek)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Bootstrap(e, "admin", "dummy-password-1", false); err != nil {
		t.Fatal(err)
	}
	s := &Server{E: e, LocalLogin: local, BootstrapUser: "admin", CookieSecure: "false",
		SSO: sso.New(sso.Config{Issuer: idp.URL, ClientID: "sk", ClientSecret: "dummy-secret", AdminEmails: []string{"boss@example.com"}, AllowedGroups: []string{"users"}})}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	s.PublicURL = srv.URL
	return &rig{t, idp, srv, s}
}

// browser signs in through the provider and returns a client holding the session.
func (r *rig) browser(u ssotest.User) (*http.Client, int, string) {
	r.idp.SignIn(u)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(r.srv.URL + "/auth/login")
	if err != nil {
		r.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return c, resp.StatusCode, string(b)
}

func (r *rig) do(c *http.Client, method, path, body string) (int, map[string]any) {
	req, _ := http.NewRequest(method, r.srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestSSOLoginAndUsers(t *testing.T) {
	r := newRig(t, false)
	if st, out := r.do(http.DefaultClient, "GET", "/api/auth-config", ""); st != 200 || out["sso"] != true || out["local"] != false {
		t.Fatalf("auth-config: %d %v", st, out)
	}
	if st, _ := r.do(http.DefaultClient, "POST", "/api/login", `{"user":"admin","password":"dummy-password-1"}`); st != 403 {
		t.Fatalf("password sign-in while turned off: %d", st)
	}
	boss, st, body := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true, Username: "boss"})
	if st != 200 || !strings.Contains(body, `url=/`) {
		t.Fatalf("callback: %d %s", st, body)
	}
	st, me := r.do(boss, "GET", "/api/me", "")
	if st != 200 || me["user"].(map[string]any)["name"] != "admin" || me["user"].(map[string]any)["role"] != "admin" {
		t.Fatalf("boss should be the 0.1 admin: %d %v", st, me)
	}
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Username: "friend", Groups: []string{"users"}})
	if st, _ := r.do(friend, "GET", "/api/users", ""); st != 403 {
		t.Fatalf("user listed users: %d", st)
	}
	if st, _ := r.do(friend, "POST", "/api/services", `{"name":"mine","base_url":"https://api.example.com","auth_type":"none"}`); st != 200 {
		t.Fatalf("friend saves a service: %d", st)
	}
	st, list := r.do(boss, "GET", "/api/services", "")
	if st != 200 || strings.Contains(toJSON(list), "mine") {
		t.Fatalf("admin sees a user's service: %v", list)
	}
	// admin disables the friend: the session stops working at once
	var fid string
	resp, _ := boss.Get(r.srv.URL + "/api/users")
	var users []map[string]any
	json.NewDecoder(resp.Body).Decode(&users)
	resp.Body.Close()
	for _, m := range users {
		if m["name"] == "friend" {
			fid = m["id"].(string)
		}
		if m["pw_hash"] != nil || m["oidc_sub"] != nil {
			t.Fatalf("user list leaks fields: %v", m)
		}
	}
	if st, _ := r.do(boss, "POST", "/api/users/"+fid+"/disable", "{}"); st != 200 {
		t.Fatalf("disable: %d", st)
	}
	if st, _ := r.do(friend, "GET", "/api/services", ""); st != 401 {
		t.Fatalf("disabled user's session works: %d", st)
	}
	if _, st, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Groups: []string{"users"}}); st != 403 {
		t.Fatalf("disabled user signed in again: %d", st)
	}
	// an admin can't act on themselves
	if st, _ := r.do(boss, "DELETE", "/api/users/"+me["user"].(map[string]any)["id"].(string), ""); st == 200 {
		t.Fatal("admin deleted themselves")
	}
	if st, _ := r.do(boss, "DELETE", "/api/users/"+fid, ""); st != 200 {
		t.Fatalf("delete: %d", st)
	}
	// strangers get the no-access page
	if _, st, body := r.browser(ssotest.User{Sub: "z", Email: "z@nowhere.example", Verified: true}); st != 403 || !strings.Contains(body, "No access") {
		t.Fatalf("stranger: %d %s", st, body)
	}
}

func TestSSOCallbackNeedsItsCookie(t *testing.T) {
	r := newRig(t, true)
	r.idp.SignIn(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	// start in one browser, finish in another: the binding cookie is missing
	nf := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, _ := nf.Get(r.srv.URL + "/auth/login")
	resp.Body.Close()
	resp, _ = nf.Get(resp.Header.Get("Location"))
	resp.Body.Close()
	loc := resp.Header.Get("Location")
	if _, err := url.Parse(loc); err != nil || !strings.Contains(loc, "/auth/callback") {
		t.Fatalf("provider redirect: %q", loc)
	}
	resp, _ = http.Get(loc)
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("callback without the binding cookie: %d", resp.StatusCode)
	}
	// password sign-in still works when it is on
	if st, _ := r.do(http.DefaultClient, "POST", "/api/login", `{"user":"admin","password":"dummy-password-1"}`); st != 200 {
		t.Fatalf("local login: %d", st)
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }
