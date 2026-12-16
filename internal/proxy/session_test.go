package proxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sparekey-mcp/internal/store"
)

// Dummy login; never a real one.
const (
	sUser = `dummy"user`
	sPass = `dummy&pass"=word+1`
)

func sessSecrets() Secrets { return Secrets{"username": sUser, "password": sPass} }

func sessSvc(u string, l store.Login) *store.Service {
	s := svcFor(u)
	s.AuthType = "session"
	s.Login = &l
	if err := ValidateLogin(s); err != nil {
		panic(err)
	}
	return s
}

// sessionAPI is a small API with a login endpoint. Each login makes a new
// session id; valid() says whether one is still live.
type sessionAPI struct {
	mu     sync.Mutex
	live   map[string]bool
	logins atomic.Int32
	calls  atomic.Int32
}

func (a *sessionAPI) newSID() string {
	n := a.logins.Add(1)
	sid := fmt.Sprintf("sid-%d-dummy-session-value", n)
	a.mu.Lock()
	a.live[sid] = true
	a.mu.Unlock()
	return sid
}

func (a *sessionAPI) valid(sid string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.live[sid]
}

func (a *sessionAPI) expireAll() {
	a.mu.Lock()
	a.live = map[string]bool{}
	a.mu.Unlock()
}

func newSessionAPI() *sessionAPI { return &sessionAPI{live: map[string]bool{}} }

func TestSessionCookieForm(t *testing.T) {
	api := newSessionAPI()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			r.ParseForm()
			if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.PostForm.Get("username") != sUser || r.PostForm.Get("password") != sPass {
				fmt.Fprint(w, "Fails.") // 200 with no cookie, like some real APIs
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: api.newSID()})
			fmt.Fprint(w, "Ok.")
		default:
			api.calls.Add(1)
			c, err := r.Cookie("SID")
			if err != nil || !api.valid(c.Value) {
				w.WriteHeader(403)
				return
			}
			fmt.Fprintf(w, `{"echo":%q}`, c.Value)
		}
	})
	svc := sessSvc(srv.URL, store.Login{Path: "/api/v2/auth/login", BodyType: "form", Body: "username={{username}}&password={{password}}",
		TokenFrom: "cookie", TokenKey: "SID", SendAs: "cookie", SendName: "SID", RenewOn: []int{403}})
	p := newP()
	for i := 0; i < 3; i++ {
		resp, err := p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/api/v2/app/version"})
		if err != nil || resp.Status != 200 {
			t.Fatal(resp, err)
		}
		if strings.Contains(resp.Body, "sid-") || !resp.Redacted {
			t.Fatalf("session id reached the agent: %s", resp.Body)
		}
	}
	if api.logins.Load() != 1 {
		t.Fatalf("logins = %d, want 1 (cached)", api.logins.Load())
	}
	// The session ends server-side: the next call logs in again, once.
	api.expireAll()
	p.tokens[svc.ID].got = time.Now().Add(-time.Minute)
	resp, err := p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/x"})
	if err != nil || resp.Status != 200 || api.logins.Load() != 2 {
		t.Fatalf("renew on 403: %v %v logins=%d", resp, err, api.logins.Load())
	}
	// A wrong password answers 200 "Fails." with no cookie.
	p.Forget(svc.ID)
	_, err = p.Do(context.Background(), svc, Secrets{"username": sUser, "password": "wrong-password"}, Request{Method: "GET", Path: "/x"})
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Kind != "login" || ue.Retryable || !strings.Contains(ue.Hint, "no session token") {
		t.Fatalf("got %v", err)
	}
}

func TestSessionJSONTokenHeader(t *testing.T) {
	api := newSessionAPI()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/auth":
			var in struct{ Username, Password string }
			b, _ := io.ReadAll(r.Body)
			if json.Unmarshal(b, &in) != nil || in.Username != sUser || in.Password != sPass || r.Header.Get("X-Client") != "sparekey "+sUser {
				w.WriteHeader(422)
				fmt.Fprintf(w, `{"message":"invalid credentials for %s"}`, in.Password)
				return
			}
			fmt.Fprintf(w, `{"data":[{"jwt":%q}]}`, api.newSID())
		default:
			api.calls.Add(1)
			tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || !api.valid(tok) {
				w.WriteHeader(401)
				return
			}
			fmt.Fprint(w, `{"ok":true}`)
		}
	})
	l := store.Login{Path: "/api/auth", Body: `{"username":"{{username}}","password":"{{password}}"}`, Headers: []string{"x-client: sparekey {{username}}"},
		TokenFrom: "json", TokenKey: "data.0.jwt", SendAs: "header", SendName: "Authorization", SendValue: "Bearer {{token}}"}
	svc := sessSvc(srv.URL, l)
	p := newP()
	resp, err := p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/api/x", Headers: map[string]string{"Authorization": "Bearer agent-made-up"}})
	if err != nil || resp.Status != 200 {
		t.Fatal(resp, err)
	}
	api.expireAll()
	p.tokens[svc.ID].got = time.Now().Add(-time.Minute)
	if resp, err = p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/api/x"}); err != nil || resp.Status != 200 || api.logins.Load() != 2 {
		t.Fatalf("renew on 401: %v %v %d", resp, err, api.logins.Load())
	}
	// A login refused with 422 names neither the password nor the body.
	p.Forget(svc.ID)
	_, err = p.Do(context.Background(), svc, Secrets{"username": "x", "password": "nope"}, Request{Method: "GET", Path: "/api/x"})
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Kind != "login" || !strings.Contains(ue.Hint, "422") || strings.Contains(ue.Hint, "invalid credentials") {
		t.Fatalf("got %v", err)
	}
	p.Forget(svc.ID)
	_, err = p.Do(context.Background(), svc, Secrets{"username": sUser, "password": "wrong-dummy-password"}, Request{Method: "GET", Path: "/api/x"})
	if errors.As(err, &ue); strings.Contains(ue.Detail, "wrong-dummy") || !strings.Contains(ue.Detail, "[REDACTED]") {
		t.Fatalf("detail kept a secret: %s", ue.Detail)
	}
}

func TestSessionHeaderSourceAndQuerySend(t *testing.T) {
	api := newSessionAPI()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			if r.Method != http.MethodGet || r.URL.Query().Get("pw") != sPass {
				w.WriteHeader(401)
				return
			}
			w.Header().Set("X-Session", api.newSID())
			return
		}
		if !api.valid(r.URL.Query().Get("sid")) {
			w.WriteHeader(401)
			return
		}
		fmt.Fprintf(w, `{"q":%q}`, r.URL.RawQuery)
	})
	svc := sessSvc(srv.URL, store.Login{Method: "get", Path: "/login", Query: "pw={{password}}", TokenFrom: "header", TokenKey: "X-Session", SendAs: "query", SendName: "sid"})
	p := newP()
	resp, err := p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/a", Query: url.Values{"x": {"1"}}})
	if err != nil || resp.Status != 200 || strings.Contains(resp.Body, "sid-1") {
		t.Fatal(resp, err)
	}
	// The agent may not set the session parameter itself.
	_, err = p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/a", Query: url.Values{"SID": {"mine"}}})
	var re *RequestError
	if !errors.As(err, &re) || re.Kind != "refused" {
		t.Fatalf("got %v", err)
	}
	// Wrong password: refused, not retryable.
	p.Forget(svc.ID)
	_, err = p.Do(context.Background(), svc, Secrets{"password": "bad"}, Request{Method: "GET", Path: "/a"})
	var ue *UpstreamError
	if !errors.As(err, &ue) || ue.Kind != "login" || ue.Retryable || !strings.Contains(ue.Hint, "refused") {
		t.Fatalf("got %v", err)
	}
}

func TestSessionOneLoginAtATime(t *testing.T) {
	api := newSessionAPI()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			time.Sleep(50 * time.Millisecond)
			fmt.Fprintf(w, `{"token":%q}`, api.newSID())
			return
		}
		if !api.valid(r.Header.Get("X-Token")) {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, "{}")
	})
	svc := sessSvc(srv.URL, store.Login{Path: "/login", Body: `{"p":"{{password}}"}`, TokenFrom: "json", TokenKey: "token", SendAs: "header", SendName: "X-Token"})
	p := newP()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if resp, err := p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/a"}); err != nil || resp.Status != 200 {
				t.Error(resp, err)
			}
		}()
	}
	wg.Wait()
	if n := api.logins.Load(); n != 1 {
		t.Fatalf("logins = %d, want 1", n)
	}
}

func TestSessionRenewAfterAndStatuses(t *testing.T) {
	api := newSessionAPI()
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			fmt.Fprintf(w, `{"session":{"sid":%q,"valid":true}}`, api.newSID())
		case "/forbidden":
			w.WriteHeader(403)
		case "/down":
			w.WriteHeader(503)
		default:
			if !api.valid(r.Header.Get("sid")) {
				w.WriteHeader(401)
			}
		}
	})
	svc := sessSvc(srv.URL, store.Login{Path: "/login", Body: `{"password":"{{password}}"}`, TokenFrom: "json", TokenKey: "session.sid", SendAs: "header", SendName: "sid", RenewAfterS: 60})
	p := newP()
	do := func(path string) int {
		resp, err := p.Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: path})
		if err != nil {
			t.Fatal(err)
		}
		return resp.Status
	}
	do("/a")
	p.tokens[svc.ID].got = time.Now().Add(-time.Hour)
	// 403 is not in renew_on (default 401): no new login.
	if do("/forbidden") != 403 || api.logins.Load() != 1 {
		t.Fatalf("403 renewed: %d logins", api.logins.Load())
	}
	// renew_after_s: the session is renewed before it is used again.
	p.tokens[svc.ID].exp = time.Now().Add(-time.Second)
	if do("/a") != 200 || api.logins.Load() != 2 {
		t.Fatalf("renew_after: %d logins", api.logins.Load())
	}
	// A just-made session that gets 401 is not renewed in a loop.
	api.expireAll()
	if do("/a") != 401 || api.logins.Load() != 2 {
		t.Fatalf("fresh token renewed: %d logins", api.logins.Load())
	}
}

func TestSessionLoginFailures(t *testing.T) {
	cases := []struct {
		name  string
		h     http.HandlerFunc
		retry bool
		hint  string
	}{
		{"5xx", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(502) }, true, "502"},
		{"redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://example.invalid/x", 302) }, false, "redirect"},
		{"not json", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html>") }, false, "no session token"},
		{"huge", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, strings.Repeat("a", maxLoginBody+10)) }, false, "too large"},
		{"crlf", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"token":"a\r\nX-Evil: 1"}`) }, false, "malformed"},
	}
	for _, c := range cases {
		srv := serve(t, c.h)
		svc := sessSvc(srv.URL, store.Login{Path: "/login", Body: `{"p":"{{password}}"}`, TokenFrom: "json", TokenKey: "token", SendAs: "header", SendName: "X-Token"})
		_, err := newP().Do(context.Background(), svc, sessSecrets(), Request{Method: "GET", Path: "/a"})
		var ue *UpstreamError
		if !errors.As(err, &ue) || ue.Kind != "login" || ue.Retryable != c.retry || !strings.Contains(ue.Hint, c.hint) {
			t.Errorf("%s: got %#v", c.name, err)
		}
	}
	// Username used in the template but not set.
	svc := sessSvc("http://127.0.0.1:1", store.Login{Path: "/login", Body: `{"u":"{{username}}","p":"{{password}}"}`, TokenFrom: "json", TokenKey: "token", SendAs: "header", SendName: "X-Token"})
	_, err := newP().Do(context.Background(), svc, Secrets{"password": "x"}, Request{Method: "GET", Path: "/a"})
	var ue *UpstreamError
	if !errors.As(err, &ue) || !strings.Contains(ue.Hint, "username is not set") {
		t.Fatalf("got %v", err)
	}
}

func TestValidateLogin(t *testing.T) {
	good := store.Login{Path: "/login", Body: `{"u":"{{username}}","p":"{{password}}"}`, TokenFrom: "json", TokenKey: "token", SendAs: "header", SendName: "X-Token"}
	bad := map[string]func(l *store.Login){
		"method":        func(l *store.Login) { l.Method = "DELETE" },
		"path dots":     func(l *store.Login) { l.Path = "/a/../login" },
		"path rel":      func(l *store.Login) { l.Path = "login" },
		"body type":     func(l *store.Login) { l.BodyType = "xml" },
		"json unquoted": func(l *store.Login) { l.Body = `{"p":{{password}}}` },
		"header host":   func(l *store.Login) { l.Headers = []string{"Host: evil"} },
		"header cookie": func(l *store.Login) { l.Headers = []string{"Cookie: a=b"} },
		"header crlf":   func(l *store.Login) { l.Headers = []string{"X-A: b\r\nX-B: c"} },
		"header shape":  func(l *store.Login) { l.Headers = []string{"no colon"} },
		"token from":    func(l *store.Login) { l.TokenFrom = "body" },
		"token key":     func(l *store.Login) { l.TokenKey = "" },
		"send as":       func(l *store.Login) { l.SendAs = "body" },
		"send cookie":   func(l *store.Login) { l.SendName = "Cookie" },
		"send host":     func(l *store.Login) { l.SendName = "Host" },
		"send value":    func(l *store.Login) { l.SendValue = "Bearer x" },
		"query value":   func(l *store.Login) { l.SendAs, l.SendName, l.SendValue = "query", "sid", "x{{token}}" },
		"renew 200":     func(l *store.Login) { l.RenewOn = []int{200} },
		"renew neg":     func(l *store.Login) { l.RenewAfterS = -1 },
	}
	for name, f := range bad {
		l := good
		f(&l)
		if err := ValidateLogin(&store.Service{AuthType: "session", Login: &l}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	l := good
	s := &store.Service{AuthType: "session", Login: &l}
	if err := ValidateLogin(s); err != nil || l.Method != "POST" || l.BodyType != "json" || l.SendValue != "{{token}}" || len(l.RenewOn) != 1 {
		t.Fatalf("%v %+v", err, l)
	}
	if ValidateLogin(&store.Service{AuthType: "session"}) == nil {
		t.Fatal("no login accepted")
	}
	// The session header can't also be passed through from the agent.
	s.ExtraHeaders = []string{"x-token"}
	if ValidateExtraHeaders(s) == nil {
		t.Fatal("session header allowed as an extra header")
	}
}

func TestLoginPath(t *testing.T) {
	s := &store.Service{AuthType: "session", Login: &store.Login{Path: "/api/Auth/Login"}}
	for _, p := range []string{"/api/Auth/Login", "/api/auth/login", "/API/AUTH/LOGIN/"} {
		if !LoginPath(s, p) {
			t.Errorf("%s not matched", p)
		}
	}
	if LoginPath(s, "/api/auth/logout") || LoginPath(&store.Service{AuthType: "bearer"}, "/api/auth/login") {
		t.Fatal("matched too much")
	}
}

func TestJSONPath(t *testing.T) {
	d := []byte(`{"a":{"b":[{"c":"x"},{"c":12345}]},"s":"top"}`)
	for path, want := range map[string]string{"s": "top", "a.b.0.c": "x", "a.b.1.c": "12345", "a.b.2.c": "", "a.x": "", "a": "", "a.b.-1": ""} {
		if got := jsonPath(d, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}
