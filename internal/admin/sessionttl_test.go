package admin

import (
	"net/http/httptest"
	"testing"
	"time"
)

// A sign-in lasts 30 days by default, or SessionTTL when set, in the cookie
// and on the server.
func TestSessionLifetime(t *testing.T) {
	for _, c := range []struct {
		set, want time.Duration
	}{{0, 30 * 24 * time.Hour}, {2 * 24 * time.Hour, 2 * 24 * time.Hour}} {
		s := &Server{SessionTTL: c.set, sessions: map[string]session{}}
		w := httptest.NewRecorder()
		s.startSession(w, httptest.NewRequest("POST", "/api/login", nil), "u1")
		ck := w.Result().Cookies()
		if len(ck) != 1 || ck[0].MaxAge != int(c.want.Seconds()) {
			t.Fatalf("set %v: cookie %v", c.set, ck)
		}
		for _, ss := range s.sessions {
			if d := time.Until(ss.exp); d < c.want-time.Minute || d > c.want {
				t.Fatalf("set %v: server expiry in %v", c.set, d)
			}
		}
	}
}
