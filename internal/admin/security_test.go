package admin

import (
	"bytes"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sparekey-mcp/internal/clientip"
	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// A generated admin password goes to a 0600 file, never to the log.
func TestBootstrapPasswordNotLogged(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("cd", 32)))
	e, _ := core.New(st, kek)
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	f := filepath.Join(t.TempDir(), "admin_password")
	u, err := BootstrapFile(e, "admin", "", f)
	if err != nil || u == nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(f)
	pw := strings.TrimSpace(string(b))
	if err != nil || len(pw) != 20 || !CheckPassword(u.PwHash, pw) {
		t.Fatalf("password file: %q %v", pw, err)
	}
	if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	if strings.Contains(buf.String(), pw) || !strings.Contains(buf.String(), f) {
		t.Errorf("log: %q", buf.String())
	}
	// An unwritable file fails before any user exists.
	if _, err := BootstrapFile(e, "other", "", filepath.Join(t.TempDir(), "no", "dir", "pw")); err == nil {
		t.Error("write failure ignored")
	}
	if u, _ := st.UserByName("other"); u != nil {
		t.Error("user created without a known password")
	}
}

// Behind a trusted proxy the login limit counts real clients: one client's
// bad passwords don't lock out everyone else coming through the proxy.
func TestLoginLimitPerRealClient(t *testing.T) {
	r := newRig(t, true)
	r.s.Proxies, _ = clientip.Parse("127.0.0.1")
	try := func(ip, pw string) int {
		req, _ := http.NewRequest("POST", r.srv.URL+"/api/login", strings.NewReader(`{"user":"admin","password":"`+pw+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", ip)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for range maxLoginFails {
		try("203.0.113.66", "wrong")
	}
	if st := try("203.0.113.66", "wrong"); st != 429 {
		t.Fatalf("attacker not limited: %d", st)
	}
	if st := try("198.51.100.7", "dummy-password-1"); st != 200 {
		t.Fatalf("other client locked out: %d", st)
	}
	// Without the proxy trusted, the header is ignored.
	r.s.Proxies = nil
	for range maxLoginFails {
		try("192.0.2.1", "wrong")
	}
	if st := try("192.0.2.2", "dummy-password-1"); st != 429 {
		t.Fatalf("X-Forwarded-For believed from an untrusted peer: %d", st)
	}
}

// The API flags a secret short enough to escape plain redaction.
func TestShortSecretFlag(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"x","base_url":"https://x.example.com","auth_type":"bearer"}`)
	id := svc["id"].(string)
	if _, out := r.do(boss, "PUT", "/api/services/"+id+"/secret/token", `{"value":"ab12"}`); out["short"] != true {
		t.Errorf("short not flagged: %v", out)
	}
	if _, out := r.do(boss, "PUT", "/api/services/"+id+"/secret/token", `{"value":"dummy-long-token"}`); out["short"] != false {
		t.Errorf("long flagged: %v", out)
	}
}
