package admin

import (
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

func TestRenameKey(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Groups: []string{"users"}})
	_, k := r.do(boss, "POST", "/api/keys", `{"name":"old"}`)
	kid := k["id"].(string)
	if st, _ := r.do(friend, "PUT", "/api/keys/"+kid+"/name", `{"name":"stolen"}`); st != 404 {
		t.Fatalf("another user renamed the key: %d", st)
	}
	for _, bad := range []string{`{"name":""}`, `{"name":"a\u0007b"}`, `{"name":"` + string(make([]byte, 61)) + `"}`} {
		if st, _ := r.do(boss, "PUT", "/api/keys/"+kid+"/name", bad); st != 400 {
			t.Fatalf("bad name %s: %d", bad, st)
		}
	}
	if st, _ := r.do(boss, "PUT", "/api/keys/"+kid+"/name", `{"name":"  Claude   desktop "}`); st != 200 {
		t.Fatalf("rename: %d", st)
	}
	if got, _ := r.s.E.S.AgentKey(kid); got.Name != "Claude desktop" {
		t.Fatalf("name %q", got.Name)
	}
	if st, _ := r.do(boss, "PUT", "/api/grants/nope/name", `{"name":"x"}`); st != 404 {
		t.Fatalf("unknown grant: %d", st)
	}
}

func TestAppOf(t *testing.T) {
	for _, c := range []struct {
		name string
		ru   []string
		want string
	}{
		{"Claude", nil, "claude"},
		{"MCP client", []string{"https://claude.ai/api/mcp/auth_callback"}, "claude"},
		{"ChatGPT", nil, "chatgpt"},
		{"x", []string{"https://chatgpt.com/connector_platform_oauth_redirect"}, "chatgpt"},
		{"x", []string{"cursor://anysphere.cursor-retrieval/oauth/callback"}, "cursor"},
		{"x", []string{"https://evilclaude.ai/cb"}, ""},
		{"My tool", []string{"http://127.0.0.1:3000/cb"}, ""},
	} {
		if got := appOf(c.name, c.ru); got != c.want {
			t.Errorf("appOf(%q, %v) = %q, want %q", c.name, c.ru, got, c.want)
		}
	}
}
