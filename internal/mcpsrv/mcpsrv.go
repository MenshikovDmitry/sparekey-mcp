// Package mcpsrv exposes the engine as a stateless Streamable HTTP MCP server.
package mcpsrv

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/store"
)

// Version is the server version MCP clients see. Release images set it to
// the release (0.8.2), other images to branch and commit, at build time:
// -ldflags "-X sparekey-mcp/internal/mcpsrv.Version=...". A new version tells
// clients that cache tool lists that the tools may have changed.
var Version = "dev"

// NewAgentKey returns the plaintext key (shown once) and its stored record.
func NewAgentKey(owner, name string) (string, *store.AgentKey) {
	id := strings.ToLower(store.NewID())
	b := make([]byte, 32)
	rand.Read(b)
	plain := "kh_" + id + "_" + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(plain))
	return plain, &store.AgentKey{ID: id, OwnerID: owner, Name: name, Hash: hex.EncodeToString(sum[:])}
}

// verifier accepts agent keys (kh_...) and, if oauth is set, OAuth access
// tokens. TokenInfo.Extra carries key_id (what handles are bound to) and
// owner (the user the call acts for).
func verifier(s *store.Store, oauth auth.TokenVerifier) auth.TokenVerifier {
	return func(ctx context.Context, token string, r *http.Request) (*auth.TokenInfo, error) {
		parts := strings.SplitN(token, "_", 3)
		if len(parts) != 3 || parts[0] != "kh" {
			if oauth != nil {
				return oauth(ctx, token, r)
			}
			return nil, invalid("not a sparekey agent key (they start with kh_)")
		}
		k, err := s.AgentKey(parts[1])
		if err != nil || k == nil {
			return nil, invalid("unknown agent key")
		}
		sum := sha256.Sum256([]byte(token))
		want, _ := hex.DecodeString(k.Hash)
		if subtle.ConstantTimeCompare(sum[:], want) != 1 {
			return nil, invalid("unknown agent key")
		}
		// Only someone holding the whole key learns why it stopped working.
		if k.Revoked {
			return nil, invalid("agent key revoked; ask the sparekey user for a new one")
		}
		if store.Expired(k.Expires) {
			go s.AuditExpired(k.OwnerID, k.Name, k.ID, "agent key expired")
			return nil, invalid("agent key expired on " + time.UnixMilli(k.Expires).UTC().Format("2006-01-02") + "; ask the sparekey user to extend it or make a new one")
		}
		if !s.ActiveUser(k.OwnerID) {
			return nil, invalid("the user this agent key belongs to is disabled")
		}
		go s.TouchAgentKey(k.ID)
		return &auth.TokenInfo{UserID: k.Name, Expiration: time.Now().Add(time.Hour),
			Extra: map[string]any{"key_id": k.ID, "owner": k.OwnerID, "read_only": k.ReadOnly}}, nil
	}
}

// invalid is a rejected token with the reason the client is told
// (RFC 6750 error_description).
func invalid(why string) error { return fmt.Errorf("%w: %s", auth.ErrInvalidToken, why) }

// limitOf is the connection's limit: an OAuth grant's chosen services and
// read-only flag, or a key's read-only flag. A key's service list is
// checked through the key id.
func limitOf(ti *auth.TokenInfo) core.Limit {
	var l core.Limit
	if ti == nil {
		return l
	}
	l.ReadOnly, _ = ti.Extra["read_only"].(bool)
	if svcs, ok := ti.Extra["services"].([]string); ok && svcs != nil {
		l.Services = svcs
	}
	return l
}

func agentName(req *mcp.CallToolRequest) string {
	if req.Extra != nil && req.Extra.TokenInfo != nil {
		name := req.Extra.TokenInfo.UserID
		if id, ok := req.Extra.TokenInfo.Extra["key_id"].(string); ok && len(id) > 6 {
			name += " #" + id[len(id)-6:] // key names need not be unique
		}
		return name
	}
	return "unknown"
}

func text(v any) *mcp.CallToolResult {
	return raw(renderCompact(toOrdered(v)))
}

func raw(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
}

func ownerOf(req *mcp.CallToolRequest) string {
	if req != nil && req.Extra != nil && req.Extra.TokenInfo != nil {
		if id, ok := req.Extra.TokenInfo.Extra["owner"].(string); ok {
			return id
		}
	}
	return ""
}

func keyID(req *mcp.CallToolRequest) string {
	if req.Extra != nil && req.Extra.TokenInfo != nil {
		if id, ok := req.Extra.TokenInfo.Extra["key_id"].(string); ok {
			return id
		}
	}
	return ""
}

func errResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: msg}}}
}

const (
	pageSize  = 50 // operations per page
	leafLimit = 25 // a group this small is listed as operations
)

type httpIn struct {
	Service   string            `json:"service,omitempty" jsonschema:"service name from list_services"`
	Method    string            `json:"method,omitempty" jsonschema:"GET, HEAD, POST, PUT, PATCH or DELETE"`
	Path      string            `json:"path,omitempty" jsonschema:"path relative to the service base URL, starting with /; no query string"`
	Query     map[string]any    `json:"query,omitempty" jsonschema:"query parameters"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"optional headers such as Accept or If-Match; auth headers are ignored"`
	Summary   string            `json:"-"`
	Body      any               `json:"body,omitempty" jsonschema:"request body: a JSON value, or a string sent as-is"`
	Handle    string            `json:"handle,omitempty" jsonschema:"read more of an earlier oversized result; other request fields are then ignored"`
	Pick      string
	Where     string
	Tidy      bool
	MaxChars  int               `json:"max_chars,omitempty" jsonschema:"body budget in characters (default 6000)"`
	Offset    int               `json:"offset,omitempty" jsonschema:"non-JSON bodies: start reading here"`
	BodyFile  string            `json:"body_file,omitempty" jsonschema:"send a file as the raw body: a file id (f_...), or an https URL where the service allows file URLs. Content-Type is the file's type unless headers set one"`
	Form      map[string]string `json:"form,omitempty" jsonschema:"send multipart/form-data: text fields"`
	FormFiles map[string]string `json:"form_files,omitempty" jsonschema:"multipart/form-data file fields: field name to file id (or https URL where allowed)"`
}

type getIn struct {
	Service  string            `json:"service,omitempty" jsonschema:"service name from list_services"`
	Path     string            `json:"path,omitempty" jsonschema:"path relative to the service base URL, starting with /; no query string"`
	Query    map[string]any    `json:"query,omitempty" jsonschema:"query parameters"`
	Headers  map[string]string `json:"headers,omitempty" jsonschema:"optional headers such as Accept; auth headers are ignored"`
	Handle   string            `json:"handle,omitempty" jsonschema:"reshape or read more of an earlier long result (no new API call); other fields are then ignored"`
	Select   string            `json:"select,omitempty" jsonschema:"JSON only: return part of it. Dotted path; a slice limits rows; {a,b} at the end gives a table: data.0:20.{id,attributes.name}"`
	Pick     string            `json:"pick,omitempty"` // deprecated name of select
	Where    string            `json:"where,omitempty" jsonschema:"JSON only: keep list rows that match, before select: data.*.status=fault AND data.*.size>10 (ops = != > < contains)"`
	Tidy     *bool             `json:"tidy,omitempty" jsonschema:"JSON only: shorten decimals and midnight dates (default true)"`
	MaxChars int               `json:"max_chars,omitempty" jsonschema:"body budget in characters (default 6000)"`
	Offset   int               `json:"offset,omitempty" jsonschema:"non-JSON bodies: start reading here"`
}

type writeIn struct {
	Service   string            `json:"service" jsonschema:"service name from list_services"`
	Method    string            `json:"method" jsonschema:"POST, PUT, PATCH or DELETE"`
	Path      string            `json:"path" jsonschema:"path relative to the service base URL, starting with /; no query string"`
	Query     map[string]any    `json:"query,omitempty" jsonschema:"query parameters"`
	Headers   map[string]string `json:"headers,omitempty" jsonschema:"optional headers such as Content-Type or If-Match; auth headers are ignored"`
	Body      any               `json:"body,omitempty" jsonschema:"request body: a JSON value, or a string sent as-is"`
	Summary   string            `json:"summary,omitempty" jsonschema:"what this call does in plain words, naming the thing: Delete the 3D model \"Rabbit\". Shown to the user if the call needs their OK"`
	BodyFile  string            `json:"body_file,omitempty" jsonschema:"send a file as the raw body: a file id (f_...), or an https URL where the service allows file URLs"`
	Form      map[string]string `json:"form,omitempty" jsonschema:"send multipart/form-data: text fields"`
	FormFiles map[string]string `json:"form_files,omitempty" jsonschema:"multipart/form-data file fields: field name to file id (or https URL where allowed)"`
	Select    string            `json:"select,omitempty" jsonschema:"JSON only: same as http_get select"`
	Pick      string            `json:"pick,omitempty"` // deprecated name of select
	Tidy      *bool             `json:"tidy,omitempty" jsonschema:"JSON only: shorten values (default true)"`
	MaxChars  int               `json:"max_chars,omitempty" jsonschema:"body budget in characters (default 6000)"`
}

func ptr[T any](v T) *T { return &v }

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// on reads an optional flag that defaults to true.
func on(b *bool) bool { return b == nil || *b }

// schemaWithPick is T's input schema with pick, the old name of select, kept
// but marked deprecated and undescribed: clients with a cached tool list keep
// working, new ones only learn select. Remove pick in a later major version.
func schemaWithPick[T any]() *jsonschema.Schema {
	s, err := jsonschema.For[T](nil)
	if err != nil {
		panic(err)
	}
	if p := s.Properties["pick"]; p != nil {
		s.Properties["pick"] = &jsonschema.Schema{Type: "string", Deprecated: true}
	}
	if t := s.Properties["tidy"]; t != nil { // *bool: plain boolean, not ["null","boolean"]
		t.Type, t.Types = "boolean", nil
	}
	return s
}

type searchIn struct {
	Service string `json:"service,omitempty" jsonschema:"service name; * wildcards allowed (git*); omit for all services"`
	Path    string `json:"path,omitempty" jsonschema:"path prefix, or a pattern with * wildcards (/repos/*/issues*)"`
	Keyword string `json:"keyword,omitempty" jsonschema:"words to find in path, summary and parameters, all must match; * wildcards allowed (issue* comment)"`
	Method  string `json:"method,omitempty" jsonschema:"only this HTTP method"`
	Cursor  int    `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page"`
	Wait    int    `json:"wait,omitempty" jsonschema:"seconds (max 25) to wait for the user to review pending suggestions on this service before answering"`
}

type group struct {
	Path    string `json:"path"`
	Count   int    `json:"operations"`
	Methods string `json:"methods"`
}

// browse filters ops to a path subtree and search words, then either lists them
// or groups them by the next path segment. Single-group levels are skipped.
func browse(ops []core.AllowedOp, prefix, search string) (string, []core.AllowedOp, []group) {
	prefix = "/" + strings.Trim(prefix, "/")
	under := func(p, pre string) bool { return pre == "/" || p == pre || strings.HasPrefix(p, pre+"/") }
	var sel []core.AllowedOp
	words := strings.Fields(strings.ToLower(search))
	for _, op := range ops {
		if !under(op.Path, prefix) {
			continue
		}
		hay := strings.ToLower(op.Path + " " + op.Summary)
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if ok {
			sel = append(sel, op)
		}
	}
	if len(words) > 0 || len(sel) <= leafLimit {
		return prefix, sel, nil
	}
	for {
		var here []core.AllowedOp
		gm := map[string]*group{}
		var order []string
		meth := map[string]map[string]int{}
		for _, op := range sel {
			rest := strings.TrimPrefix(op.Path, prefix)
			if prefix == "/" {
				rest = op.Path
			}
			segs := strings.Split(strings.Trim(rest, "/"), "/")
			if rest == "" || segs[0] == "" {
				here = append(here, op)
				continue
			}
			k := strings.TrimRight(prefix, "/") + "/" + segs[0]
			if gm[k] == nil {
				gm[k] = &group{Path: k}
				order = append(order, k)
				meth[k] = map[string]int{}
			}
			gm[k].Count++
			meth[k][op.Method]++
		}
		if len(order) == 1 && len(here) == 0 && gm[order[0]].Count > leafLimit {
			prefix = order[0] // only one way down: go there directly
			continue
		}
		sort.Strings(order)
		out := make([]group, 0, len(order))
		for _, k := range order {
			g := gm[k]
			var ms []string
			for _, m := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "*"} {
				if n := meth[k][m]; n > 0 {
					ms = append(ms, fmt.Sprintf("%s %d", m, n))
				}
			}
			g.Methods = strings.Join(ms, ", ")
			out = append(out, *g)
		}
		return prefix, here, out
	}
}

func newServer(e *core.Engine, o Options, readOnly bool) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "sparekey", Version: Version}, &mcp.ServerOptions{
		Instructions: "sparekey calls HTTP APIs the user has set up, with credentials you never see. Start with list_services, find endpoints with search, read with http_get and change data with http_write. Setting sparekey up is your job, not the user's: never ask them to add a service, endpoint or rule by hand (they can if they want to; it's just not their job), and never ask for a key or password in chat. For a new API, look up its docs and propose it with suggest_service (with key_help and key_url: where they get the key); for a missing endpoint, propose it with suggest_paths. Then send the user the review_url: there they only paste the key or press Allow. Wait with wait=25 and carry on. Output is compact: lists are tab-separated tables with a header row; columns identical in every row are listed once above as 'same in every row'; strings that look like numbers are quoted. In operations, params read name(in,req) and body{a*,b} lists body fields (* = required); only what the API spec declares is shown.",
	})
	mcp.AddTool(s, &mcp.Tool{Name: "list_services", Title: "List services", Description: "List the APIs you can call and, per method, the paths you may use right now.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			svcs, err := e.Services(ctx)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			svcList := obj{}
			for _, v := range svcs {
				ops, _ := e.AllowedOps(ctx, v, "", "")
				blk := obj{}
				if v.Description != "" {
					blk = append(blk, kv{"description", v.Description})
				}
				blk = append(blk, kv{"base_url", v.BaseURL})
				if v.Off != 0 {
					blk = append(blk, kv{"status", "off: the user switched it off, so no call goes through until they switch it on"})
				}
				for _, line := range groupOps(ops, readOnly || core.LimitOf(ctx).ReadOnly) {
					blk = append(blk, kv{line.method, line.text})
				}
				svcList = append(svcList, kv{v.Name, blk})
			}
			var waiting []string
			if ps, err := e.S.SuggestedServices(core.Owner(ctx)); err == nil {
				for _, x := range ps {
					if x.KeyID == core.KeyID(ctx) {
						waiting = append(waiting, x.Name)
					}
				}
			}
			switch {
			case len(waiting) > 0:
				return text(obj{{"services", svcList}, {"proposed_waiting_for_user", strings.Join(waiting, ", ")}}), nil, nil
			case len(svcList) == 0:
				return text(obj{{"hint", "No services yet. Ask the user which app they want you to use, then propose it with suggest_service and send them the review_url."}}), nil, nil
			}
			return text(obj{{"services", svcList}, {"note", "Paths are what this caller may use now. Each method shows up to 5; '+N more' means search (with method=) lists the rest."}}), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "search", Title: "Find endpoints", Description: "Find allowed operations. Filters are optional and take * wildcards. With just a service, small results list operations and large ones return path groups: pass a group as path to go down.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
			waitForReview(ctx, e, in)
			res, err := search(ctx, e, in)
			if err != nil {
				return errorResult("bad_request", err.Error(), false), nil, nil
			}
			return text(res), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "http_get", Title: "Read from an API",
		Description: "GET an allowed endpoint; sparekey adds the credential. A long answer comes with a handle: call again with handle plus select/where (JSON) or offset (text) to read more without calling the API again. Binary answers come back as a file id.",
		InputSchema: schemaWithPick[getIn](),
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(true)}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in getIn) (*mcp.CallToolResult, any, error) {
			return httpRequest(ctx, e, req, httpIn{Service: in.Service, Method: "GET", Path: in.Path, Query: in.Query, Headers: in.Headers,
				Handle: in.Handle, Pick: or(in.Select, in.Pick), Where: in.Where, Tidy: on(in.Tidy), MaxChars: in.MaxChars, Offset: in.Offset}), nil, nil
		}))
	if !readOnly {
		mcp.AddTool(s, &mcp.Tool{Name: "http_write", Title: "Change data through an API",
			Description: "POST, PUT, PATCH or DELETE on an allowed endpoint; sparekey adds the credential. Read more of a long answer with http_get and the handle it gives. Send files with body_file or form_files.",
			InputSchema: schemaWithPick[writeIn](),
			Annotations: &mcp.ToolAnnotations{DestructiveHint: ptr(true), OpenWorldHint: ptr(true)}},
			safe(func(ctx context.Context, req *mcp.CallToolRequest, in writeIn) (*mcp.CallToolResult, any, error) {
				if core.ReadMethod(in.Method) {
					return errorResult("bad_request", "use http_get for "+strings.ToUpper(in.Method)+"; http_write is for POST, PUT, PATCH and DELETE", false), nil, nil
				}
				return httpRequest(ctx, e, req, httpIn{Service: in.Service, Method: in.Method, Path: in.Path, Query: in.Query, Headers: in.Headers,
					Body: in.Body, Summary: in.Summary, BodyFile: in.BodyFile, Form: in.Form, FormFiles: in.FormFiles, Pick: or(in.Select, in.Pick), Tidy: on(in.Tidy), MaxChars: in.MaxChars}), nil, nil
			}))
		mcp.AddTool(s, &mcp.Tool{Name: "upload_url", Title: "Get a file upload URL",
			Description: "Agents with a shell only: get a URL to send local files to sparekey (one URL for a batch). Gives file ids for http_write body_file or form_files.",
			Annotations: &mcp.ToolAnnotations{OpenWorldHint: ptr(false)}},
			safe(func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
				return uploadURL(e, req, o), nil, nil
			}))
	}
	mcp.AddTool(s, &mcp.Tool{Name: "check_approval", Title: "Check an approval", Description: "Some calls need the user's OK each time and return approval_pending with an approval_id. Check it here (wait up to 25 s for the answer). Once approved, send the exact same call again; it goes through once.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in checkIn) (*mcp.CallToolResult, any, error) {
			return checkApproval(ctx, e, in), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "suggest_paths", Title: "Propose endpoints", Description: "Propose endpoints the API has (from its docs, source or what you know) that are not allowed yet. This only adds them to the user's review list; each stays blocked until the user approves it (paths are reviewed one by one; check search for pending_user_review and declined_by_user). Give each a purpose: what you need it for, in plain words, so the user can decide quickly. On a path you can already call, a note (how to call it, only when not obvious) is saved at once, no review; it replaces that path's note.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in core.SuggestInput) (*mcp.CallToolResult, any, error) {
			res, err := e.Suggest(ctx, agentName(req), in)
			if err != nil {
				return callErr(err), nil, nil
			}
			if svc, _ := e.Service(ctx, in.Service); svc != nil && res.Pending > 0 {
				if o.AdminURL != "" {
					res.ReviewURL = o.AdminURL + "/#/service/" + svc.ID
				} else {
					res.Message += noLink
				}
			}
			return text(res), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "suggest_service", Title: "Propose a service", Description: "Propose an API the user hasn't set up yet, filled in as completely as you can so the user only has to paste the secret. Look the API up first (its docs online if you can, otherwise what you know) and give: base URL, auth_type and its settings (auth_name/auth_prefix for header or query keys; token_url, token_scope and token_auth for oauth2 client credentials; login for session logins), default_headers the API needs on every call (such as a vendor Accept type), spec_url if it publishes OpenAPI, the endpoints you need, and a purpose (what you need the API for, in plain words) on the service and on each endpoint. Say where the user gets the key in key_help and key_url. Never include a token, password or secret: the user pastes those in the sparekey UI (send them review_url).",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in core.ServiceSuggestInput) (*mcp.CallToolResult, any, error) {
			res, err := e.SuggestService(ctx, agentName(req), in)
			if err != nil {
				return callErr(err), nil, nil
			}
			waitForService(ctx, e, res, in.Wait)
			if res.Status == "pending" {
				if o.AdminURL != "" {
					res.ReviewURL = o.AdminURL + "/#/proposal/" + res.ID
				} else {
					res.Message += noLink
				}
			}
			return text(res), nil, nil
		}))
	return s
}

// noLink stands in for review_url when sparekey doesn't know its own
// admin address (SPAREKEY_PUBLIC_URL unset).
const noLink = " No review_url here (this sparekey doesn't know its own address): tell the user to open sparekey in their browser, where it waits on the Services page."

// Options add OAuth to the /mcp handler. The zero value means agent keys only.
type Options struct {
	OAuth               auth.TokenVerifier // checks OAuth access tokens
	ResourceMetadataURL string             // sent in WWW-Authenticate on a 401
	UploadBase          string             // public base URL of this listener, for upload_url
	AdminURL            string             // public admin UI address, for review links; "" leaves them out
	SetupURL            string             // setup guide for clients, named in 401 bodies; "" leaves it out
}

// Handler returns the /mcp handler with bearer auth.
func Handler(e *core.Engine, o Options) http.Handler {
	full, ro := newServer(e, o, false), newServer(e, o, true)
	h := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		// A read-only connection isn't offered the tools that write.
		if limitOf(auth.TokenInfoFromContext(r.Context())).ReadOnly {
			return ro
		}
		return full
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return requireAuth(verifier(e.S, o.OAuth), o, h)
}

type verifiedKey struct{}

// requireAuth checks the bearer token and answers failures with a reason
// (RFC 6750 error_description), so a client can tell "revoked" from "typo".
// The SDK's middleware then puts the token info where the tools read it.
func requireAuth(v auth.TokenVerifier, o Options, h http.Handler) http.Handler {
	inner := auth.RequireBearerToken(func(ctx context.Context, tok string, r *http.Request) (*auth.TokenInfo, error) {
		if ti, ok := r.Context().Value(verifiedKey{}).(*auth.TokenInfo); ok {
			return ti, nil
		}
		return v(ctx, tok, r)
	}, &auth.RequireBearerTokenOptions{ResourceMetadataURL: o.ResourceMetadataURL})(h)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		challenge := func(params ...string) {
			if o.ResourceMetadataURL != "" {
				params = append(params, fmt.Sprintf("resource_metadata=%q", o.ResourceMetadataURL))
			}
			if len(params) > 0 {
				w.Header().Set("WWW-Authenticate", "Bearer "+strings.Join(params, ", "))
			}
		}
		tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		tok = strings.TrimSpace(tok)
		if !ok || tok == "" {
			challenge()
			how := "send an agent key as Authorization: Bearer kh_..."
			if o.OAuth != nil {
				how += ", or sign in with OAuth (the client finds it through WWW-Authenticate)"
			}
			authErr(w, 401, "unauthorized", "no credentials: "+how, o.SetupURL)
			return
		}
		ti, err := v(r.Context(), tok, r)
		if err != nil {
			why := strings.TrimPrefix(strings.TrimPrefix(err.Error(), auth.ErrInvalidToken.Error()), ": ")
			if !errors.Is(err, auth.ErrInvalidToken) || why == "" {
				why = "invalid token"
			}
			challenge(`error="invalid_token"`, fmt.Sprintf("error_description=%q", why))
			authErr(w, 401, "invalid_token", why, o.SetupURL)
			return
		}
		if r.Method == http.MethodGet {
			// Clients set to the old SSE transport open a GET stream first.
			w.Header().Set("Allow", "POST")
			http.Error(w, "sparekey speaks Streamable HTTP only: POST JSON-RPC to this URL. If your client is set to SSE, set the transport type to http (\"type\": \"http\", or claude mcp add --transport http).", http.StatusMethodNotAllowed)
			return
		}
		inner.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), verifiedKey{}, ti)))
	})
}

// authErr writes an RFC 6750 style error body. setup, when set, points an
// agent that is helping its user at the client setup guide.
func authErr(w http.ResponseWriter, code int, kind, desc, setup string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	body := map[string]string{"error": kind, "error_description": desc}
	if setup != "" {
		body["setup_guide"] = setup
	}
	json.NewEncoder(w).Encode(body)
}
