package admin

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// A GitHub App service takes the app ID, installation ID and private key,
// checks each, and refuses fields of other auth types.
func TestServiceGitHubApp(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	st, svc := r.do(boss, "POST", "/api/services", `{"name":"gh","base_url":"https://api.github.com","auth_type":"github_app"}`)
	if st != 200 {
		t.Fatalf("create: %d %v", st, svc)
	}
	sid := svc["id"].(string)
	put := func(f, v string) (int, map[string]any) {
		b, _ := json.Marshal(map[string]string{"value": v})
		return r.do(boss, "PUT", "/api/services/"+sid+"/secret/"+f, string(b))
	}
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	for f, v := range map[string]string{"app_id": "12", "installation_id": "4242", "private_key": pemKey} {
		if st, out := put(f, v); st != 200 || out["short"] == true {
			t.Fatalf("set %s: %d %v", f, st, out)
		}
	}
	for f, v := range map[string]string{"app_id": "1 2", "installation_id": "abc", "private_key": "not a key", "token": "dummy-token"} {
		if st, _ := put(f, v); st == 200 {
			t.Errorf("accepted %s=%q", f, v)
		}
	}
}
