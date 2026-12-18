package proxy

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sparekey-mcp/internal/store"
)

// A fake GitHub: the installation endpoint checks the app's JWT with the
// public key; the API accepts only the installation token it handed out.
func TestGitHubAppToken(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	var mints, calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if r.URL.Path == "/app/installations/4242/access_tokens" {
			if r.Method != http.MethodPost || !validJWT(auth, &key.PublicKey, "123456") {
				w.WriteHeader(401)
				return
			}
			n := mints.Add(1)
			w.WriteHeader(201)
			fmt.Fprintf(w, `{"token":"ghs_dummyinstalltoken%d","expires_at":%q}`, n, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
			return
		}
		calls.Add(1)
		if !strings.HasPrefix(auth, "ghs_dummyinstalltoken") {
			w.WriteHeader(401)
			return
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, `{"echo":%q,"app_id":123456,"installation":{"id":4242},"body":%q}`, auth, b)
	}))
	t.Cleanup(srv.Close)
	svc := &store.Service{ID: "ga1", BaseURL: srv.URL, AuthType: "github_app", AllowHTTP: true, AllowPrivate: true, TimeoutS: 2}
	sec := Secrets{"app_id": "123456", "installation_id": "4242", "private_key": pemKey}
	p := newP()
	for i := 0; i < 3; i++ {
		resp, err := p.Do(context.Background(), svc, sec, Request{Method: "GET", Path: "/repos/a/b"})
		if err != nil || resp.Status != 200 {
			t.Fatalf("call %d: %v %+v", i, err, resp)
		}
		if strings.Contains(resp.Body, "ghs_dummy") || !strings.Contains(resp.Body, "123456") || !strings.Contains(resp.Body, "4242") {
			t.Fatalf("token leaked or ids redacted: %s", resp.Body)
		}
	}
	if mints.Load() != 1 {
		t.Fatalf("token not cached: %d mints", mints.Load())
	}
	// A key pasted on one line still works.
	p2 := newP()
	sec2 := Secrets{"app_id": "123456", "installation_id": "4242", "private_key": strings.ReplaceAll(pemKey, "\n", " ")}
	if resp, err := p2.Do(context.Background(), svc, sec2, Request{Method: "GET", Path: "/x"}); err != nil || resp.Status != 200 {
		t.Fatalf("one-line key: %v", err)
	}
	// Wrong installation: a clear error, nothing from GitHub.
	sec3 := Secrets{"app_id": "123456", "installation_id": "9", "private_key": pemKey}
	_, err := newP().Do(context.Background(), svc, sec3, Request{Method: "GET", Path: "/x"})
	var ue *UpstreamError
	if !errors.As(err, &ue) || !strings.Contains(ue.Hint, "installation") {
		t.Fatalf("wrong installation: %v", err)
	}
	// Wrong key: 401 from the token endpoint.
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	sec4 := Secrets{"app_id": "123456", "installation_id": "4242", "private_key": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(other)}))}
	if _, err := newP().Do(context.Background(), svc, sec4, Request{Method: "GET", Path: "/x"}); !errors.As(err, &ue) || !strings.Contains(ue.Hint, "private key") {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := ParseRSAKey("not a key"); err == nil {
		t.Fatal("garbage key parsed")
	}
	if ValidateInstallationID("12a") == nil || ValidateAppID("a b") == nil || ValidateAppID("Iv1.abc123") != nil {
		t.Fatal("id validation")
	}
}

func validJWT(tok string, pub *rsa.PublicKey, iss string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], sig) != nil {
		return false
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var c struct {
		Iat, Exp int64
		Iss      string
	}
	now := time.Now().Unix()
	return json.Unmarshal(raw, &c) == nil && c.Iss == iss && c.Iat <= now && c.Exp > now && c.Exp-c.Iat <= 600
}
