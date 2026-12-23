package sso

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

func TestDecide(t *testing.T) {
	c := Config{AdminEmails: []string{"Boss@Example.com"}, AdminGroups: []string{"admins"}, AllowedGroups: []string{"users"}, AllowedDomains: []string{"@team.example"}}
	for _, tc := range []struct {
		name          string
		id            Identity
		allowed, admi bool
	}{
		{"admin email", Identity{Email: "boss@example.com", EmailVerified: true}, true, true},
		{"unverified admin email", Identity{Email: "boss@example.com"}, false, false},
		{"admin group", Identity{Groups: []string{"admins"}}, true, true},
		{"user group", Identity{Groups: []string{"users"}}, true, false},
		{"domain", Identity{Email: "a@TEAM.example", EmailVerified: true}, true, false},
		{"unverified domain", Identity{Email: "a@team.example"}, false, false},
		{"lookalike domain", Identity{Email: "a@evilteam.example", EmailVerified: true}, false, false},
		{"stranger", Identity{Email: "x@y.z", EmailVerified: true, Groups: []string{"other"}}, false, false},
	} {
		a, ad := c.Decide(&tc.id)
		if a != tc.allowed || ad != tc.admi {
			t.Errorf("%s: got %v %v", tc.name, a, ad)
		}
	}
	trust := Config{AdminEmails: []string{"boss@example.com"}, TrustEmail: true}
	if a, ad := trust.Decide(&Identity{Email: "boss@example.com"}); !a || !ad {
		t.Error("TrustEmail ignored")
	}
	if a, _ := (&Config{}).Decide(&Identity{Email: "x@y.z", EmailVerified: true}); a {
		t.Error("no rules should mean nobody but admins")
	}
}

func signIn(t *testing.T, p *Provider, idp *ssotest.IdP) (*Identity, any, error) {
	redirect := "http://127.0.0.1:9/cb"
	u, bind, err := p.Start(context.Background(), redirect, "payload")
	if err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	loc, _ := url.Parse(resp.Header.Get("Location"))
	q := loc.Query()
	return p.Finish(context.Background(), q.Get("state"), q.Get("code"), bind)
}

func TestFlowAndResolve(t *testing.T) {
	idp := ssotest.New("sk", "dummy-secret")
	defer idp.Close()
	p := New(Config{Issuer: idp.URL, ClientID: "sk", ClientSecret: "dummy-secret", AdminEmails: []string{"boss@example.com"}, AllowedGroups: []string{"users"}})
	if err := p.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	idp.SignIn(ssotest.User{Sub: "s1", Email: "boss@example.com", Verified: true, Username: "boss", Groups: []string{"users", "x"}})
	id, data, err := signIn(t, p, idp)
	if err != nil || id.Subject != "s1" || data != "payload" || len(id.Groups) != 2 {
		t.Fatalf("finish: %+v %v %v", id, data, err)
	}
	// a wrong binding or a reused state fails
	u, _, _ := p.Start(context.Background(), "http://127.0.0.1:9/cb", nil)
	st := mustQuery(t, u).Get("state")
	if _, _, err := p.Finish(context.Background(), st, "c", "wrong"); err == nil {
		t.Fatal("wrong binding accepted")
	}
	if _, _, err := p.Finish(context.Background(), st, "c", "wrong"); err == nil {
		t.Fatal("state reused")
	}

	s, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.UpsertUser("admin", "hash", store.RoleAdmin)
	u1, err := Resolve(s, &p.Cfg, id, "admin", "")
	if err != nil || u1.ID != b.ID || !u1.SSO {
		t.Fatalf("boss not linked to the local admin: %+v %v", u1, err)
	}
	again, _ := Resolve(s, &p.Cfg, id, "admin", "")
	if again.ID != b.ID {
		t.Fatal("second sign-in made a new user")
	}
	// someone else with the same email after the link gets their own user
	other := *id
	other.Subject = "s2"
	other.Username = "admin"
	u2, err := Resolve(s, &p.Cfg, &other, "admin", "")
	if err != nil || u2.ID == b.ID || u2.Name == "admin" {
		t.Fatalf("second identity: %+v %v", u2, err)
	}
	// role follows the provider: dropped from the admin email it becomes a user
	plain := Identity{Issuer: id.Issuer, Subject: "s1", Email: "boss@other.example", EmailVerified: true, Groups: []string{"users"}}
	u3, _ := Resolve(s, &p.Cfg, &plain, "admin", "")
	if u3.Role != store.RoleUser {
		t.Fatalf("role not refreshed: %+v", u3)
	}
	s.SetUserDisabled(b.ID, true)
	if _, err := Resolve(s, &p.Cfg, id, "admin", ""); err != ErrDisabled {
		t.Fatalf("disabled user signed in: %v", err)
	}
	if _, err := Resolve(s, &p.Cfg, &Identity{Issuer: id.Issuer, Subject: "s9", Email: "x@y.z", EmailVerified: true}, "admin", ""); err != ErrNotAllowed {
		t.Fatalf("stranger: %v", err)
	}
}

func mustQuery(t *testing.T, u string) url.Values {
	p, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	return p.Query()
}
