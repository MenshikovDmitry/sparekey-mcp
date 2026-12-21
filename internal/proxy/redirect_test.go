package proxy

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"sparekey-mcp/internal/store"
)

// sparekey never follows a redirect on an API call, same host or not, so the
// credential can't travel with one, and the rules never get skipped for the
// path a redirect points at. The agent gets the 3xx and its Location (with
// the credential redacted) and can call the new path itself, through the rules.
func TestRedirectNotFollowed(t *testing.T) {
	var other, moved atomic.Int32
	elsewhere := serve(t, func(w http.ResponseWriter, r *http.Request) { other.Add(1) })
	for _, auth := range []struct{ typ, name string }{{"bearer", ""}, {"header", "X-API-Key"}, {"query", "api_key"}} {
		for _, target := range []string{"/moved", elsewhere.URL + "/steal"} {
			srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/moved" {
					moved.Add(1)
					return
				}
				http.Redirect(w, r, target+"?echo="+tok, http.StatusFound)
			})
			svc := svcFor(srv.URL)
			svc.AuthType, svc.AuthName = auth.typ, auth.name
			resp, err := newP().Do(context.Background(), svc, Secrets{"token": tok}, Request{Method: "GET", Path: "/start"})
			if err != nil {
				t.Fatalf("%s %s: %v", auth.typ, target, err)
			}
			loc := resp.Headers["Location"]
			if resp.Status != http.StatusFound || loc == "" || strings.Contains(loc, tok) {
				t.Errorf("%s %s: status %d, Location %q", auth.typ, target, resp.Status, loc)
			}
		}
	}
	if n := other.Load() + moved.Load(); n != 0 {
		t.Fatalf("a redirect was followed %d times", n)
	}
}

// A non-ASCII host lower-cases to a match for the locked origin but dials
// its IDNA form, another domain, so it is refused outright.
func TestNonASCIIHostRefused(t *testing.T) {
	for _, u := range []string{"https://apİ.example.com/v1", "https://bücher.example/"} {
		if _, err := ValidateBaseURL(&store.Service{BaseURL: u}); err == nil {
			t.Errorf("base_url %q accepted", u)
		}
		if _, err := ValidateTokenURL(&store.Service{TokenURL: u}); err == nil {
			t.Errorf("token_url %q accepted", u)
		}
	}
	if _, err := ValidateBaseURL(&store.Service{BaseURL: "https://xn--bcher-kva.example/v1"}); err != nil {
		t.Errorf("punycode refused: %v", err)
	}
}
