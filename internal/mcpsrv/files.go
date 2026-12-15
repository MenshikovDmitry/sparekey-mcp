package mcpsrv

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/proxy"
)

// Files (binary bodies) stay inside sparekey: the agent gets an id and the
// metadata, and can send the file on to an API as a request body. Like
// handles, a file id works only for the agent key that made it, lives in
// memory only, and expires.
var (
	FileTTL        = 30 * time.Minute
	FileStoreBytes = int64(128 << 20) // SPAREKEY_FILE_STORE_MB
	MaxImageBytes  = 1 << 20          // images up to this size are also shown inline (SPAREKEY_MAX_IMAGE_KB)
)

const uploadTTL = 15 * time.Minute

type fileEntry struct {
	keyID string
	file  *proxy.File
	sum   string
	// The call it came from, re-checked against the rules on every use;
	// empty for uploads and URL fetches.
	service, method, path string
	exp                   time.Time
}

type fileStore struct {
	mu    sync.Mutex
	m     map[string]*fileEntry
	order []string
	bytes int64
}

var files = &fileStore{m: map[string]*fileEntry{}}

var errStoreFull = errors.New("file too big for sparekey's file store")

func (s *fileStore) put(e *fileEntry) (string, error) {
	n := int64(len(e.file.Data))
	if n > FileStoreBytes {
		return "", errStoreFull
	}
	b := make([]byte, 12)
	rand.Read(b)
	id := "f_" + hex.EncodeToString(b)
	sum := sha256.Sum256(e.file.Data)
	e.sum = hex.EncodeToString(sum[:])
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	keep := s.order[:0]
	for _, k := range s.order {
		f := s.m[k]
		if f == nil {
			continue
		}
		if now.After(f.exp) || s.bytes+n > FileStoreBytes {
			s.bytes -= int64(len(f.file.Data))
			delete(s.m, k)
			continue
		}
		keep = append(keep, k)
	}
	s.order = keep
	e.exp = now.Add(FileTTL)
	s.m[id] = e
	s.order = append(s.order, id)
	s.bytes += n
	return id, nil
}

func (s *fileStore) get(id, keyID string) *fileEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := s.m[id]
	if f == nil || f.keyID != keyID || time.Now().After(f.exp) {
		return nil
	}
	return f
}

// fileInfo is what the agent sees of a file.
func fileInfo(id string, f *fileEntry) obj {
	o := obj{kv{"id", id}}
	if f.file.Name != "" {
		o = append(o, kv{"name", f.file.Name})
	}
	return append(o, kv{"type", f.file.Type}, kv{"bytes", len(f.file.Data)}, kv{"sha256_prefix", f.sum[:16]})
}

func humanSize(n int) string {
	switch {
	case n >= 10<<20:
		return fmt.Sprintf("%d MB", n>>20)
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 10<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// Upload slots: one-time URLs that an agent with a shell sends a local file
// to. The URL is the only credential, so it is long, single-use and short-lived.
type uploadSlot struct {
	keyID, owner string
	exp          time.Time
}

type uploadStore struct {
	mu sync.Mutex
	m  map[string]*uploadSlot
}

var uploads = &uploadStore{m: map[string]*uploadSlot{}}

const maxSlots = 256

func (s *uploadStore) open(keyID, owner string) (string, error) {
	b := make([]byte, 32)
	rand.Read(b)
	tok := "u_" + base64.RawURLEncoding.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, v := range s.m {
		if now.After(v.exp) {
			delete(s.m, k)
		}
	}
	if len(s.m) >= maxSlots {
		return "", errors.New("too many open upload URLs; use or let some expire first")
	}
	s.m[tok] = &uploadSlot{keyID: keyID, owner: owner, exp: now.Add(uploadTTL)}
	return tok, nil
}

func (s *uploadStore) take(tok string) *uploadSlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[tok]
	delete(s.m, tok)
	if v == nil || time.Now().After(v.exp) {
		return nil
	}
	return v
}

// UploadHandler serves /upload/{token} and /upload/{token}/{name}: the
// request body becomes a file for the key that asked for the URL.
func UploadHandler(e *core.Engine) http.Handler {
	mux := http.NewServeMux()
	h := func(w http.ResponseWriter, r *http.Request) {
		reply := func(code int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(v)
		}
		slot := uploads.take(r.PathValue("token"))
		if slot == nil {
			reply(404, map[string]string{"error": "unknown, used or expired upload URL; ask for a new one with upload_url"})
			return
		}
		max := e.P.MaxFileBytes
		if max <= 0 {
			max = 1 << 20
		}
		// Big files on slow links outlast the listener's read timeout.
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, max))
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				reply(413, map[string]string{"error": fmt.Sprintf("file over the %d MB limit", max>>20)})
				return
			}
			reply(400, map[string]string{"error": "upload broke off; ask for a new URL and try again"})
			return
		}
		if len(data) == 0 {
			reply(400, map[string]string{"error": "empty upload; ask for a new URL and send the file as the request body (curl -T file URL/)"})
			return
		}
		name := r.PathValue("name")
		if name == "" {
			name = r.URL.Query().Get("name")
		}
		f := &proxy.File{Data: data, Name: proxy.CleanName(name), Type: uploadType(r.Header.Get("Content-Type"), name, data)}
		id, err := files.put(&fileEntry{keyID: slot.keyID, file: f})
		if err != nil {
			reply(507, map[string]string{"error": err.Error()})
			return
		}
		out := map[string]any{"file": id, "type": f.Type, "bytes": len(data)}
		if f.Name != "" {
			out["name"] = f.Name
		}
		reply(200, out)
	}
	mux.HandleFunc("POST /upload/{token}", h)
	mux.HandleFunc("PUT /upload/{token}", h)
	mux.HandleFunc("POST /upload/{token}/{name}", h)
	mux.HandleFunc("PUT /upload/{token}/{name}", h)
	return mux
}

// uploadType trusts a declared type unless it is curl's form default.
func uploadType(ct, name string, data []byte) string {
	if mt, _, err := mime.ParseMediaType(ct); err == nil && mt != "application/x-www-form-urlencoded" {
		return mt
	}
	if t := mime.TypeByExtension(path.Ext(name)); t != "" {
		mt, _, _ := mime.ParseMediaType(t)
		return mt
	}
	mt, _, _ := mime.ParseMediaType(http.DetectContentType(data))
	return mt
}

// resolveFile turns a file id or a URL into a file the call may send.
func resolveFile(ctx context.Context, e *core.Engine, req *mcp.CallToolRequest, src string) (*proxy.File, *mcp.CallToolResult) {
	src = strings.TrimSpace(src)
	switch {
	case strings.HasPrefix(src, "f_"):
		f := files.get(src, keyID(req))
		if f == nil {
			return nil, errorResult("unknown_file", "Unknown or expired file id "+src+" (files last 30 minutes and only work for the key that made them). Get the file again.", false)
		}
		if f.service != "" && !e.StillAllowed(ctx, f.service, f.method, f.path) {
			return nil, errorResult("denied", "The rules no longer allow the call file "+src+" came from.", false)
		}
		return f.file, nil
	case strings.HasPrefix(src, "https://"), strings.HasPrefix(src, "http://"):
		f, err := e.FetchFile(ctx, agentName(req), src)
		if errors.Is(err, proxy.ErrFetchOff) {
			return nil, errorResult("refused", "This server does not fetch files from URLs. Use a file id from an API answer or from upload_url.", false)
		}
		if err != nil {
			return nil, callErr(err)
		}
		return f, nil
	}
	return nil, errorResult("bad_request", "A file is a file id (f_...) or an https URL.", false)
}

// fileBody sets the call's body from body_file, or builds a multipart body
// from form and form_files.
func fileBody(ctx context.Context, e *core.Engine, req *mcp.CallToolRequest, in httpIn, ci *core.CallInput) *mcp.CallToolResult {
	multi := len(in.Form) > 0 || len(in.FormFiles) > 0
	if in.Body != nil || (in.BodyFile != "" && multi) {
		return errorResult("bad_request", "Give one of body, body_file, or form/form_files.", false)
	}
	hdr := map[string]string{}
	ctSet := false
	for k, v := range in.Headers {
		if strings.EqualFold(k, "Content-Type") {
			if multi {
				continue // the multipart boundary is ours
			}
			ctSet = true
		}
		hdr[k] = v
	}
	if !multi {
		f, r := resolveFile(ctx, e, req, in.BodyFile)
		if r != nil {
			return r
		}
		if !ctSet {
			hdr["Content-Type"] = cmp.Or(f.Type, "application/octet-stream")
		}
		ci.RawBody, ci.Headers = f.Data, hdr
		return nil
	}
	var parts []proxy.Part
	for _, k := range slices.Sorted(maps.Keys(in.Form)) {
		parts = append(parts, proxy.Part{Name: k, Value: in.Form[k]})
	}
	for _, k := range slices.Sorted(maps.Keys(in.FormFiles)) {
		f, r := resolveFile(ctx, e, req, in.FormFiles[k])
		if r != nil {
			return r
		}
		parts = append(parts, proxy.Part{Name: k, File: f})
	}
	body, ct, err := proxy.Multipart(parts)
	if err != nil {
		return errorResult("bad_request", "Could not build the form body.", false)
	}
	hdr["Content-Type"] = ct
	ci.RawBody, ci.Headers = body, hdr
	return nil
}

// binaryResult answers a call whose body is binary: the file is kept and
// the agent gets its id and metadata; small images are also shown.
func binaryResult(e *core.Engine, kid string, in httpIn, resp *proxy.Response, res obj, errAt int) *mcp.CallToolResult {
	ct, _, err := mime.ParseMediaType(resp.Headers["Content-Type"])
	if err != nil {
		ct, _, _ = mime.ParseMediaType(http.DetectContentType(resp.Raw))
	}
	f := &proxy.File{Data: resp.Raw, Type: ct, Name: resp.Filename}
	if f.Name == "" && path.Ext(in.Path) != "" {
		f.Name = proxy.CleanName(in.Path)
	}
	var blk kv
	var img []byte
	switch {
	case resp.Status >= 400:
		blk = kv{"error", statusError(resp.Status, resp.Headers, nil, "")}
		res = append(res, kv{"body", fmt.Sprintf("binary, %s, %s", ct, humanSize(len(resp.Raw)))})
	case resp.Truncated:
		blk = kv{"problem", errBlock("file_too_large", fmt.Sprintf("The file is over sparekey's %d MB file limit, so it was not kept. Ask the user to raise SPAREKEY_MAX_FILE_MB, or fetch a smaller file.", e.P.MaxFileBytes>>20), false)}
	default:
		ent := &fileEntry{keyID: kid, file: f, service: in.Service, method: in.Method, path: in.Path}
		id, err := files.put(ent)
		if err != nil {
			blk = kv{"problem", errBlock("file_store_full", "The file is too big for sparekey's file store (SPAREKEY_FILE_STORE_MB), so it was not kept.", false)}
			break
		}
		res = append(res, kv{"file", fileInfo(id, ent)}, kv{"hint", "Kept for 30 minutes. To send it to an API, pass the id as body_file or in form_files."})
		if proxy.IsImage(ct) && len(resp.Raw) <= MaxImageBytes {
			img = resp.Raw
		}
	}
	if blk.K != "" {
		res = append(res[:errAt], append(obj{blk}, res[errAt:]...)...)
	}
	out, _ := resp.Redact.Apply(renderCompact(res))
	e.S.AddAuditOut(resp.AuditID, len(out)+len(img))
	content := []mcp.Content{&mcp.TextContent{Text: out}}
	if img != nil {
		content = append(content, &mcp.ImageContent{Data: img, MIMEType: ct})
	}
	return &mcp.CallToolResult{Content: content, IsError: resp.Status >= 400}
}

func uploadURL(e *core.Engine, req *mcp.CallToolRequest, o Options) *mcp.CallToolResult {
	if o.UploadBase == "" {
		return errorResult("not_configured", "This server has no public address for uploads (the user can set SPAREKEY_UPLOAD_URL). Pass an https URL as body_file instead.", false)
	}
	tok, err := uploads.open(keyID(req), ownerOf(req))
	if err != nil {
		return errorResult("busy", err.Error(), true)
	}
	u := strings.TrimRight(o.UploadBase, "/") + "/upload/" + tok + "/"
	return text(obj{kv{"url", u}, kv{"expires", "15 minutes, one use"}, kv{"max_size", fmt.Sprintf("%d MB", e.P.MaxFileBytes>>20)},
		kv{"example", "curl -sS -T ./model.stl " + u}, kv{"answer", "JSON with the file id"}})
}
