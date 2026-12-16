package mcpsrv

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/store"
)

func TestFileStoreBudget(t *testing.T) {
	oldB, oldT := FileStoreBytes, MaxTransfers
	t.Cleanup(func() { FileStoreBytes, MaxTransfers = oldB, oldT })
	FileStoreBytes, MaxTransfers = 10, 1
	s := &fileStore{m: map[string]*fileEntry{}}
	if _, err := s.put(&fileEntry{keyID: "k", file: &proxy.File{Data: []byte("123456")}}); err != nil {
		t.Fatal(err)
	}
	// A transfer makes room by dropping the oldest kept file.
	if err := s.Reserve(6); err != nil || len(s.m) != 0 || s.inflight != 6 {
		t.Fatalf("reserve: %v kept=%d inflight=%d", err, len(s.m), s.inflight)
	}
	// Transfers in progress are never dropped: a second one waits.
	if err := s.Reserve(6); !errors.Is(err, proxy.ErrBusy) {
		t.Fatalf("over budget: %v", err)
	}
	if _, err := s.put(&fileEntry{keyID: "k", file: &proxy.File{Data: []byte("123456")}}); !errors.Is(err, proxy.ErrBusy) {
		t.Fatalf("put while full: %v", err)
	}
	s.Release(6)
	if s.inflight != 0 {
		t.Fatal("release")
	}
	done, err := s.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Begin(); !errors.Is(err, proxy.ErrBusy) {
		t.Fatalf("second transfer: %v", err)
	}
	done()
	done()
	if s.active != 0 {
		t.Fatalf("active after done twice: %d", s.active)
	}
}

func TestFileURLsPerService(t *testing.T) {
	e, svc, g := fileRig(t)
	ctx := context.Background()
	e.P.FetchMode = "private" // the test server is http on loopback
	src := svc.BaseURL + "/files/7"
	fetches := func() int {
		a, _ := e.S.AuditList("", "(file url)", "", 100)
		return len(a)
	}
	// Off by default.
	r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: src})
	if !r.IsError || !strings.Contains(resultText(r), "service does not take files from URLs") || fetches() != 0 {
		t.Fatalf("file URL with the service setting off: %s (fetches %d)", resultText(r), fetches())
	}
	svc.FileURLs = true
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: src})
	if r.IsError || string(g.body) != "\x00\x01\x02\x03solid" || fetches() != 1 {
		t.Fatalf("file URL allowed: %s", resultText(r))
	}
	// A call the rules deny fetches nothing.
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/elsewhere", BodyFile: src})
	if !r.IsError || !strings.Contains(resultText(r), "denied") || fetches() != 1 {
		t.Fatalf("denied call: %s (fetches %d)", resultText(r), fetches())
	}
	// The env switch still wins.
	e.P.FetchMode = "off"
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: src}); !r.IsError || fetches() != 1 {
		t.Fatalf("fetch while off: %s", resultText(r))
	}
	e.P.FetchMode = "private"
	// Allowed types.
	svc.FileTypes = "image/*"
	e.S.SaveService(svc)
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", FormFiles: map[string]string{"f": src}})
	if !r.IsError || !strings.Contains(resultText(r), "file_type") || !strings.Contains(resultText(r), "model/stl") {
		t.Fatalf("type not on the list: %s", resultText(r))
	}
	id := fileID.FindString(resultText(httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/img.png"})))
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", FormFiles: map[string]string{"f": id}}); r.IsError {
		t.Fatalf("type on the list: %s", resultText(r))
	}
	// The sent Content-Type must not contradict the bytes.
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id, Headers: map[string]string{"Content-Type": "application/pdf"}})
	if !r.IsError || !strings.Contains(resultText(r), "content_mismatch") {
		t.Fatalf("png sent as pdf: %s", resultText(r))
	}
	files.mu.Lock()
	inflight := files.inflight
	files.mu.Unlock()
	if inflight != 0 {
		t.Fatalf("memory still reserved after the calls: %d", inflight)
	}
	// search shows the service's file settings.
	res, err := search(ctx, e, searchIn{Service: "api"})
	if err != nil {
		t.Fatal(err)
	}
	if txt := resultText(text(res)); !strings.Contains(txt, "file URLs allowed") || !strings.Contains(txt, "image/*") {
		t.Fatalf("search: %s", txt)
	}
}

func TestUploadAuditAndChecks(t *testing.T) {
	e, _, _ := fileRig(t)
	srv := httptest.NewServer(UploadHandler(e))
	defer srv.Close()
	newURL := func() string {
		return regexp.MustCompile(`http://\S+/upload/u_[A-Za-z0-9_-]+/`).FindString(resultText(uploadURL(e, reqFor("k1"), Options{UploadBase: srv.URL})))
	}
	put := func(u, ct string, body []byte) *http.Response {
		req, _ := http.NewRequest("PUT", u, bytes.NewReader(body))
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}
	audit := func() []store.Audit {
		a, _ := e.S.AuditList("", "(upload)", "", 100)
		return a
	}
	u := newURL()
	resp := put(u+"cube.stl", "", []byte("solid cube"))
	if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" || resp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("upload: %d %v", resp.StatusCode, resp.Header)
	}
	a := audit()
	tok := strings.TrimSuffix(u[strings.Index(u, "/upload/")+8:], "/")
	if len(a) != 1 || a[0].Decision != "allow" || a[0].Agent != "k1" || a[0].Method != "PUT" || a[0].Path != "/upload/cube.stl" || a[0].RespBytes != 10 ||
		strings.Contains(a[0].Path+a[0].Query+a[0].Error, tok) {
		t.Fatalf("audit row: %+v", a)
	}
	// An executable dressed as an image is refused, and audited.
	if resp := put(newURL()+"photo.png", "", []byte("MZ\x90\x00\x03\x00\x00\x00")); resp.StatusCode != 415 {
		t.Fatalf("exe as png: %d", resp.StatusCode)
	}
	if a := audit(); len(a) != 2 || a[0].Decision != "error" || a[0].Status != 415 || !strings.Contains(a[0].Error, "image/png") {
		t.Fatalf("refused upload audit: %+v", a[0])
	}
	// Busy: no transfer slot free.
	old := MaxTransfers
	MaxTransfers = 0
	resp = put(newURL()+"x.stl", "", []byte("solid x"))
	MaxTransfers = old
	if resp.StatusCode != 503 || audit()[0].Status != 503 {
		t.Fatalf("busy upload: %d", resp.StatusCode)
	}
	// A made-up token can't be attributed and writes nothing.
	put(srv.URL+"/upload/u_madeup/x", "", []byte("x"))
	if len(audit()) != 3 {
		t.Fatal("unknown token audited")
	}
}
