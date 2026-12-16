package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestSetGrantAccess(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	u, err := s.CreateOIDCUser("a", "iss", "sub-a", "a@example.com", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := s.CreateOIDCUser("b", "iss", "sub-b", "b@example.com", RoleUser)
	mine := &Service{OwnerID: u.ID, Name: "mine", BaseURL: "https://x", AuthType: "bearer"}
	theirs := &Service{OwnerID: other.ID, Name: "theirs", BaseURL: "https://y", AuthType: "bearer"}
	if err := s.SaveService(mine); err != nil {
		t.Fatal(err)
	}
	s.SaveService(theirs)
	c := &OAuthClient{ID: "skc_t", Name: "Claude", RedirectURIs: []string{"https://claude.ai/cb"}}
	if err := s.AddOAuthClient(c); err != nil {
		t.Fatal(err)
	}
	g := &OAuthGrant{UserID: u.ID, ClientID: c.ID, Resource: "r", Scope: "mcp"}
	if err := s.NewGrant(g, Tok{Hash: "h1", Kind: "access", Exp: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// Another user's service id is dropped; read-only is stored.
	if err := s.SetGrantAccess(u.ID, g.ID, []string{mine.ID, theirs.ID}, true); err != nil {
		t.Fatal(err)
	}
	ti, err := s.OAuthToken("h1")
	if err != nil || ti == nil {
		t.Fatal(err)
	}
	if !ti.Grant.ReadOnly || len(ti.Grant.Services) != 1 || ti.Grant.Services[0] != mine.ID {
		t.Fatalf("grant after edit: services=%v read_only=%v", ti.Grant.Services, ti.Grant.ReadOnly)
	}
	// nil = every service again
	if err := s.SetGrantAccess(u.ID, g.ID, nil, false); err != nil {
		t.Fatal(err)
	}
	ti, _ = s.OAuthToken("h1")
	if ti.Grant.Services != nil || ti.Grant.ReadOnly {
		t.Fatalf("grant after reset: %v %v", ti.Grant.Services, ti.Grant.ReadOnly)
	}
	// Someone else can't edit it.
	if err := s.SetGrantAccess(other.ID, g.ID, nil, true); err == nil {
		t.Fatal("other user edited the grant")
	}
}
