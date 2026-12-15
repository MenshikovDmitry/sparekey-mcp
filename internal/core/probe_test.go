package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

func testEngine(t *testing.T) *Engine {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	kek, err := seal.ParseKEK([]byte(strings.Repeat("ab", 32)))
	if err != nil {
		t.Fatal(err)
	}
	e, err := New(s, kek)
	if err != nil {
		t.Fatal(err)
	}
	e.P.AllowLoopback = true
	return e
}

// runProbe walks the plan the way the admin UI does: stop at the first
// conclusive answer, then look for a spec only if the connection works.
func runProbe(e *Engine, svc *store.Service, check string) (last *ProbeResult, spec *ProbeResult) {
	plan := ProbePlan(svc, check)
	connected := false
	for i, st := range plan {
		if st.Kind == "skip" {
			continue
		}
		if st.Kind == "spec" {
			if !connected {
				break
			}
			if r := e.ProbeStepAt(context.Background(), svc, check, i); r.Verdict == "spec" {
				return last, r
			}
			continue
		}
		last = e.ProbeStepAt(context.Background(), svc, check, i)
		switch last.Verdict {
		case "ok", "reachable":
			connected = true
		case "denied", "fail", "limited":
			return last, nil
		}
		if connected {
			// skip the rest of the connection steps
			for j := i + 1; j < len(plan) && plan[j].Kind != "spec"; j++ {
				plan[j].Kind = "skip"
			}
		}
	}
	return last, nil
}

type mockAPI struct {
	hits  []string
	token string            // bearer token the API wants; "" for none
	auth  map[string]bool   // paths that need the token
	open  map[string]string // paths that answer without one
}

func (m *mockAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.hits = append(m.hits, r.URL.Path)
	if body, ok := m.open[r.URL.Path]; ok {
		w.Write([]byte(body))
		return
	}
	if m.auth[r.URL.Path] {
		if r.Header.Get("Authorization") != "Bearer "+m.token {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"ok":true}`))
		return
	}
	http.NotFound(w, r)
}

func mockService(t *testing.T, e *Engine, m *mockAPI, base, token string) *store.Service {
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	svc := &store.Service{Name: "m", BaseURL: srv.URL + base, AuthType: "bearer", AllowHTTP: true, AllowPrivate: true, MaxRespKB: 64, TimeoutS: 5}
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if token != "" {
		if err := e.SetSecret(svc, "token", []byte(token)); err != nil {
			t.Fatal(err)
		}
	}
	svc, _ = e.S.Service(e.Owner, svc.ID)
	return svc
}

// Base URL given as /api, the API lives at /api/v1: found within a few
// calls, with a one-click fix for the base URL.
func TestProbeBaseMissingVersion(t *testing.T) {
	e := testEngine(t)
	m := &mockAPI{token: "dummy-token", auth: map[string]bool{"/api/v1/about": true}}
	svc := mockService(t, e, m, "/api", "dummy-token")
	r, _ := runProbe(e, svc, "")
	if r.Verdict != "ok" || r.Path != "/about" || !strings.HasSuffix(r.SuggestBase, "/api/v1") {
		t.Fatalf("got %+v", r)
	}
	if len(m.hits) < 4 || m.hits[3] != "/api/v1/about" {
		t.Fatalf("calls before the hit: %v", m.hits)
	}
}

// Base URL is the bare host, the API is under /api/v1 and /version is open.
// The token-checking path wins over the open one.
func TestProbeBareHost(t *testing.T) {
	e := testEngine(t)
	m := &mockAPI{token: "dummy-token", auth: map[string]bool{"/api/v1/user": true}, open: map[string]string{"/api/v1/version": `{"v":"1"}`}}
	svc := mockService(t, e, m, "", "dummy-token")
	r, _ := runProbe(e, svc, "")
	if r.Verdict != "ok" || r.Path != "/user" || !strings.HasSuffix(r.SuggestBase, "/api/v1") {
		t.Fatalf("got %+v (hits %v)", r, m.hits)
	}
}

// Wrong token: one 401 is conclusive, nothing more is sent.
func TestProbeTokenRefused(t *testing.T) {
	e := testEngine(t)
	m := &mockAPI{token: "dummy-token", auth: map[string]bool{"/v1/me": true}}
	svc := mockService(t, e, m, "/v1", "dummy-wrong")
	r, _ := runProbe(e, svc, "")
	if r.Verdict != "denied" || len(m.hits) != 1 || r.SuggestBase != "" {
		t.Fatalf("got %+v after %v", r, m.hits)
	}
}

// Nothing anywhere: a short, bounded list, and no spec lookups.
func TestProbeNothingFound(t *testing.T) {
	e := testEngine(t)
	m := &mockAPI{}
	svc := mockService(t, e, m, "", "dummy-token")
	r, spec := runProbe(e, svc, "/custom")
	if r.Verdict != "none" || spec != nil {
		t.Fatalf("got %+v", r)
	}
	if len(m.hits) > 8 || m.hits[0] != "/custom" {
		t.Fatalf("calls: %v", m.hits)
	}
	for _, h := range m.hits {
		if strings.HasSuffix(h, ".json") {
			t.Fatalf("looked for a spec without a connection: %v", m.hits)
		}
	}
}

// Connected, and the API publishes its description: the spec is found.
func TestProbeFindsSpec(t *testing.T) {
	e := testEngine(t)
	m := &mockAPI{token: "dummy-token", auth: map[string]bool{"/me": true}, open: map[string]string{"/openapi.json": `{"openapi":"3.0.0","info":{"title":"t","version":"1"},"paths":{}}`}}
	svc := mockService(t, e, m, "", "dummy-token")
	r, spec := runProbe(e, svc, "")
	if r.Verdict != "ok" || spec == nil || spec.Path != "/openapi.json" {
		t.Fatalf("got %+v spec %+v", r, spec)
	}
	doc, err := e.FetchSpec(context.Background(), svc, "", spec.Step)
	if err != nil || !strings.Contains(string(doc), "openapi") {
		t.Fatalf("fetch: %v %s", err, doc)
	}
	if _, err := e.FetchSpec(context.Background(), svc, "", 0); err == nil {
		t.Fatal("fetched a non-spec step as a spec")
	}
}

// Nothing listening: conclusive at once.
func TestProbeConnectionRefused(t *testing.T) {
	e := testEngine(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	svc := &store.Service{Name: "x", BaseURL: url, AuthType: "none", AllowHTTP: true, AllowPrivate: true}
	r, _ := runProbe(e, svc, "")
	if r.Verdict != "fail" || r.Step != 0 || !strings.Contains(r.Hint, "Nothing is listening") {
		t.Fatalf("got %+v", r)
	}
}

// Every step stays on the service's origin, and the list stays short.
func TestProbePlanBounds(t *testing.T) {
	for _, base := range []string{"https://h.example", "https://h.example/api", "https://h.example/app/api/v1", "https://h.example/v2/"} {
		plan := ProbePlan(&store.Service{BaseURL: base}, "/x")
		n := 0
		for _, st := range plan {
			if !strings.HasPrefix(st.Base, "https://h.example") || strings.Contains(st.Base[len("https://h.example"):], "//") {
				t.Fatalf("%s: step leaves the origin: %+v", base, st)
			}
			if st.Kind != "spec" {
				n++
			}
		}
		if n > 8 || n < 6 || len(plan)-n != 2 {
			t.Fatalf("%s: %d connection steps, %d in all: %+v", base, n, len(plan), plan)
		}
		if plan[0].Path != "/x" || plan[0].Base != strings.TrimRight(base, "/") {
			t.Fatalf("%s: check path not first: %+v", base, plan[0])
		}
	}
	// /app/api/v1 keeps the /app mount point
	plan := ProbePlan(&store.Service{BaseURL: "https://h.example/app/api"}, "")
	for _, st := range plan {
		if !strings.HasPrefix(st.Base, "https://h.example/app") {
			t.Fatalf("lost the mount point: %+v", st)
		}
	}
}

// A denied call on a path that already waits for review says so, so the
// agent asks the user instead of proposing it again.
func TestDeniedPathPending(t *testing.T) {
	e := testEngine(t)
	svc := &store.Service{Name: "api", BaseURL: "https://api.example.invalid", AuthType: "none"}
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.S.AddSuggested(svc.ID, "agent", []store.Suggested{{Method: "GET", Path: "/items/{id}"}}); err != nil {
		t.Fatal(err)
	}
	_, err := e.Call(context.Background(), "agent", CallInput{Service: "api", Method: "GET", Path: "/items/42"})
	if err == nil || !strings.Contains(err.Error(), "already waiting for the user's review (suggested as GET /items/{id})") {
		t.Fatalf("got %v", err)
	}
	_, err = e.Call(context.Background(), "agent", CallInput{Service: "api", Method: "POST", Path: "/items"})
	if err == nil || strings.Contains(err.Error(), "already waiting") || !strings.Contains(err.Error(), "propose it with suggest_paths") {
		t.Fatalf("got %v", err)
	}
}
