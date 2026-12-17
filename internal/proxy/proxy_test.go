package proxy

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"sparekey-mcp/internal/store"
)

const tok = "dummy_TOK3n/ab+CDef_0123456789xyz"

func svcFor(u string) *store.Service {
	return &store.Service{ID: "s1", BaseURL: u, AuthType: "bearer", AllowHTTP: true, AllowPrivate: true, TimeoutS: 2}
}

func jsonEsc(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		fmt.Fprintf(&b, `\u%04x`, c)
	}
	return b.String()
}

func TestRedactForms(t *testing.T) {
	r := NewRedactor(&store.Service{AuthType: "basic"}, Secrets{"token": tok, "username": "dummy-user", "password": "dummy-pass-xyz"})
	mixed := ""
	for i, c := range []byte(tok) {
		if i%2 == 0 {
			mixed += fmt.Sprintf("%%%02X", c)
		} else {
			mixed += fmt.Sprintf("%%%02x", c)
		}
	}
	blob := func(pre string, enc *base64.Encoding) string { return enc.EncodeToString([]byte(pre + tok + "tail")) }
	cases := map[string]string{
		"plain":           tok,
		"query":           url.QueryEscape(tok),
		"mixed percent":   mixed,
		"json unicode":    jsonEsc(tok),
		"json slash":      strings.ReplaceAll(tok, "/", `\/`),
		"hex":             hex.EncodeToString([]byte(tok)),
		"HEX":             strings.ToUpper(hex.EncodeToString([]byte(tok))),
		"b64 at 0":        blob("", base64.StdEncoding),
		"b64 at 1":        blob("x", base64.StdEncoding),
		"b64 at 2":        blob("xy", base64.StdEncoding),
		"b64url at 1":     blob("x", base64.URLEncoding),
		"b64 bearer":      base64.StdEncoding.EncodeToString([]byte("Authorization: Bearer " + tok)),
		"b64 basic":       base64.StdEncoding.EncodeToString([]byte("dummy-user:dummy-pass-xyz")),
		"b64 json-escape": strings.ReplaceAll(blob("x", base64.StdEncoding), "/", `\/`),
	}
	for name, in := range cases {
		out, hit := r.Apply(`{"echo":"` + in + `"}`)
		if !hit || strings.Contains(out, tok[:12]) {
			t.Errorf("%s: not redacted: %s", name, out)
		}
	}
	if out, hit := r.Apply("nothing secret here"); hit || out != "nothing secret here" {
		t.Errorf("false positive: %s", out)
	}
	if s, hit := r.ScrubTail("abc" + tok[:9]); !hit || strings.Contains(s, tok[:9]) {
		t.Errorf("tail not scrubbed: %s", s)
	}
}

func serve(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func newP() *Proxy { p := New(); p.AllowLoopback = true; return p }

func TestRedactAtSizeCap(t *testing.T) {
	for shift := 0; shift < 12; shift++ {
		srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprint(w, strings.Repeat("a", 1024-shift)+tok+strings.Repeat("b", 50))
		})
		svc := svcFor(srv.URL)
		svc.MaxRespKB = 1
		resp, err := newP().Do(context.Background(), svc, Secrets{"token": tok}, Request{Method: "GET", Path: "/x"})
		if err != nil {
			t.Fatal(err)
		}
		if !resp.Truncated || strings.Contains(resp.Body, tok[:5]) {
			t.Errorf("shift %d: token fragment leaked at the cap: …%s", shift, resp.Body[len(resp.Body)-20:])
		}
	}
}

func TestBinaryBodyRedacted(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(append([]byte{0, 1, 2}, []byte("key="+tok)...))
	})
	resp, err := newP().Do(context.Background(), svcFor(srv.URL), Secrets{"token": tok}, Request{Method: "GET", Path: "/x"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.BodyEncoding != "binary" || resp.Body != "" || bytes.Contains(resp.Raw, []byte(tok)) || !resp.Redacted {
		t.Errorf("binary body leaked the token")
	}
}

func multipartBody(name string) (string, []byte) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField(name, "DELETE")
	w.Close()
	return w.FormDataContentType(), b.Bytes()
}

func TestMethodOverride(t *testing.T) {
	mpCT, mpBody := multipartBody("_method")
	bad := []Request{
		{Query: map[string][]string{"_method": {"DELETE"}}},
		{Query: map[string][]string{".method": {"DELETE"}}},
		{Query: map[string][]string{" _method": {"DELETE"}}},
		{Query: map[string][]string{"_METHOD[]": {"DELETE"}}},
		{Body: []byte(`{"_method":"DELETE"}`)},
		{Body: []byte(`a=1;_method=DELETE`)},
		{Body: []byte(`a=%zz&_method=DELETE`)},
		{Body: []byte(`%5Fmethod=DELETE`)},
		{Body: []byte(`.method=DELETE`)},
		{Body: []byte(`_method%5B%5D=DELETE`)},
		{Headers: map[string]string{"Content-Type": mpCT}, Body: mpBody},
		{Headers: map[string]string{"content-type": "multipart/form-data"}, Body: []byte("x")},
		{Headers: map[string]string{"Content-Type": "multipart/form-data; boundary=zz"}, Body: []byte("not multipart")},
	}
	for i, r := range bad {
		if err := methodOverride(r); err == nil {
			t.Errorf("case %d: override not refused", i)
		}
	}
	okCT, okBody := multipartBody("file")
	good := []Request{
		{Query: map[string][]string{"method": {"x"}, "x_method": {"y"}}},
		{Body: []byte(`{"method":"card","note":"_method=DELETE inside a string"}`)},
		{Headers: map[string]string{"Content-Type": okCT}, Body: okBody},
	}
	for i, r := range good {
		if err := methodOverride(r); err != nil {
			t.Errorf("good case %d refused: %v", i, err)
		}
	}
}

func kindOf(t *testing.T, err error) string {
	t.Helper()
	var ue *UpstreamError
	if !errors.As(err, &ue) {
		t.Fatalf("not an UpstreamError: %v", err)
	}
	if strings.Contains(ue.Hint, "127.0.0.1") || strings.Contains(ue.Hint, tok) {
		t.Errorf("hint leaks internals: %s", ue.Hint)
	}
	return ue.Kind
}

func TestUpstreamErrorKinds(t *testing.T) {
	ctx := context.Background()
	sec := Secrets{"token": tok}
	req := Request{Method: "GET", Path: "/x"}

	l, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := l.Addr().String()
	l.Close()
	if _, err := newP().Do(ctx, svcFor("http://"+addr), sec, req); kindOf(t, err) != "connection_refused" {
		t.Errorf("refused: %v", err)
	}

	slow := serve(t, func(w http.ResponseWriter, r *http.Request) { time.Sleep(3 * time.Second) })
	svc := svcFor(slow.URL)
	svc.TimeoutS = 1
	if _, err := newP().Do(ctx, svc, sec, req); kindOf(t, err) != "timeout" {
		t.Errorf("timeout: %v", err)
	}

	if _, err := New().Do(ctx, svcFor(slow.URL), sec, req); kindOf(t, err) != "blocked_address" {
		t.Errorf("blocked: %v", err)
	}

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	if _, err := newP().Do(ctx, svcFor(tlsSrv.URL), sec, req); kindOf(t, err) != "tls" {
		t.Errorf("tls: %v", err)
	}

	if _, err := newP().Do(ctx, svcFor("http://sparekey-test.invalid"), sec, req); err == nil {
		t.Error("dns: no error")
	} else if k := kindOf(t, err); k != "dns" {
		t.Logf("dns case gave %q here (resolver dependent)", k)
	}

	cut := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1000")
		w.Write([]byte(`{"partial":`))
		hj, _ := w.(http.Hijacker)
		c, _, _ := hj.Hijack()
		c.Close()
	})
	if _, err := newP().Do(ctx, svcFor(cut.URL), sec, req); kindOf(t, err) != "truncated_upstream" {
		t.Errorf("cut body: %v", err)
	}
}

func TestAddressGuard(t *testing.T) {
	p := New()
	blocked := []string{"169.254.169.254", "fd00:ec2::254", "100.100.100.200", "168.63.129.16", "64:ff9b::a9fe:a9fe",
		"64:ff9b::7f00:1", "::169.254.169.254", "2002:a9fe:a9fe::1", "::ffff:169.254.169.254", "127.0.0.1", "::1", "fe80::1"}
	for _, a := range blocked {
		if err := p.ipAllowed(net.ParseIP(a), true); err == nil {
			t.Errorf("%s allowed", a)
		}
	}
	private := []string{"10.0.0.1", "192.168.1.5", "fec0::1", "fd12::1", "64:ff9b::a00:1", "100.64.0.1"}
	for _, a := range private {
		if err := p.ipAllowed(net.ParseIP(a), false); err == nil {
			t.Errorf("%s allowed without allow_private", a)
		}
		if err := p.ipAllowed(net.ParseIP(a), true); err != nil {
			t.Errorf("%s blocked with allow_private: %v", a, err)
		}
	}
	if err := p.ipAllowed(net.ParseIP("93.184.216.34"), false); err != nil {
		t.Errorf("public address blocked: %v", err)
	}
}

// A secret under minSecretLen is not redacted alone (it would wipe ordinary
// words), but it is next to its auth label, where echoes carry it.
func TestRedactShortSecretWithLabel(t *testing.T) {
	for _, c := range []struct {
		svc  *store.Service
		in   string
		gone bool
	}{
		{&store.Service{AuthType: "bearer"}, `{"headers":{"authorization":"Bearer ab12"}}`, true},
		{&store.Service{AuthType: "query", AuthName: "api_key"}, `{"next":"https://x/items?page=2&api_key=ab12"}`, true},
		{&store.Service{AuthType: "query", AuthName: "api_key"}, `next: https://x/items?api%5Fkey=ab%31%32`, true},
		{&store.Service{AuthType: "header", AuthName: "X-Api-Key"}, `{"x-api-key": "ab12"}`, true},
		{&store.Service{AuthType: "header", AuthName: "X-Api-Key"}, "X-Api-Key: ab12", true},
		{&store.Service{AuthType: "session", Login: &store.Login{SendAs: "cookie", SendName: "sid"}}, "cookie: sid=ab12", true},
		// The bare value stays: redacting "ab12" everywhere would mangle text.
		{&store.Service{AuthType: "bearer"}, `{"code":"ab12"}`, false},
	} {
		got, _ := NewRedactor(c.svc, Secrets{"token": "ab12"}).Apply(c.in)
		if gone := !strings.Contains(got, "ab12") && !strings.Contains(got, "ab%31%32"); gone != c.gone {
			t.Errorf("%s %q -> %q", c.svc.AuthType, c.in, got)
		}
	}
}
