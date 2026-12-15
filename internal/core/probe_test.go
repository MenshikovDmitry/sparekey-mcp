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

// An API that only serves /api/v1/about, like Firefly III with base URL /api.
func TestProbeFindsCommonPath(t *testing.T) {
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		if r.URL.Path == "/api/v1/about" {
			w.Write([]byte(`{"ok":true}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	e := testEngine(t)
	svc := &store.Service{Name: "ff", BaseURL: srv.URL + "/api", AuthType: "none", AllowHTTP: true, AllowPrivate: true}
	r := e.Probe(context.Background(), svc, "/health")
	if !r.OK || r.Path != "/v1/about" || r.Status != 200 {
		t.Fatalf("got %+v", r)
	}
	if len(r.Tried) == 0 || r.Tried[0].Path != "/health" || r.Tried[0].Status != 404 {
		t.Fatalf("tried: %+v", r.Tried)
	}
	if !strings.Contains(r.Hint, "reachable") || !strings.Contains(r.Hint, "Use /v1/about") {
		t.Fatalf("hint: %s", r.Hint)
	}
	if hits[len(hits)-1] != "/api/v1/about" {
		t.Fatalf("did not stop at the first hit: %v", hits)
	}
}

// Nothing anywhere: keep the first result, list what was tried, say it's reachable.
func TestProbeNothingFound(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	e := testEngine(t)
	svc := &store.Service{Name: "x", BaseURL: srv.URL, AuthType: "none", AllowHTTP: true, AllowPrivate: true}
	r := e.Probe(context.Background(), svc, "/")
	if r.OK || r.Path != "/" || r.Status != 404 || len(r.Tried) != len(probePaths)-1 {
		t.Fatalf("got %+v", r)
	}
	if !strings.HasPrefix(r.Hint, "The server is reachable") {
		t.Fatalf("hint: %s", r.Hint)
	}
}

// A path that answers (even 401) is reported as is, with no extra calls.
func TestProbeNoFallbackWhenAnswered(t *testing.T) {
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.WriteHeader(401)
	}))
	defer srv.Close()
	e := testEngine(t)
	svc := &store.Service{Name: "x", BaseURL: srv.URL, AuthType: "none", AllowHTTP: true, AllowPrivate: true}
	if r := e.Probe(context.Background(), svc, "/user"); r.Status != 401 || len(r.Tried) != 0 || n != 1 {
		t.Fatalf("got %+v after %d calls", r, n)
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
