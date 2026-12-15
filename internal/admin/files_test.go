package admin

import (
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
)

func TestServiceFileSettings(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	st, svc := r.do(boss, "POST", "/api/services", `{"name":"api","base_url":"https://api.example.com","auth_type":"none"}`)
	if st != 200 || svc["file_urls"] != false || svc["file_types"] != "" {
		t.Fatalf("defaults: %d %v", st, svc)
	}
	sid := svc["id"].(string)
	st, svc = r.do(boss, "PUT", "/api/services/"+sid, `{"name":"api","base_url":"https://api.example.com","auth_type":"none","file_urls":true,"file_types":"Image/*,  model/stl"}`)
	if st != 200 || svc["file_urls"] != true || svc["file_types"] != "image/*, model/stl" {
		t.Fatalf("saved: %d %v", st, svc)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid, `{"name":"api","base_url":"https://api.example.com","auth_type":"none","file_types":"png"}`); st != 400 {
		t.Fatalf("bad type accepted: %d", st)
	}
}
