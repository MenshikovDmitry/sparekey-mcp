package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// A note on a path the agent can already call is saved at once, with no
// review; a note on a new path waits with its suggestion. Calls that keep
// failing with a "wrong request" status mark the note as maybe out of date,
// and a call that works, or a new note, clears that.
func TestPathNotes(t *testing.T) {
	e := testEngine(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code, _ := strconv.Atoi(r.URL.Query().Get("code"))
		w.WriteHeader(max(code, 200))
	}))
	t.Cleanup(up.Close)
	svc := &store.Service{Name: "api", BaseURL: up.URL, AuthType: "none", AllowHTTP: true, AllowPrivate: true, MaxRespKB: 64, TimeoutS: 5}
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := e.S.ReplaceRules(ctx, svc.ID, []rules.Rule{{Method: "GET", Pattern: "/items/*", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	res, err := e.Suggest(ctx, "claude", SuggestInput{Service: "api", Paths: []SuggestItem{
		{Method: "GET", Path: "/items/{id}", Note: "id is the numeric id,\nnot the slug"},
		{Method: "POST", Path: "/items", Note: "multipart, field file"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Noted != 1 {
		t.Fatalf("notes saved: %+v", res)
	}
	n, _ := e.S.PathNote(svc.ID, "GET", "/items/{id}")
	if n == nil || n.Note != "id is the numeric id, not the slug" || n.By != "claude" {
		t.Fatalf("note: %+v", n)
	}
	if n, _ := e.S.PathNote(svc.ID, "POST", "/items"); n != nil {
		t.Fatalf("note on a path that needs review saved early: %+v", n)
	}
	if l, _ := e.S.SuggestedList(svc.ID); len(l) != 1 || l[0].Path != "/items" {
		t.Fatalf("suggestions: %+v", l)
	}

	get := func(code string) *store.PathNote {
		t.Helper()
		in := CallInput{Service: "api", Method: "GET", Path: "/items/7"}
		if code != "" {
			in.Query = map[string]any{"code": code}
		}
		resp, err := e.Call(ctx, "claude", in)
		if err != nil {
			t.Fatal(err)
		}
		return resp.Note
	}
	for i := 1; i <= store.StaleAfter; i++ {
		if n := get("422"); n == nil || n.Fails != i {
			t.Fatalf("fail %d: %+v", i, n)
		}
	}
	if n, _ := e.S.PathNote(svc.ID, "GET", "/items/{id}"); !n.Stale() {
		t.Fatalf("not stale after %d failures: %+v", store.StaleAfter, n)
	}
	get("404") // not about the request's shape: no change
	if n := get(""); n == nil || n.Stale() || n.Fails != 0 {
		t.Fatalf("a working call should clear it: %+v", n)
	}
	if n, _ := e.S.PathNote(svc.ID, "GET", "/items/{id}"); n.Fails != 0 || n.LastOK == 0 {
		t.Fatalf("stored after success: %+v", n)
	}

	// A new note replaces the old one and starts afresh; blank clears it.
	get("400")
	if err := e.S.SetPathNote(svc.ID, "GET", "/items/{id}", "use ?full=1 for details", ""); err != nil {
		t.Fatal(err)
	}
	if n, _ := e.S.PathNote(svc.ID, "GET", "/items/{id}"); n.Note != "use ?full=1 for details" || n.By != "" || n.Fails != 0 {
		t.Fatalf("replaced: %+v", n)
	}
	if l, _ := e.S.PathNotes(svc.ID); len(l) != 1 {
		t.Fatalf("one note per path: %+v", l)
	}
	e.S.SetPathNote(svc.ID, "GET", "/items/{id}", "", "")
	if l, _ := e.S.PathNotes(svc.ID); len(l) != 0 {
		t.Fatalf("cleared: %+v", l)
	}
}
