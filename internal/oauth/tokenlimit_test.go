package oauth

import (
	"net/url"
	"testing"
	"time"
)

// A failed token request counts against that client and address only, and
// successful ones not at all.
func TestTokenLimitFailuresOnly(t *testing.T) {
	v := setup(t, time.Hour)
	client := v.register(t)
	for i := 0; i < tokenLimit; i++ {
		v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"skr_nope"}, "client_id": {client}})
	}
	if st, _ := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"skr_nope"}, "client_id": {client}}); st != 429 {
		t.Fatalf("after %d failures: %d, want 429", tokenLimit, st)
	}
	// another address with the same public client id is not blocked
	if v.as.limited(client + " 203.0.113.9") {
		t.Fatal("failures from one address block another")
	}
}
