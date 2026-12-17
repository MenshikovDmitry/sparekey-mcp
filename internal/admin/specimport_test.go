package admin

import (
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// A document with no operations (a docs page parses as YAML) is an error,
// not "imported 0".
func TestSpecImportNeedsOperations(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"api","base_url":"https://api.example.com","auth_type":"none"}`)
	sid := svc["id"].(string)
	if st, out := r.do(boss, "POST", "/api/services/"+sid+"/spec", `{"text":"<html>docs</html>"}`); st != 400 {
		t.Fatalf("docs page imported: %d %v", st, out)
	}
	if st, out := r.do(boss, "POST", "/api/services/"+sid+"/spec", `{"text":"openapi: 3.0.0\ninfo: {title: t, version: '1'}\npaths: {}\n"}`); st != 400 {
		t.Fatalf("empty spec imported: %d %v", st, out)
	}
	good := `{"text":"openapi: 3.0.0\ninfo: {title: t, version: '1'}\npaths:\n  /items:\n    get: {summary: list}\n"}`
	if st, out := r.do(boss, "POST", "/api/services/"+sid+"/spec", good); st != 200 || out["operations"] != float64(1) {
		t.Fatalf("good spec: %d %v", st, out)
	}
}
