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
	"sparekey-mcp/internal/store"
)

// Files (binary bodies) stay inside sparekey: the agent gets an id and the
// metadata, and can send the file on to an API as a request body. Like
// handles, a file id works only for the agent key that made it, lives in
// memory only, and expires.
var (
	FileTTL        = 30 * time.Minute
	FileStoreBytes = int64(128 << 20) // SPAREKEY_FILE_STORE_MB: files kept plus files in transit
	MaxTransfers   = 4                // SPAREKEY_MAX_TRANSFERS: large downloads, uploads and URL fetches at once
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
	query                 map[string]any
	exp                   time.Time
}

// fileStore keeps files for agents and is also the memory budget
// (proxy.Memory) for files in transit: kept bytes plus reserved bytes stay
// under FileStoreBytes, and the oldest kept files make room first.
type fileStore struct {
	mu       sync.Mutex
	m        map[string]*fileEntry
	order    []string
	bytes    int64 // kept
	inflight int64 // reserved by transfers in progress
	active   int
}

var files = &fileStore{m: map[string]*fileEntry{}}

var errStoreFull = errors.New("file too big for sparekey's file store")

// evict drops expired files, then the oldest, until n more bytes fit.
// Called with mu held.
func (s *fileStore) evict(n int64) {
	now := time.Now()
	keep := s.order[:0]
	for _, k := range s.order {
		f := s.m[k]
		if f == nil {
			continue
		}
		if now.After(f.exp) || s.bytes+s.inflight+n > FileStoreBytes {
			s.bytes -= int64(len(f.file.Data))
			delete(s.m, k)
			continue
		}
		keep = append(keep, k)
	}
	s.order = keep
}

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
	s.evict(n)
	if s.bytes+s.inflight+n > FileStoreBytes {
		return "", proxy.ErrBusy // transfers in progress hold the rest
	}
	e.exp = time.Now().Add(FileTTL)
	s.m[id] = e
	s.order = append(s.order, id)
	s.bytes += n
	return id, nil
}

// Begin, Reserve and Release make the store the proxy's memory budget.
func (s *fileStore) Begin() (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active >= MaxTransfers {
		return nil, proxy.ErrBusy
	}
	s.active++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			s.active--
			s.mu.Unlock()
		})
	}, nil
}

func (s *fileStore) Reserve(n int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.evict(n)
	if s.bytes+s.inflight+n > FileStoreBytes {
		return proxy.ErrBusy
	}
	s.inflight += n
	return nil
}

func (s *fileStore) Release(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inflight = max(0, s.inflight-n)
}

// FileMemory is the budget the proxy counts large bodies against.
func FileMemory() proxy.Memory { return files }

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
	keyID, owner, agent string
	exp                 time.Time
}

type uploadStore struct {
	mu sync.Mutex
	m  map[string]*uploadSlot
}

var uploads = &uploadStore{m: map[string]*uploadSlot{}}

const maxSlots = 256

func (s *uploadStore) open(keyID, owner, agent string) (string, error) {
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
	s.m[tok] = &uploadSlot{keyID: keyID, owner: owner, agent: agent, exp: now.Add(uploadTTL)}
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
// request body becomes a file for the key that asked for the URL. Every
// upload to a live token is audited, refused ones too; the token never is.
func UploadHandler(e *core.Engine) http.Handler {
	mux := http.NewServeMux()
	h := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		reply := func(code int, v any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(v)
		}
		slot := uploads.take(r.PathValue("token"))
		if slot == nil {
			reply(404, map[string]string{"error": "unknown, used or expired upload URL; ask for a new one with upload_url"})
			return
		}
		start := time.Now()
		name := r.PathValue("name")
		if name == "" {
			name = r.URL.Query().Get("name")
		}
		name = proxy.CleanName(name)
		a := &store.Audit{OwnerID: slot.owner, Agent: slot.agent, AgentID: slot.keyID, Service: "(upload)", Method: r.Method, Path: "/upload/" + name}
		fail := func(code int, msg string) {
			a.Decision, a.Status, a.Error = "error", code, msg
			a.DurationMS = time.Since(start).Milliseconds()
			e.S.AddAudit(a)
			reply(code, map[string]string{"error": msg})
		}
		max := e.P.MaxFileBytes
		if max <= 0 {
			max = 1 << 20
		}
		if r.ContentLength > max {
			fail(413, fmt.Sprintf("file over the %d MB limit", max>>20))
			return
		}
		// Big files on slow links outlast the listener's read timeout.
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
		data, release, err := proxy.ReadBody(files, http.MaxBytesReader(w, r.Body, max), 0, max)
		defer release()
		if err != nil {
			var mbe *http.MaxBytesError
			switch {
			case errors.As(err, &mbe):
				fail(413, fmt.Sprintf("file over the %d MB limit", max>>20))
			case errors.Is(err, proxy.ErrBusy):
				fail(503, "sparekey is busy with other files; ask for a new upload URL in a minute")
			default:
				fail(400, "upload broke off; ask for a new URL and try again")
			}
			return
		}
		a.RespBytes = len(data)
		if len(data) == 0 {
			fail(400, "empty upload; ask for a new URL and send the file as the request body (curl -T file URL/)")
			return
		}
		f := &proxy.File{Data: data, Name: name, Type: uploadType(r.Header.Get("Content-Type"), name, data)}
		a.Query = "type=" + f.Type
		if err := proxy.CheckContent(f.Type, data); err != nil {
			fail(415, err.Error())
			return
		}
		release() // the store counts the file from here
		id, err := files.put(&fileEntry{keyID: slot.keyID, file: f})
		if err != nil {
			fail(507, "sparekey's file store is full; try again in a minute, or use a smaller file")
			return
		}
		a.Decision, a.Status, a.DurationMS = "allow", 200, time.Since(start).Milliseconds()
		e.S.AddAudit(a)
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
// release frees the memory a fetched file holds.
func resolveFile(ctx context.Context, e *core.Engine, req *mcp.CallToolRequest, svc *store.Service, src string) (*proxy.File, func(), *mcp.CallToolResult) {
	nop := func() {}
	src = strings.TrimSpace(src)
	var f *proxy.File
	release := nop
	switch {
	case strings.HasPrefix(src, "f_"):
		ent := files.get(src, keyID(req))
		if ent == nil {
			return nil, nop, errorResult("unknown_file", "Unknown or expired file id "+src+" (files last 30 minutes and only work for the key that made them). Get the file again.", false)
		}
		if ent.service != "" && !e.StillAllowed(ctx, ent.service, ent.method, ent.path, ent.query) {
			return nil, nop, errorResult("denied", "The rules no longer allow the call file "+src+" came from.", false)
		}
		f = ent.file
	case strings.HasPrefix(src, "https://"), strings.HasPrefix(src, "http://"):
		if !svc.FileURLs || e.P.FetchMode == "off" {
			return nil, nop, errorResult("refused", "This service does not take files from URLs (the user can turn that on in the service settings). Use a file id from an API answer or from upload_url.", false)
		}
		var err error
		f, err = e.FetchFile(ctx, agentName(req), src)
		if err != nil {
			return nil, nop, callErr(err)
		}
		// Counted while the call uses it.
		if err := files.Reserve(int64(len(f.Data))); err != nil {
			return nil, nop, callErr(err)
		}
		n := int64(len(f.Data))
		release = func() { files.Release(n) }
	default:
		return nil, nop, errorResult("bad_request", "A file is a file id (f_...) or an https URL.", false)
	}
	if err := proxy.CheckContent(f.Type, f.Data); err != nil {
		release()
		return nil, nop, callErr(err)
	}
	if !proxy.TypeAllowed(svc.FileTypes, f.Type) {
		release()
		return nil, nop, errorResult("file_type", fmt.Sprintf("This service takes only these file types: %s. The file is %s.", svc.FileTypes, f.Type), false)
	}
	return f, release, nil
}

// fileSettings tells the agent what files the service takes, when it
// differs from the default (file ids only, any type).
func fileSettings(svc *store.Service) string {
	var p []string
	if svc.FileURLs {
		p = append(p, "file URLs allowed")
	}
	if svc.FileTypes != "" {
		p = append(p, "types: "+svc.FileTypes)
	}
	return strings.Join(p, "; ")
}

// fileBody sets the call's body from body_file, or builds a multipart body
// from form and form_files. A call the rules deny gets no body, so nothing
// is fetched or built for it; the call itself then reports the denial.
// release frees the memory the body holds once the call is done.
func fileBody(ctx context.Context, e *core.Engine, req *mcp.CallToolRequest, in httpIn, ci *core.CallInput) (release func(), res *mcp.CallToolResult) {
	release = func() {}
	multi := len(in.Form) > 0 || len(in.FormFiles) > 0
	if in.Body != nil || (in.BodyFile != "" && multi) {
		return release, errorResult("bad_request", "Give one of body, body_file, or form/form_files.", false)
	}
	svc, err := e.Service(ctx, in.Service)
	if err != nil || svc == nil || !e.StillAllowed(ctx, in.Service, in.Method, in.Path, in.Query) {
		return release, nil
	}
	var frees []func()
	release = func() {
		for _, f := range frees {
			f()
		}
	}
	hdr := map[string]string{}
	ctSet := ""
	for k, v := range in.Headers {
		if strings.EqualFold(k, "Content-Type") {
			if multi {
				continue // the multipart boundary is ours
			}
			ctSet = v
		}
		hdr[k] = v
	}
	if !multi {
		f, free, r := resolveFile(ctx, e, req, svc, in.BodyFile)
		frees = append(frees, free)
		if r != nil {
			return release, r
		}
		if ctSet == "" {
			hdr["Content-Type"] = cmp.Or(f.Type, "application/octet-stream")
		} else if err := proxy.CheckContent(ctSet, f.Data); err != nil {
			return release, callErr(err)
		}
		ci.RawBody, ci.Headers = f.Data, hdr
		return release, nil
	}
	var parts []proxy.Part
	for _, k := range slices.Sorted(maps.Keys(in.Form)) {
		parts = append(parts, proxy.Part{Name: k, Value: in.Form[k]})
	}
	size := int64(0)
	for _, k := range slices.Sorted(maps.Keys(in.FormFiles)) {
		f, free, r := resolveFile(ctx, e, req, svc, in.FormFiles[k])
		frees = append(frees, free)
		if r != nil {
			return release, r
		}
		parts = append(parts, proxy.Part{Name: k, File: f})
		size += int64(len(f.Data))
	}
	// The form body is a second copy of its files.
	if err := files.Reserve(size); err != nil {
		return release, callErr(err)
	}
	frees = append(frees, func() { files.Release(size) })
	body, ct, err := proxy.Multipart(parts)
	if err != nil {
		return release, errorResult("bad_request", "Could not build the form body.", false)
	}
	hdr["Content-Type"] = ct
	ci.RawBody, ci.Headers = body, hdr
	ci.FormNames = slices.Collect(maps.Keys(in.Form))
	for k := range in.FormFiles {
		ci.FormNames = append(ci.FormNames, k)
	}
	return release, nil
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
		blk = kv{"error", statusError(in.Method, resp.Status, resp.Headers, nil, "")}
		res = append(res, kv{"body", fmt.Sprintf("binary, %s, %s", ct, humanSize(len(resp.Raw)))})
	case resp.Truncated:
		blk = kv{"problem", errBlock("file_too_large", fmt.Sprintf("The file is over sparekey's %d MB file limit, so it was not kept. Ask the user to raise SPAREKEY_MAX_FILE_MB, or fetch a smaller file.", e.P.MaxFileBytes>>20), false)}
	default:
		ent := &fileEntry{keyID: kid, file: f, service: in.Service, method: in.Method, path: in.Path, query: in.Query}
		id, err := files.put(ent)
		if errors.Is(err, proxy.ErrBusy) {
			blk = kv{"problem", errBlock("busy", "sparekey's file store is busy with other files, so this one was not kept. Try the call again in a minute.", true)}
			break
		}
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
	tok, err := uploads.open(keyID(req), ownerOf(req), agentName(req))
	if err != nil {
		return errorResult("busy", err.Error(), true)
	}
	u := strings.TrimRight(o.UploadBase, "/") + "/upload/" + tok + "/"
	return text(obj{kv{"url", u}, kv{"expires", "15 minutes, one use"}, kv{"max_size", fmt.Sprintf("%d MB", e.P.MaxFileBytes>>20)},
		kv{"example", "curl -sS -T ./file.pdf " + u}, kv{"answer", "JSON with the file id"}})
}
