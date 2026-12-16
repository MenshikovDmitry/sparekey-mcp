package admin

import (
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

// A session service keeps validated login settings, takes the username and
// password write-only, refuses bad templates, never reports its login path
// as callable, and drops the login when it moves to another auth type.
func TestServiceSessionLogin(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	const good = `{"name":"qb","base_url":"https://qb.example.com","auth_type":"session","login":{"path":"/api/v2/auth/login","body_type":"form","body":"username={{username}}&password={{password}}","token_from":"cookie","token_key":"SID","send_as":"cookie","send_name":"SID","renew_on":[403]}}`
	st, svc := r.do(boss, "POST", "/api/services", good)
	if st != 200 {
		t.Fatalf("create: %d %v", st, svc)
	}
	l := svc["login"].(map[string]any)
	if l["method"] != "POST" || l["send_value"] != "{{token}}" {
		t.Fatalf("defaults: %v", l)
	}
	sid := svc["id"].(string)
	for _, f := range []string{"username", "password"} {
		if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/secret/"+f, `{"value":"dummy-`+f+`"}`); st != 200 {
			t.Fatalf("set %s: %d %v", f, st, out)
		}
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/secret/token", `{"value":"x"}`); st == 200 {
		t.Fatal("session service took a token field")
	}
	for _, b := range []string{
		`{"name":"qb","base_url":"https://qb.example.com","auth_type":"session"}`,
		`{"name":"qb","base_url":"https://qb.example.com","auth_type":"session","login":{"path":"/../login","token_from":"cookie","token_key":"SID","send_as":"cookie","send_name":"SID"}}`,
		`{"name":"qb","base_url":"https://qb.example.com","auth_type":"session","login":{"path":"/login","headers":["Host: evil.example"],"token_from":"cookie","token_key":"SID","send_as":"cookie","send_name":"SID"}}`,
		`{"name":"qb","base_url":"https://qb.example.com","auth_type":"session","login":{"path":"/login","token_from":"json","token_key":"t","send_as":"header","send_name":"Authorization","send_value":"Bearer"}}`,
	} {
		if st, _ := r.do(boss, "PUT", "/api/services/"+sid, b); st != 400 {
			t.Errorf("accepted %s: %d", b, st)
		}
	}
	if st, out := r.do(boss, "POST", "/api/services/"+sid+"/check", `{"method":"POST","path":"/api/v2/auth/login"}`); st != 200 || out["decision"] != "deny" {
		t.Fatalf("check on the login path: %d %v", st, out)
	}
	st, svc = r.do(boss, "PUT", "/api/services/"+sid, `{"name":"qb","base_url":"https://qb.example.com","auth_type":"bearer","login":{"path":"/x"}}`)
	if st != 200 || svc["login"] != nil || len(svc["secrets_set"].([]any)) != 0 {
		t.Fatalf("bearer kept the login: %d %v", st, svc)
	}
}
