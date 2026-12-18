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
	"mime/multipart"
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

// Upload slots: URLs that an agent with a shell sends local files to. The
// URL is the only credential, so it is long and short-lived; it takes up to
// uploadUses files (one request each, or several in one multipart request)
// so a batch costs one upload_url call, not one per file.
type uploadSlot struct {
	keyID, owner, agent string
	exp                 time.Time
	left                int
}

type uploadStore struct {
	mu sync.Mutex
	m  map[string]*uploadSlot
}

var uploads = &uploadStore{m: map[string]*uploadSlot{}}

const maxSlots = 256

var uploadUses = 50 // files per upload URL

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
	s.m[tok] = &uploadSlot{keyID: keyID, owner: owner, agent: agent, exp: now.Add(uploadTTL), left: uploadUses}
	return tok, nil
}

// peek returns a copy of a live slot with files left, without using it.
func (s *uploadStore) peek(tok string) *uploadSlot {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[tok]
	if v == nil || v.left <= 0 || time.Now().After(v.exp) {
		delete(s.m, tok)
		return nil
	}
	c := *v
	return &c
}

// use takes one file from a slot; the last one closes it. It returns the
// files left after this one, or -1 if the slot is gone.
func (s *uploadStore) use(tok string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.m[tok]
	if v == nil || v.left <= 0 || time.Now().After(v.exp) {
		delete(s.m, tok)
		return -1
	}
	v.left--
	if v.left == 0 {
		delete(s.m, tok)
	}
	return v.left
}

// UploadHandler serves /upload/{token} and /upload/{token}/{name}: the
// request body becomes a file for the key that asked for the URL; a
// multipart/form-data body gives one file per file part. Every upload to a
// live token is audited, refused ones too; the token never is.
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
		tok := r.PathValue("token")
		slot := uploads.peek(tok)
		if slot == nil {
			reply(404, map[string]string{"error": "unknown, used up or expired upload URL; ask for a new one with upload_url"})
			return
		}
		max := e.P.MaxFileBytes
		if max <= 0 {
			max = 1 << 20
		}
		// Big files on slow links outlast the listener's read timeout.
		http.NewResponseController(w).SetReadDeadline(time.Now().Add(10 * time.Minute))
		up := &upload{e: e, tok: tok, slot: slot, max: max}
		if mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && mt == "multipart/form-data" && params["boundary"] != "" {
			// The whole request can't hold more than the store anyway.
			mr := multipart.NewReader(http.MaxBytesReader(w, r.Body, FileStoreBytes+1<<20), params["boundary"])
			var got []map[string]any
			for {
				part, err := mr.NextPart()
				if err == io.EOF {
					break
				}
				if err != nil {
					reply(400, map[string]any{"error": "the multipart body broke off; send the rest with the same URL", "files": got})
					return
				}
				if part.FileName() == "" {
					part.Close()
					continue // text fields carry nothing to keep
				}
				out, code, msg := up.save(r.Method, part.FileName(), part.Header.Get("Content-Type"), -1, part)
				part.Close()
				if code != 200 {
					reply(code, map[string]any{"error": msg, "failed": proxy.CleanName(part.FileName()), "files": got})
					return
				}
				got = append(got, out)
			}
			if len(got) == 0 {
				reply(400, map[string]string{"error": "no file parts in the form; send files as -F f=@file"})
				return
			}
			reply(200, map[string]any{"files": got, "uses_left": up.left})
			return
		}
		name := r.PathValue("name")
		if name == "" {
			name = r.URL.Query().Get("name")
		}
		out, code, msg := up.save(r.Method, name, r.Header.Get("Content-Type"), r.ContentLength, http.MaxBytesReader(w, r.Body, max))
		if code != 200 {
			reply(code, map[string]string{"error": msg})
			return
		}
		out["uses_left"] = up.left
		reply(200, out)
	}
	mux.HandleFunc("POST /upload/{token}", h)
	mux.HandleFunc("PUT /upload/{token}", h)
	mux.HandleFunc("POST /upload/{token}/{$}", h) // curl -F posts to the URL as given
	mux.HandleFunc("PUT /upload/{token}/{$}", h)
	mux.HandleFunc("POST /upload/{token}/{name}", h)
	mux.HandleFunc("PUT /upload/{token}/{name}", h)
	return mux
}

type upload struct {
	e    *core.Engine
	tok  string
	slot *uploadSlot
	max  int64
	left int
}

// save reads one file, checks it, stores it and audits the attempt. It
// returns the answer for the file, or an HTTP code and message.
func (u *upload) save(method, name, ct string, length int64, body io.Reader) (map[string]any, int, string) {
	start := time.Now()
	name = proxy.CleanName(name)
	a := &store.Audit{OwnerID: u.slot.owner, Agent: u.slot.agent, AgentID: u.slot.keyID, Service: "(upload)", Method: method, Path: "/upload/" + name}
	fail := func(code int, msg string) (map[string]any, int, string) {
		a.Decision, a.Status, a.Error = "error", code, msg
		a.DurationMS = time.Since(start).Milliseconds()
		u.e.S.AddAudit(a)
		return nil, code, msg
	}
	limit := fmt.Sprintf("file over the %d MB limit", u.max>>20)
	if length > u.max {
		return fail(413, limit)
	}
	data, release, err := proxy.ReadBody(files, io.LimitReader(body, u.max+1), 0, u.max+1)
	defer release()
	if err != nil {
		var mbe *http.MaxBytesError
		switch {
		case errors.As(err, &mbe):
			return fail(413, limit)
		case errors.Is(err, proxy.ErrBusy):
			return fail(503, "sparekey is busy with other files; try the same URL again in a minute")
		default:
			return fail(400, "upload broke off; try again")
		}
	}
	if int64(len(data)) > u.max {
		return fail(413, limit)
	}
	a.RespBytes = len(data)
	if len(data) == 0 {
		return fail(400, "empty upload; send the file as the request body (curl -T file URL)")
	}
	f := &proxy.File{Data: data, Name: name, Type: uploadType(ct, name, data)}
	a.Query = "type=" + f.Type
	if err := proxy.CheckContent(f.Type, data); err != nil {
		return fail(415, err.Error())
	}
	left := uploads.use(u.tok)
	if left < 0 {
		return fail(404, "this upload URL is used up or expired; ask for a new one with upload_url")
	}
	release() // the store counts the file from here
	id, err := files.put(&fileEntry{keyID: u.slot.keyID, file: f})
	if err != nil {
		return fail(507, "sparekey's file store is full; try again in a minute, or use a smaller file")
	}
	u.left = left
	a.Decision, a.Status, a.DurationMS = "allow", 200, time.Since(start).Milliseconds()
	u.e.S.AddAudit(a)
	out := map[string]any{"file": id, "type": f.Type, "bytes": len(data)}
	if f.Name != "" {
		out["name"] = f.Name
	}
	return out, 200, ""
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
	return text(obj{kv{"url", u}, kv{"expires", fmt.Sprintf("15 minutes or %d files, whichever comes first", uploadUses)}, kv{"max_size", fmt.Sprintf("%d MB per file", e.P.MaxFileBytes>>20)},
		kv{"example", "curl -sS -T ./file.pdf " + u}, kv{"several", "curl -sS -F f=@a.stl -F f=@b.stl " + u + " (or reuse the URL per file)"}, kv{"answer", "JSON with the file id (files: [...] for several)"}})
}
