package mcpsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

type got struct {
	ct    string
	body  []byte
	form  map[string]string
	files map[string]string // field -> filename:type:len
}

func fileRig(t *testing.T) (*core.Engine, *store.Service, *got) {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("ab", 32)))
	e, err := core.New(s, kek)
	if err != nil {
		t.Fatal(err)
	}
	e.P.AllowLoopback = true
	var pngBuf bytes.Buffer
	png.Encode(&pngBuf, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	g := &got{}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/img.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBuf.Bytes())
		case "/files/7":
			w.Header().Set("Content-Type", "model/stl")
			w.Header().Set("Content-Disposition", `attachment; filename="cube.stl"`)
			w.Write([]byte{0, 1, 2, 3, 's', 'o', 'l', 'i', 'd'})
		case "/err.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(500)
			w.Write([]byte("<html><head><title>Something broke (500)</title><style>" + strings.Repeat("body{margin:0}", 100) + "</style></head></html>"))
		case "/page.html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte("<!doctype html><html><head><title>Manyfold</title></head><body>app</body></html>"))
		case "/rows":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"total":4,"data":[{"id":1,"status":"ok","size":"5.500","tags":["a"]},{"id":2,"status":"FAULT","size":"12.000","tags":["b","hot"]},{"id":3,"status":"fault","size":"3.000"},{"id":4,"status":"ok","size":"40.000","tags":["hot"]}]}`))
		case "/created":
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Location", "/things/1")
			w.WriteHeader(201)
		case "/empty":
			// Empty JSON reply with the status the client asks for.
			w.Header().Set("Content-Type", "application/json")
			code := 200
			if c := r.URL.Query().Get("code"); c != "" {
				code = atoi(c)
			}
			w.WriteHeader(code)
		case "/missing.bin":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(404)
			w.Write([]byte{0, 0, 0})
		case "/upload":
			g.ct = r.Header.Get("Content-Type")
			g.form, g.files = map[string]string{}, map[string]string{}
			if strings.HasPrefix(g.ct, "multipart/") {
				r.ParseMultipartForm(1 << 20)
				for k, v := range r.MultipartForm.Value {
					g.form[k] = v[0]
				}
				for k, v := range r.MultipartForm.File {
					g.files[k] = v[0].Filename + ":" + v[0].Header.Get("Content-Type") + ":" + itoa(int(v[0].Size))
				}
			} else {
				g.body, _ = io.ReadAll(r.Body)
			}
			w.Write([]byte(`{"ok":true}`))
		}
	}))
	t.Cleanup(up.Close)
	svc := &store.Service{Name: "api", BaseURL: up.URL, AuthType: "none", AllowHTTP: true, AllowPrivate: true, MaxRespKB: 64, TimeoutS: 5}
	if err := s.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceRules(context.Background(), svc.ID, []rules.Rule{{Method: "GET", Pattern: "/*", Effect: rules.Allow}, {Method: "GET", Pattern: "/files/*", Effect: rules.Allow}, {Method: "POST", Pattern: "/upload", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	return e, svc, g
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }
func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func reqFor(key string) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Extra: &mcp.RequestExtra{TokenInfo: &auth.TokenInfo{UserID: key, Extra: map[string]any{"key_id": key}}}}
}

var fileID = regexp.MustCompile(`f_[0-9a-f]{24}`)

func TestBinaryAnswers(t *testing.T) {
	e, _, _ := fileRig(t)
	ctx := context.Background()
	r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/img.png"})
	if r.IsError || len(r.Content) != 2 {
		t.Fatalf("image: %+v", r.Content)
	}
	if img, ok := r.Content[1].(*mcp.ImageContent); !ok || img.MIMEType != "image/png" || len(img.Data) == 0 {
		t.Fatalf("image content: %+v", r.Content[1])
	}
	if !fileID.MatchString(resultText(r)) {
		t.Fatalf("image has no file id: %s", resultText(r))
	}
	MaxImageBytes = 10
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/img.png"})
	MaxImageBytes = 1 << 20
	if len(r.Content) != 1 {
		t.Fatal("image over MaxImageBytes shown inline")
	}

	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/files/7"})
	txt := resultText(r)
	if r.IsError || len(r.Content) != 1 || !strings.Contains(txt, "cube.stl") || !strings.Contains(txt, "model/stl") || strings.Contains(txt, "solid") {
		t.Fatalf("file: %s", txt)
	}

	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/missing.bin"})
	if !r.IsError || fileID.MatchString(resultText(r)) || !strings.Contains(resultText(r), "binary") {
		t.Fatalf("binary error body: %s", resultText(r))
	}
}

func TestFileAsBody(t *testing.T) {
	e, svc, g := fileRig(t)
	ctx := context.Background()
	id := fileID.FindString(resultText(httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/files/7"})))

	r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id})
	if r.IsError || g.ct != "model/stl" || string(g.body) != "\x00\x01\x02\x03solid" {
		t.Fatalf("body_file: %s ct=%q body=%q", resultText(r), g.ct, g.body)
	}
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", Form: map[string]string{"name": "Cube"}, FormFiles: map[string]string{"file": id, "file2": id},
		Headers: map[string]string{"Content-Type": "application/json"}})
	if r.IsError || g.form["name"] != "Cube" || g.files["file"] != "cube.stl:model/stl:9" || g.files["file2"] != "cube.stl:model/stl:9" {
		t.Fatalf("form_files: %s form=%v files=%v", resultText(r), g.form, g.files)
	}
	// Bound to the key that made it.
	if r := httpRequest(ctx, e, reqFor("k2"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id}); !r.IsError || !strings.Contains(resultText(r), "unknown_file") {
		t.Fatalf("other key used the file: %s", resultText(r))
	}
	// Body and body_file together.
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id, Body: "x"}); !r.IsError {
		t.Fatal("body and body_file both accepted")
	}
	// Not a file id or URL.
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: "/etc/passwd"}); !r.IsError {
		t.Fatal("local path accepted as a file")
	}
	// The rules change: the file can no longer be used.
	if err := e.S.ReplaceRules(ctx, svc.ID, []rules.Rule{{Method: "POST", Pattern: "/upload", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id}); !r.IsError || !strings.Contains(resultText(r), "no longer allow") {
		t.Fatalf("file from a call the rules now deny: %s", resultText(r))
	}
}

func TestUploadURL(t *testing.T) {
	e, _, g := fileRig(t)
	ctx := context.Background()
	if r := uploadURL(e, reqFor("k1"), Options{}); !r.IsError || !strings.Contains(resultText(r), "not_configured") {
		t.Fatalf("no base: %s", resultText(r))
	}
	srv := httptest.NewServer(UploadHandler(e))
	defer srv.Close()
	r := uploadURL(e, reqFor("k1"), Options{UploadBase: srv.URL})
	u := regexp.MustCompile(`http://\S+/upload/u_[A-Za-z0-9_-]+/`).FindString(resultText(r))
	if u == "" {
		t.Fatalf("no url: %s", resultText(r))
	}
	put := func(u string, body []byte) (int, map[string]any) {
		req, _ := http.NewRequest("PUT", u, bytes.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		return resp.StatusCode, m
	}
	code, m := put(u+"part.stl", []byte("solid part"))
	id, _ := m["file"].(string)
	if code != 200 || !fileID.MatchString(id) || m["name"] != "part.stl" {
		t.Fatalf("upload: %d %v", code, m)
	}
	if code, m := put(u+"again.stl", []byte("solid again")); code != 200 || m["file"] == id {
		t.Fatalf("second file on the same URL: %d %v", code, m)
	}
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id}); r.IsError || string(g.body) != "solid part" {
		t.Fatalf("uploaded file as body: %s %q", resultText(r), g.body)
	}
	if r := httpRequest(ctx, e, reqFor("k2"), httpIn{Service: "api", Method: "POST", Path: "/upload", BodyFile: id}); !r.IsError {
		t.Fatal("other key used an uploaded file")
	}
	// Over the file limit.
	e.P.MaxFileBytes = 4
	u = regexp.MustCompile(`http://\S+/upload/u_[A-Za-z0-9_-]+/`).FindString(resultText(uploadURL(e, reqFor("k1"), Options{UploadBase: srv.URL})))
	if code, _ := put(u+"big.bin", []byte("0123456789")); code != 413 {
		t.Fatalf("over the cap: %d", code)
	}
	if code, _ := put(srv.URL+"/upload/u_madeup/x", []byte("x")); code != 404 {
		t.Fatalf("made-up token: %d", code)
	}
}

func TestHTMLErrorAndCreated(t *testing.T) {
	e, svc, _ := fileRig(t)
	ctx := context.Background()
	r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/err.html"})
	txt := resultText(r)
	if !r.IsError || !strings.Contains(txt, "Something broke (500)") || strings.Contains(txt, "margin") || !strings.Contains(txt, "handle=") {
		t.Fatalf("html error page: %s", txt)
	}
	h := regexp.MustCompile(`r_[0-9a-f]+`).FindString(txt)
	if r := httpRequest(ctx, e, reqFor("k1"), httpIn{Handle: h}); !strings.Contains(resultText(r), "margin") {
		t.Fatalf("handle read of the page: %s", resultText(r))
	}
	if err := e.S.ReplaceRules(ctx, svc.ID, []rules.Rule{{Method: "GET", Pattern: "/*", Effect: rules.Allow}, {Method: "POST", Pattern: "/created", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	r = httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "POST", Path: "/created", Body: "{}"})
	if txt := resultText(r); r.IsError || strings.Contains(txt, "empty_body") || !strings.Contains(txt, "/things/1") {
		t.Fatalf("201 with Location: %s", txt)
	}
}

// A 200 web page where data was expected gets a warning; asking for HTML
// (by the agent or the service default) does not.
func TestHTMLOKWarns(t *testing.T) {
	e, svc, _ := fileRig(t)
	ctx := context.Background()
	call := func(h map[string]string) string {
		t.Helper()
		r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/page.html", Headers: h})
		if r.IsError {
			t.Fatalf("error: %s", resultText(r))
		}
		return resultText(r)
	}
	if txt := call(nil); !strings.Contains(txt, "warning: The API sent a web page (HTML), not data") {
		t.Fatalf("no warning: %s", txt)
	}
	if txt := call(map[string]string{"Accept": "application/json"}); !strings.Contains(txt, "warning:") {
		t.Fatalf("no warning with Accept json: %s", txt)
	}
	if txt := call(map[string]string{"accept": "text/html"}); strings.Contains(txt, "warning:") {
		t.Fatalf("warning though the agent asked for HTML: %s", txt)
	}
	svc.DefaultHeaders = []string{"Accept: text/html"}
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if txt := call(nil); strings.Contains(txt, "warning:") {
		t.Fatalf("warning though the service asks for HTML: %s", txt)
	}
	if txt := resultText(httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: "GET", Path: "/created"})); strings.Contains(txt, "warning:") {
		t.Fatalf("warning on JSON: %s", txt)
	}
}

// One URL takes a batch: several files in one multipart request, then more
// requests until the URL's files run out.
func TestUploadBatch(t *testing.T) {
	e, _, _ := fileRig(t)
	srv := httptest.NewServer(UploadHandler(e))
	defer srv.Close()
	old := uploadUses
	uploadUses = 3
	defer func() { uploadUses = old }()
	u := regexp.MustCompile(`http://\S+/upload/u_[A-Za-z0-9_-]+/`).FindString(resultText(uploadURL(e, reqFor("k1"), Options{UploadBase: srv.URL})))
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("note", "ignored")
	for _, n := range []string{"a.stl", "b.stl"} {
		fw, _ := mw.CreateFormFile("f", n)
		fw.Write([]byte("solid " + n))
	}
	mw.Close()
	resp, err := http.Post(u, mw.FormDataContentType(), &buf)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Files []map[string]any `json:"files"`
		Left  int              `json:"uses_left"`
	}
	json.NewDecoder(resp.Body).Decode(&m)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(m.Files) != 2 || m.Left != 1 || m.Files[1]["name"] != "b.stl" || !fileID.MatchString(m.Files[0]["file"].(string)) {
		t.Fatalf("multipart batch: %d %+v", resp.StatusCode, m)
	}
	if ent := files.get(m.Files[0]["file"].(string), "k1"); ent == nil || string(ent.file.Data) != "solid a.stl" {
		t.Fatal("first file not kept for the key")
	}
	put := func(name string) int {
		req, _ := http.NewRequest("PUT", u+name, strings.NewReader("solid "+name))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if code := put("c.stl"); code != 200 {
		t.Fatalf("last file: %d", code)
	}
	if code := put("d.stl"); code != 404 {
		t.Fatalf("URL used up but took another file: %d", code)
	}
	// A multipart body with more files than the URL has left stores what fits.
	u = regexp.MustCompile(`http://\S+/upload/u_[A-Za-z0-9_-]+/`).FindString(resultText(uploadURL(e, reqFor("k1"), Options{UploadBase: srv.URL})))
	buf.Reset()
	mw = multipart.NewWriter(&buf)
	for _, n := range []string{"1.stl", "2.stl", "3.stl", "4.stl"} {
		fw, _ := mw.CreateFormFile("f", n)
		fw.Write([]byte("solid " + n))
	}
	mw.Close()
	resp, _ = http.Post(u, mw.FormDataContentType(), &buf)
	var m2 map[string]any
	json.NewDecoder(resp.Body).Decode(&m2)
	resp.Body.Close()
	if fs, _ := m2["files"].([]any); resp.StatusCode != 404 || len(fs) != 3 || m2["failed"] != "4.stl" {
		t.Fatalf("over the URL's files: %d %v", resp.StatusCode, m2)
	}
}

// An empty body after a write is success (201, 202, 204, and 200 too);
// only a read that should carry data is flagged.
func TestEmptyReplies(t *testing.T) {
	e, svc, _ := fileRig(t)
	ctx := context.Background()
	if err := e.S.ReplaceRules(ctx, svc.ID, []rules.Rule{{Method: "*", Pattern: "/empty", Effect: rules.Allow}}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		method string
		code   string
		flag   bool
	}{
		{"POST", "201", false}, {"POST", "202", false}, {"DELETE", "204", false},
		{"PUT", "200", false}, {"PATCH", "200", false},
		{"GET", "204", false}, {"GET", "200", true},
	} {
		r := httpRequest(ctx, e, reqFor("k1"), httpIn{Service: "api", Method: c.method, Path: "/empty", Query: map[string]any{"code": c.code}})
		txt := resultText(r)
		if r.IsError || strings.Contains(txt, "empty_body") != c.flag {
			t.Errorf("%s %s: flagged=%v want %v: %s", c.method, c.code, strings.Contains(txt, "empty_body"), c.flag, txt)
		}
	}
}
