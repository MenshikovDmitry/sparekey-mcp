package clientip

import (
	"net/http/httptest"
	"testing"
)

func TestParse(t *testing.T) {
	tr, err := Parse("10.0.0.0/8, 192.168.1.5 ::1")
	if err != nil || len(tr) != 3 {
		t.Fatalf("got %v, %v", tr, err)
	}
	if _, err := Parse("10.0.0.0/8,nope"); err == nil {
		t.Fatal("bad entry accepted")
	}
	if tr, err := Parse(""); err != nil || len(tr) != 0 {
		t.Fatalf("empty: %v %v", tr, err)
	}
}

func TestClient(t *testing.T) {
	tr, _ := Parse("10.0.0.0/8")
	cases := []struct {
		remote, xff, want string
		trusted           Trusted
	}{
		// No trusted proxies: the header is ignored.
		{"203.0.113.9:4000", "1.2.3.4", "203.0.113.9", nil},
		// Untrusted peer can't pick its own address.
		{"203.0.113.9:4000", "1.2.3.4", "203.0.113.9", tr},
		// Trusted proxy: the rightmost untrusted hop is the client.
		{"10.0.0.2:4000", "1.2.3.4", "1.2.3.4", tr},
		{"10.0.0.2:4000", "6.6.6.6, 1.2.3.4", "1.2.3.4", tr},
		{"10.0.0.2:4000", "6.6.6.6, 1.2.3.4, 10.0.0.7", "1.2.3.4", tr},
		// Garbled or missing header: the proxy address.
		{"10.0.0.2:4000", "junk", "10.0.0.2", tr},
		{"10.0.0.2:4000", "", "10.0.0.2", tr},
		{"[::ffff:10.0.0.2]:4000", "1.2.3.4", "1.2.3.4", tr},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := c.trusted.Client(r); got != c.want {
			t.Errorf("%s xff=%q: got %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}
