package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// newModeRig is newRig with a sign-up mode and rechecks on.
func newModeRig(t *testing.T, mode string) *rig {
	r := newRig(t, false)
	cfg := r.s.SSO.Cfg
	cfg.Signup, cfg.Scopes = mode, nil
	r.s.SSO = sso.New(cfg)
	r.s.SSO.Box = r.s.E.Box
	return r
}

// open signs u in through path (/auth/login with or without an invite).
func (r *rig) open(u ssotest.User, path string) (*http.Client, int, string) {
	r.idp.SignIn(u)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar}
	resp, err := c.Get(r.srv.URL + path)
	if err != nil {
		r.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return c, resp.StatusCode, string(b)
}

func (r *rig) user(sub string) *store.User {
	u, _ := r.s.E.S.UserByOIDC(r.idp.URL, sub)
	if u == nil {
		r.t.Fatalf("no user %s", sub)
	}
	return u
}

func TestGroupsModeRemovalEndsAccess(t *testing.T) {
	r := newModeRig(t, "")
	lena := ssotest.User{Sub: "l", Email: "lena@example.org", Verified: true, Username: "lena", Groups: []string{"users"}}
	c, _, _ := r.browser(lena)
	if st, _ := r.do(c, "POST", "/api/keys", `{"name":"k"}`); st != 200 {
		t.Fatalf("lena makes a key: %d", st)
	}
	id := r.user("l").ID
	// a recent answer isn't asked again
	if err := r.s.SSO.Recheck(context.Background(), r.s.E.S, id, time.Hour); err != nil {
		t.Fatalf("fresh recheck: %v", err)
	}
	lena.Groups = nil
	r.idp.Update(lena)
	if err := r.s.SSO.Recheck(context.Background(), r.s.E.S, id, 0); err == nil {
		t.Fatal("recheck after removal from the group passed")
	}
	if st, _ := r.do(c, "GET", "/api/services", ""); st != 401 {
		t.Fatalf("removed user's sign-in still works: %d", st)
	}
	if r.s.E.S.ActiveUser(id) {
		t.Fatal("removed user is still active: agent keys would work")
	}
	if _, st, _ := r.browser(lena); st != 403 {
		t.Fatalf("removed user signed in: %d", st)
	}
	// back in the group: signing in again restores access
	lena.Groups = []string{"users"}
	c, _, _ = r.browser(lena)
	if st, _ := r.do(c, "GET", "/api/services", ""); st != 200 || !r.s.E.S.ActiveUser(id) {
		t.Fatalf("re-added user: %d", st)
	}
}

func TestGroupsModeAccountGoneAndRoleFollows(t *testing.T) {
	r := newModeRig(t, "")
	r.s.SSO.Cfg.AdminGroups = []string{"ops"}
	ann := ssotest.User{Sub: "a", Email: "ann@example.org", Verified: true, Username: "ann", Groups: []string{"users", "ops"}}
	r.browser(ann)
	id := r.user("a").ID
	if r.user("a").Role != store.RoleAdmin {
		t.Fatal("ops member is not admin")
	}
	ann.Groups = []string{"users"}
	r.idp.Update(ann)
	r.s.E.S.DB.Exec(`UPDATE users SET idp_checked=0 WHERE id=?`, id)
	r.s.SSO.Sweep(context.Background(), r.s.E.S) // the background check
	if u := r.user("a"); u.Role != store.RoleUser || !u.Active() {
		t.Fatalf("role after leaving ops: %s active=%v", u.Role, u.Active())
	}
	r.idp.Remove("a")
	r.s.E.S.DB.Exec(`UPDATE users SET idp_checked=0 WHERE id=?`, id)
	r.s.SSO.Sweep(context.Background(), r.s.E.S)
	if r.s.E.S.ActiveUser(id) {
		t.Fatal("account removed at the provider is still active")
	}
	if st, _ := r.do(http.DefaultClient, "POST", "/api/invites", `{}`); st != 401 {
		t.Fatalf("signed-out invite: %d", st)
	}
}

func TestInviteMode(t *testing.T) {
	r := newModeRig(t, "invite")
	if st, out := r.do(http.DefaultClient, "GET", "/api/auth-config", ""); st != 200 || out["signup"] != "invite" {
		t.Fatalf("auth-config: %v", out)
	}
	// no invite, not an admin: no way in, even in a group
	if _, st, body := r.browser(ssotest.User{Sub: "x", Email: "x@example.org", Verified: true, Groups: []string{"users"}}); st != 403 || !strings.Contains(body, "invite") {
		t.Fatalf("stranger without invite: %d %s", st, body)
	}
	// the admin email gets in without one
	boss, st, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true, Username: "boss"})
	if st != 200 {
		t.Fatalf("admin: %d", st)
	}
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Username: "friend"})
	if st, _ := r.do(friend, "POST", "/api/invites", `{}`); st != 401 {
		t.Fatalf("a refused person made an invite: %d", st)
	}
	st, inv := r.do(boss, "POST", "/api/invites", `{}`)
	link, _ := inv["url"].(string)
	if st != 200 || !strings.Contains(link, "/auth/login?invite=") {
		t.Fatalf("invite: %d %v", st, inv)
	}
	path := link[strings.Index(link, "/auth/login"):]
	friend, st, _ = r.open(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Username: "friend"}, path)
	if st != 200 {
		t.Fatalf("sign-up with invite: %d", st)
	}
	if st, me := r.do(friend, "GET", "/api/me", ""); st != 200 || me["user"].(map[string]any)["role"] != "user" {
		t.Fatalf("invited user: %d %v", st, me)
	}
	if st, _ := r.do(friend, "GET", "/api/invites", ""); st != 403 {
		t.Fatalf("user listed invites: %d", st)
	}
	// the link works once
	if _, st, _ := r.open(ssotest.User{Sub: "g", Email: "g@example.org", Verified: true}, path); st != 400 {
		t.Fatalf("second use of the invite: %d", st)
	}
	// the invited user signs in later without it
	if _, st, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true}); st != 200 {
		t.Fatalf("invited user signs in again: %d", st)
	}
	// an expired invite does nothing
	tok := "dummy-expired-invite-token"
	r.s.E.S.AddInvite(sso.InviteHash(tok), "boss", -time.Minute)
	if _, st, _ := r.open(ssotest.User{Sub: "h", Email: "h@example.org", Verified: true}, "/auth/login?invite="+tok); st != 400 {
		t.Fatalf("expired invite: %d", st)
	}
	// a link that is valid at the start but used meanwhile: one sign-up wins
	tok2 := "dummy-race-invite-token"
	r.s.E.S.AddInvite(sso.InviteHash(tok2), "boss", time.Hour)
	if _, err := sso.Resolve(r.s.E.S, &r.s.SSO.Cfg, &sso.Identity{Issuer: r.idp.URL, Subject: "r1"}, "", tok2); err != nil {
		t.Fatal(err)
	}
	if _, err := sso.Resolve(r.s.E.S, &r.s.SSO.Cfg, &sso.Identity{Issuer: r.idp.URL, Subject: "r2"}, "", tok2); err != sso.ErrInvite {
		t.Fatalf("second sign-up on one invite: %v", err)
	}
	// disable from the Users page ends their sign-in at once
	if st, _ := r.do(boss, "POST", "/api/users/"+r.user("f").ID+"/disable", "{}"); st != 200 {
		t.Fatal("disable")
	}
	if st, _ := r.do(friend, "GET", "/api/services", ""); st != 401 {
		t.Fatalf("disabled user's sign-in still works: %d", st)
	}
	if list := r.doList(boss, "/api/invites"); len(list) < 2 {
		t.Fatalf("invites list: %v", list)
	}
}

func TestOpenModeAndGroupsRefusesInvites(t *testing.T) {
	r := newModeRig(t, "open")
	c, st, _ := r.browser(ssotest.User{Sub: "o", Email: "o@example.org", Verified: true, Username: "anyone"})
	if st != 200 {
		t.Fatalf("open sign-up: %d", st)
	}
	if st, me := r.do(c, "GET", "/api/me", ""); st != 200 || me["user"].(map[string]any)["role"] != "user" {
		t.Fatalf("open user: %v", me)
	}
	g := newModeRig(t, "")
	boss, _, _ := g.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	if st, _ := g.do(boss, "POST", "/api/invites", `{}`); st != 400 {
		t.Fatalf("invite in groups mode: %d", st)
	}
}

// Giving more time to a key needs the passkey; taking time away doesn't.
func TestExtends(t *testing.T) {
	for _, c := range []struct {
		cur, at int64
		want    bool
	}{{0, 5, false}, {0, 0, false}, {10, 5, false}, {10, 20, true}, {10, 0, true}} {
		if got := extends(c.cur, c.at); got != c.want {
			t.Errorf("extends(%d, %d) = %v", c.cur, c.at, got)
		}
	}
}
