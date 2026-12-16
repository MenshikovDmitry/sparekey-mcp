package proxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBinaryUsesFileCap(t *testing.T) {
	big := bytes.Repeat([]byte{0, 0xff}, 3<<20) // 6 MB, over MaxRespKB
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "model/stl")
		w.Header().Set("Content-Disposition", `attachment; filename="../../etc/cube.stl"`)
		w.Write(big)
	})
	p := newP()
	resp, err := p.Do(context.Background(), svcFor(srv.URL), Secrets{"token": tok}, Request{Method: "GET", Path: "/x"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Truncated || !bytes.Equal(resp.Raw, big) || resp.Filename != "cube.stl" {
		t.Fatalf("truncated=%v len=%d name=%q", resp.Truncated, len(resp.Raw), resp.Filename)
	}
	p.MaxFileBytes = 1 << 20
	resp, err = p.Do(context.Background(), svcFor(srv.URL), Secrets{"token": tok}, Request{Method: "GET", Path: "/x"})
	if err != nil || !resp.Truncated || len(resp.Raw) != 1<<20 {
		t.Fatalf("over the file cap: err=%v truncated=%v", err, resp != nil && resp.Truncated)
	}
}

func TestTextStaysCapped(t *testing.T) {
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		io.WriteString(w, strings.Repeat("plain text line\n", 1<<17)) // 2 MB of text
	})
	resp, err := newP().Do(context.Background(), svcFor(srv.URL), nil, Request{Method: "GET", Path: "/x"})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Raw != nil || !resp.Truncated || len(resp.Body) != 1024*1024 {
		t.Fatalf("octet-stream text: raw=%d truncated=%v body=%d", len(resp.Raw), resp.Truncated, len(resp.Body))
	}
}

func TestLargeRequestBody(t *testing.T) {
	var got int
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = len(b)
	})
	p := newP()
	body := bytes.Repeat([]byte{1}, 3<<20)
	if _, err := p.Do(context.Background(), svcFor(srv.URL), nil, Request{Method: "POST", Path: "/x", Body: body}); err == nil {
		t.Fatal("3 MB plain body allowed")
	}
	if _, err := p.Do(context.Background(), svcFor(srv.URL), nil, Request{Method: "POST", Path: "/x", Body: body, Large: true}); err != nil || got != len(body) {
		t.Fatalf("file body: err=%v got=%d", err, got)
	}
	p.MaxFileBytes = 1 << 20
	var re *RequestError
	if _, err := p.Do(context.Background(), svcFor(srv.URL), nil, Request{Method: "POST", Path: "/x", Body: body, Large: true}); !errors.As(err, &re) || re.Kind != "too_large" {
		t.Fatalf("over the file cap: %v", err)
	}
}

func TestMultipartOverrideRefused(t *testing.T) {
	body, ct, err := Multipart([]Part{{Name: "_method", Value: "DELETE"}, {Name: "f", File: &File{Data: []byte{0}, Name: "a.bin"}}})
	if err != nil {
		t.Fatal(err)
	}
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {})
	if _, err := newP().Do(context.Background(), svcFor(srv.URL), nil, Request{Method: "POST", Path: "/x", Body: body, Large: true, Headers: map[string]string{"Content-Type": ct}}); !errors.Is(err, errOverride) {
		t.Fatalf("multipart _method not refused: %v", err)
	}
}

func TestMultipartBuild(t *testing.T) {
	body, ct, err := Multipart([]Part{{Name: "title", Value: "Cube"}, {Name: "file", File: &File{Data: []byte("solid"), Type: "model/stl", Name: `we"ird.stl`}}})
	if err != nil {
		t.Fatal(err)
	}
	_, params, _ := mime.ParseMediaType(ct)
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	f, err := mr.ReadForm(1 << 20)
	if err != nil {
		t.Fatal(err)
	}
	if f.Value["title"][0] != "Cube" || len(f.File["file"]) != 1 || f.File["file"][0].Header.Get("Content-Type") != "model/stl" {
		t.Fatalf("form: %+v", f)
	}
}

func TestMultipartOddNames(t *testing.T) {
	body, ct, err := Multipart([]Part{{Name: "file", File: &File{Data: []byte("x"), Name: "модель Ω.stl"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, params, _ := mime.ParseMediaType(ct)
	p, err := multipart.NewReader(bytes.NewReader(body), params["boundary"]).NextPart()
	if err != nil || p.FormName() != "file" || p.FileName() == "" {
		t.Fatalf("non-ASCII file name: %v %q %q", err, p.FormName(), p.FileName())
	}
}

func TestFileName(t *testing.T) {
	for in, want := range map[[2]string]string{
		{`attachment; filename="a b.stl"`, ""}:       "a b.stl",
		{`attachment; filename="..\\..\\x.zip"`, ""}: "x.zip",
		{`attachment; filename=".."`, "/d/"}:         "d",
		{"", "/files/model.3mf"}:                     "model.3mf",
		{"", "/"}:                                    "",
		{"attachment; filename=\"a\x01b\"", ""}:      "ab",
	} {
		if got := fileName(in[0], in[1]); got != want {
			t.Errorf("fileName(%q,%q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestFetchFile(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/go":
			http.Redirect(w, r, "/files/part.stl", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://"+r.Host+"/files/part.stl", http.StatusFound)
		case "/files/part.stl":
			if r.Header.Get("Authorization") != "" {
				t.Error("fetch sent a credential")
			}
			w.Header().Set("Content-Type", "model/stl")
			w.Write([]byte("solid part"))
		case "/fake.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write([]byte("<html><script>x()</script></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	p := newP()
	p.fetchRoots = pool
	ctx := context.Background()

	// Public only by default: the test server is on loopback, which
	// AllowLoopback permits, so check the private guard separately below.
	f, err := p.FetchFile(ctx, srv.URL+"/go")
	if err != nil || string(f.Data) != "solid part" || f.Type != "model/stl" || f.Name != "part.stl" {
		t.Fatalf("fetch: %+v %v", f, err)
	}
	if _, err := p.FetchFile(ctx, srv.URL+"/plain"); err == nil {
		t.Fatal("redirect to http followed")
	}
	if _, err := p.FetchFile(ctx, strings.Replace(srv.URL, "https", "http", 1)+"/files/part.stl"); err == nil {
		t.Fatal("http URL fetched")
	}
	if _, err := p.FetchFile(ctx, srv.URL+"/nope"); err == nil {
		t.Fatal("404 accepted")
	}
	var ce *RequestError
	if _, err := p.FetchFile(ctx, srv.URL+"/fake.png"); !errors.As(err, &ce) || ce.Kind != "content_mismatch" {
		t.Fatalf("html served as png: %v", err)
	}
	// Counted against the memory budget, and refused when it is full.
	m := &testMem{limit: 1 << 30, slots: 1}
	p.Mem = m
	if _, err := p.FetchFile(ctx, srv.URL+"/go"); err != nil || m.begins != 1 || m.held != 0 || m.active != 0 {
		t.Fatalf("budget: %v begins=%d held=%d active=%d", err, m.begins, m.held, m.active)
	}
	m.slots = 0
	if _, err := p.FetchFile(ctx, srv.URL+"/go"); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy budget: %v", err)
	}
	p.Mem = nil
	p.MaxFileBytes = 4
	if _, err := p.FetchFile(ctx, srv.URL+"/go"); err == nil {
		t.Fatal("over the cap accepted")
	}
	p.MaxFileBytes = 1 << 20
	p.AllowLoopback = false
	var re *RequestError
	if _, err := p.FetchFile(ctx, srv.URL+"/go"); !errors.As(err, &re) || re.Kind != "refused" {
		t.Fatalf("loopback fetched: %v", err)
	}
	p.FetchMode = "off"
	if _, err := p.FetchFile(ctx, srv.URL+"/go"); !errors.Is(err, ErrFetchOff) {
		t.Fatalf("fetch while off: %v", err)
	}
}

// The agent chooses a file URL, so a failed fetch must not reveal whether a
// host answered, what status it gave, or whether a port was open: that would
// be an SSRF scanner and status oracle. Every non-200 and every network
// failure gives the same message; only the address guard (which fires on the
// URL itself, before any connection) is named.
func TestFetchFileNoOracle(t *testing.T) {
	var status int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
	}))
	defer srv.Close()
	p := newP()
	p.fetchRoots = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	ctx := context.Background()

	var re *RequestError
	msg := func(code int) string {
		status = code
		_, err := p.FetchFile(ctx, srv.URL+"/x")
		if !errors.As(err, &re) {
			t.Fatalf("HTTP %d: want RequestError, got %v", code, err)
		}
		return re.Hint
	}
	want := msg(401)
	for _, code := range []int{403, 404, 500, 302} {
		if got := msg(code); got != want {
			t.Fatalf("HTTP %d leaks a distinct message: %q vs %q", code, got, want)
		}
	}
	for _, s := range []string{"40", "41", "42", "43", "44", "45", "50", "HTTP", "status", "401", "404", "500"} {
		if strings.Contains(want, s) {
			t.Fatalf("non-200 message leaks the status: %q", want)
		}
	}
	// A connection failure (nothing listening) gives the same message, so an
	// agent can't tell a closed port from an HTTP error.
	srv.Close()
	_, err := p.FetchFile(ctx, srv.URL+"/x")
	if !errors.As(err, &re) {
		t.Fatalf("connection failure: want RequestError, got %v", err)
	}
	if re.Hint != want {
		t.Fatalf("closed port distinguishable from HTTP error: %q vs %q", re.Hint, want)
	}
	for _, s := range []string{"refused", "connection", "dns", "reset", "unreachable", "timeout", "network"} {
		if strings.Contains(re.Hint, s) {
			t.Fatalf("network failure message leaks the cause: %q", re.Hint)
		}
	}
	// The address guard is still named: it reveals nothing about a reachable
	// host, and tells the user to fix the service's settings.
	p.AllowLoopback = false
	p.FetchMode = "private"
	if _, err := p.FetchFile(ctx, "https://127.0.0.1:1/x"); !errors.As(err, &re) || re.Kind != "refused" {
		t.Fatalf("blocked address: %v", err)
	}
}

func TestFetchPrivateBlocked(t *testing.T) {
	p := newP()
	for _, ip := range []string{"10.0.0.1", "192.168.1.1", "169.254.169.254"} {
		var re *RequestError
		ctx, cancel := context.WithTimeout(context.Background(), 3e9)
		_, err := p.FetchFile(ctx, "https://"+ip+"/x")
		cancel()
		if !errors.As(err, &re) || re.Kind != "refused" {
			t.Errorf("%s: %v", ip, err)
		}
	}
}

// tus uploads need their own headers both ways; anything else the agent
// sends that is not allowed is reported back, never sent.
func TestTusHeadersAndDropped(t *testing.T) {
	var got http.Header
	srv := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Upload-Offset", "684")
		w.Header().Set("Location", "/upload/abc")
		w.WriteHeader(204)
	})
	hdr := map[string]string{"Tus-Resumable": "1.0.0", "Upload-Offset": "0", "Content-Type": "application/offset+octet-stream",
		"X-Custom": "1", "Cookie": "a=b", "Content-Length": "3"}
	resp, err := newP().Do(context.Background(), svcFor(srv.URL), nil, Request{Method: "PATCH", Path: "/upload/abc", Body: []byte{1, 2, 3}, Large: true, Headers: hdr})
	if err != nil {
		t.Fatal(err)
	}
	if got.Get("Tus-Resumable") != "1.0.0" || got.Get("Upload-Offset") != "0" || got.Get("Cookie") != "" || got.Get("X-Custom") != "" {
		t.Fatalf("sent headers: %v", got)
	}
	if resp.Headers["Upload-Offset"] != "684" {
		t.Fatalf("Upload-Offset not passed back: %v", resp.Headers)
	}
	if strings.Join(resp.Dropped, ",") != "Cookie,X-Custom" {
		t.Fatalf("dropped = %v", resp.Dropped)
	}
}

// PublicClient (used for OAuth client metadata) never reaches this machine
// or the LAN, and follows no redirects.
func TestPublicClientRefusesPrivate(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("secret")) }))
	defer ts.Close()
	p := New()
	p.AllowLoopback = false
	for _, u := range []string{ts.URL, "http://10.0.0.1:9/x", "http://169.254.169.254/latest/meta-data", "http://[::1]:9/"} {
		if resp, err := p.PublicClient(2 * time.Second).Get(u); err == nil {
			resp.Body.Close()
			t.Errorf("%s: reached", u)
		}
	}
}
