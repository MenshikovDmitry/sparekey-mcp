package admin

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

// sessServer starts sparekey's admin UI on the database at path, as a fresh
// process would after a restart.
func sessServer(t *testing.T, path string, ttl time.Duration) (*Server, *httptest.Server) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.DB.Close() })
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("cd", 32)))
	e, err := core.New(st, kek)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Bootstrap(e, "admin", "dummy-password-1", false); err != nil {
		t.Fatal(err)
	}
	s := &Server{E: e, LocalLogin: true, BootstrapUser: "admin", CookieSecure: "false", SessionTTL: ttl}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return s, srv
}

func signIn(t *testing.T, srv *httptest.Server) *http.Cookie {
	t.Helper()
	resp, err := http.Post(srv.URL+"/api/login", "application/json", strings.NewReader(`{"user":"admin","password":"dummy-password-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == "kh_session" {
			return c
		}
	}
	t.Fatalf("login %d: no cookie", resp.StatusCode)
	return nil
}

func me(t *testing.T, srv *httptest.Server, c *http.Cookie) (int, []*http.Cookie) {
	t.Helper()
	req, _ := http.NewRequest("GET", srv.URL+"/api/me", nil)
	req.AddCookie(c)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Cookies()
}

// A sign-in lasts 14 days by default, or SessionTTL when set, in the cookie
// and in the database.
func TestSessionLifetime(t *testing.T) {
	for _, c := range []struct {
		set, want time.Duration
	}{{0, 14 * 24 * time.Hour}, {2 * 24 * time.Hour, 2 * 24 * time.Hour}} {
		s, srv := sessServer(t, filepath.Join(t.TempDir(), "s.db"), c.set)
		ck := signIn(t, srv)
		if ck.MaxAge != int(c.want.Seconds()) {
			t.Fatalf("set %v: cookie max-age %d", c.set, ck.MaxAge)
		}
		ss, err := s.E.S.UISession(sessionHash(ck.Value))
		if err != nil || ss == nil {
			t.Fatalf("set %v: no stored session (%v)", c.set, err)
		}
		if d := time.Until(time.UnixMilli(ss.Expires)); d < c.want-time.Minute || d > c.want {
			t.Fatalf("set %v: stored expiry in %v", c.set, d)
		}
	}
}

// A restart (a new process on the same database) keeps the sign-in.
func TestSessionSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.db")
	s1, srv1 := sessServer(t, path, 0)
	ck := signIn(t, srv1)
	if st, _ := me(t, srv1, ck); st != 200 {
		t.Fatalf("before restart: %d", st)
	}
	srv1.Close()
	s1.E.S.DB.Close()

	_, srv2 := sessServer(t, path, 0)
	if st, _ := me(t, srv2, ck); st != 200 {
		t.Fatalf("after restart: %d", st)
	}
	if st, _ := me(t, srv2, &http.Cookie{Name: "kh_session", Value: "made-up"}); st != 401 {
		t.Fatalf("unknown cookie: %d", st)
	}
}

// Only a hash of the cookie is stored, so a copy of the database signs no one in.
func TestSessionStoredAsHash(t *testing.T) {
	s, srv := sessServer(t, filepath.Join(t.TempDir(), "s.db"), 0)
	ck := signIn(t, srv)
	var n int
	s.E.S.DB.QueryRow(`SELECT count(*) FROM ui_sessions WHERE hash=?`, ck.Value).Scan(&n)
	if n != 0 {
		t.Fatal("raw cookie value stored")
	}
	if st, _ := me(t, srv, &http.Cookie{Name: "kh_session", Value: sessionHash(ck.Value)}); st != 401 {
		t.Fatalf("stored hash used as a cookie: %d", st)
	}
}

// Sign-out ends the session for good, and an expired one is refused and removed.
func TestSessionLogoutAndExpiry(t *testing.T) {
	s, srv := sessServer(t, filepath.Join(t.TempDir(), "s.db"), 0)
	ck := signIn(t, srv)
	req, _ := http.NewRequest("POST", srv.URL+"/api/logout", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(ck)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if st, _ := me(t, srv, ck); st != 401 {
		t.Fatalf("after logout: %d", st)
	}

	ck = signIn(t, srv)
	h := sessionHash(ck.Value)
	s.E.S.DB.Exec(`UPDATE ui_sessions SET expires=? WHERE hash=?`, time.Now().Add(-time.Second).UnixMilli(), h)
	if st, _ := me(t, srv, ck); st != 401 {
		t.Fatalf("expired: %d", st)
	}
	var n int
	s.E.S.DB.QueryRow(`SELECT count(*) FROM ui_sessions WHERE hash=?`, h).Scan(&n)
	if n != 0 {
		t.Fatal("expired session left in the database")
	}
}

// Disabling a user signs them out of every browser at once.
func TestSessionDroppedOnDisable(t *testing.T) {
	s, srv := sessServer(t, filepath.Join(t.TempDir(), "s.db"), 0)
	a, b := signIn(t, srv), signIn(t, srv)
	u, _ := s.E.S.UserByName("admin")
	s.dropSessions(u.ID)
	for _, c := range []*http.Cookie{a, b} {
		if st, _ := me(t, srv, c); st != 401 {
			t.Fatalf("after drop: %d", st)
		}
	}
}

// Using the UI renews the sign-in (database and cookie), but at most once per
// renewEvery; a sign-in left unused for the whole TTL ends.
func TestSessionSlidingExpiry(t *testing.T) {
	ttl := 14 * 24 * time.Hour
	s, srv := sessServer(t, filepath.Join(t.TempDir(), "s.db"), ttl)
	ck := signIn(t, srv)
	h := sessionHash(ck.Value)
	stored := func() *store.UISession {
		ss, err := s.E.S.UISession(h)
		if err != nil || ss == nil {
			t.Fatalf("no session (%v)", err)
		}
		return ss
	}

	// Just signed in: no renewal write, no new cookie.
	before := stored()
	if st, cks := me(t, srv, ck); st != 200 || len(cks) != 0 {
		t.Fatalf("fresh use: %d, cookies %v", st, cks)
	}
	if after := stored(); after.LastUsed != before.LastUsed || after.Expires != before.Expires {
		t.Fatal("renewed within renewEvery")
	}

	// Last used 10 days ago, ending in 4: use moves the end to 14 days out.
	old := time.Now().Add(-10 * 24 * time.Hour)
	s.E.S.TouchUISession(h, old.UnixMilli(), old.Add(ttl).UnixMilli())
	st, cks := me(t, srv, ck)
	if st != 200 || len(cks) != 1 || cks[0].Value != ck.Value || cks[0].MaxAge != int(ttl.Seconds()) {
		t.Fatalf("renewal: %d, cookies %v", st, cks)
	}
	if d := time.Until(time.UnixMilli(stored().Expires)); d < ttl-time.Minute || d > ttl {
		t.Fatalf("renewed expiry in %v", d)
	}

	// Unused for the whole TTL: refused.
	old = time.Now().Add(-ttl - time.Minute)
	s.E.S.TouchUISession(h, old.UnixMilli(), old.Add(ttl).UnixMilli())
	if st, _ := me(t, srv, ck); st != 401 {
		t.Fatalf("idle past ttl: %d", st)
	}
}
