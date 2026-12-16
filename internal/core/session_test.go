package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// The login endpoint takes the real password, so no rule may open it to an
// agent: not an allow-everything rule, not a rule naming it exactly.
func TestLoginPathAlwaysDenied(t *testing.T) {
	e := testEngine(t)
	var logins, direct atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(strings.TrimRight(r.URL.Path, "/"), "/api/login") {
			if r.Header.Get("X-Sid") != "" {
				direct.Add(1)
			}
			logins.Add(1)
			fmt.Fprint(w, `{"sid":"dummy-session-0001"}`)
			return
		}
		if r.Header.Get("X-Sid") != "dummy-session-0001" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	t.Cleanup(up.Close)
	svc := &store.Service{Name: "sess", BaseURL: up.URL, AuthType: "session", AllowHTTP: true, AllowPrivate: true, MaxRespKB: 64, TimeoutS: 5,
		Login: &store.Login{Path: "/api/login", Body: `{"password":"{{password}}"}`, TokenFrom: "json", TokenKey: "sid", SendAs: "header", SendName: "X-Sid"}}
	if err := proxy.ValidateLogin(svc); err != nil {
		t.Fatal(err)
	}
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if err := e.SetSecret(svc, "username", []byte("dummy-user")); err != nil {
		t.Fatal("username is optional but settable:", err)
	}
	if err := e.SetSecret(svc, "token", []byte("x")); err == nil {
		t.Fatal("session took a token field")
	}
	if err := e.SetSecret(svc, "password", []byte("dummy-password-1234")); err != nil {
		t.Fatal(err)
	}
	svc, _ = e.S.Service(svc.OwnerID, svc.ID)
	ctx := context.Background()
	for _, rs := range [][]rules.Rule{
		{{Method: "*", Pattern: "/**", Effect: rules.Allow}},
		{{Method: "*", Pattern: "/**", Effect: rules.Allow}, {Method: "POST", Pattern: "/api/login", Effect: rules.Allow}},
	} {
		if err := e.S.ReplaceRules(ctx, svc.ID, rs); err != nil {
			t.Fatal(err)
		}
		if _, err := e.Call(ctx, "agent", CallInput{Service: "sess", Method: "GET", Path: "/api/items"}); err != nil {
			t.Fatal(err)
		}
		for _, m := range []string{"POST", "GET"} {
			for _, p := range []string{"/api/login", "/API/Login", "/api/login/"} {
				_, err := e.Call(ctx, "agent", CallInput{Service: "sess", Method: m, Path: p, Body: map[string]string{"password": "guess"}})
				if err == nil {
					t.Fatalf("%s %s reached the login endpoint", m, p)
				}
				if !strings.Contains(err.Error(), "login endpoint") || strings.Contains(err.Error(), "suggest_paths") {
					t.Fatalf("%s %s: want the login-endpoint hint, got %v", m, p, err)
				}
			}
		}
		ops, _ := e.AllowedOps(ctx, svc, "", "")
		for _, op := range ops {
			if proxy.LoginPath(svc, op.Path) {
				t.Fatalf("login path listed as allowed: %v", op)
			}
		}
	}
	res, err := e.Suggest(ctx, "agent", SuggestInput{Service: "sess", Paths: []SuggestItem{{Method: "POST", Path: "/API/login/"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skipped) != 1 || res.Added != 0 || !strings.Contains(res.Skipped[0].Reason, "login endpoint") {
		t.Fatalf("suggest_paths must skip the login path: %+v", res)
	}
	if direct.Load() != 0 || logins.Load() != 1 {
		t.Fatalf("agent calls hit the login endpoint: logins %d, with session %d", logins.Load(), direct.Load())
	}
}
