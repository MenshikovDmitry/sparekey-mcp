package proxy

import (
	"net/http"
	"testing"

	"sparekey-mcp/internal/store"
)

func TestDefaultHeaders(t *testing.T) {
	svc := &store.Service{AuthType: "bearer", DefaultHeaders: []string{"accept: application/vnd.manyfold.v0+json", "X-Tenant:  a"}}
	if err := ValidateDefaultHeaders(svc); err != nil {
		t.Fatal(err)
	}
	if svc.DefaultHeaders[0] != "Accept: application/vnd.manyfold.v0+json" || svc.DefaultHeaders[1] != "X-Tenant: a" {
		t.Fatalf("canonical: %q", svc.DefaultHeaders)
	}
	for _, bad := range []string{"Authorization: Bearer x", "Cookie: a=b", "Host: x", "NoColon", "X-A: ", "User-Agent: x", "X-A: 1\r\nX-B: 2"} {
		if ValidateDefaultHeaders(&store.Service{AuthType: "bearer", DefaultHeaders: []string{bad}}) == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if ValidateDefaultHeaders(&store.Service{AuthType: "header", AuthName: "X-Api-Key", DefaultHeaders: []string{"X-API-KEY: v"}}) == nil {
		t.Error("accepted the credential header")
	}
	req, _ := http.NewRequest("GET", "http://x/", nil)
	req.Header.Set("Accept", "text/plain") // the agent's own value wins
	applyDefaultHeaders(req, svc)
	if req.Header.Get("Accept") != "text/plain" || req.Header.Get("X-Tenant") != "a" {
		t.Fatalf("applied: %v", req.Header)
	}
}
