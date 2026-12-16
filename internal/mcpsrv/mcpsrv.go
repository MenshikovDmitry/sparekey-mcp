// Package mcpsrv exposes the engine as a stateless Streamable HTTP MCP server.
package mcpsrv

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/store"
)

// Version is the server version MCP clients see. Bump it with each release.
var Version = "0.2.0-dev"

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
			return nil, auth.ErrInvalidToken
		}
		k, err := s.AgentKey(parts[1])
		if err != nil || k == nil || k.Revoked || !s.ActiveUser(k.OwnerID) {
			return nil, auth.ErrInvalidToken
		}
		sum := sha256.Sum256([]byte(token))
		want, _ := hex.DecodeString(k.Hash)
		if subtle.ConstantTimeCompare(sum[:], want) != 1 {
			return nil, auth.ErrInvalidToken
		}
		go s.TouchAgentKey(k.ID)
		return &auth.TokenInfo{UserID: k.Name, Expiration: time.Now().Add(time.Hour), Extra: map[string]any{"key_id": k.ID, "owner": k.OwnerID}}, nil
	}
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
	Body      any               `json:"body,omitempty" jsonschema:"request body: a JSON value, or a string sent as-is"`
	Handle    string            `json:"handle,omitempty" jsonschema:"read more of an earlier oversized result; other request fields are then ignored"`
	Pick      string            `json:"pick,omitempty" jsonschema:"JSON only: return just this part. Dotted path: key, index (0, -1), slice (0:20); a key after a list maps over it (data.0:10.attributes.name); {a,b.c} at the end picks several fields and gives a table with short column names (data.{id,attributes.name}). After a mapped list, an index applies inside each element: items.lines.0.{sku,qty} is the first line of every item. * maps and flattens: items.*.lines.*.{sku,qty} gives one row per line"`
	Tidy      bool              `json:"tidy,omitempty" jsonschema:"JSON only: shorten values: decimal strings become numbers without trailing zeros (\"5.500\" -> 5.5), midnight datetimes become dates"`
	MaxChars  int               `json:"max_chars,omitempty" jsonschema:"body budget in characters (default 6000)"`
	Offset    int               `json:"offset,omitempty" jsonschema:"non-JSON bodies: start reading here"`
	BodyFile  string            `json:"body_file,omitempty" jsonschema:"send a file as the raw body: a file id (f_...), or an https URL where the service allows file URLs. Content-Type is the file's type unless headers set one"`
	Form      map[string]string `json:"form,omitempty" jsonschema:"send multipart/form-data: text fields"`
	FormFiles map[string]string `json:"form_files,omitempty" jsonschema:"multipart/form-data file fields: field name to file id (or https URL where allowed)"`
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

func newServer(e *core.Engine, o Options) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "sparekey", Version: Version}, &mcp.ServerOptions{
		Instructions: "sparekey calls HTTP APIs the user has set up, with credentials you never see. Start with list_services, find endpoints with search, call them with http_request. If an endpoint you need is not allowed, propose it with suggest_paths, or a whole API with suggest_service; the user approves it in the sparekey UI. Output is compact: lists are tab-separated tables with a header row; columns identical in every row are listed once above as 'same in every row'; strings that look like numbers are quoted. In operations, params read name(in,req) and body{a*,b} lists body fields (* = required); only what the API spec declares is shown.",
	})
	mcp.AddTool(s, &mcp.Tool{Name: "list_services", Description: "List the APIs you can call, with how many operations each allows.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			svcs, err := e.Services(ctx)
			if err != nil {
				return errResult(err.Error()), nil, nil
			}
			type item struct {
				Name        string `json:"name"`
				Description string `json:"description,omitempty"`
				BaseURL     string `json:"base_url"`
				Allowed     int    `json:"allowed_operations"`
				HasSpec     bool   `json:"has_api_spec"`
			}
			out := []item{}
			for _, v := range svcs {
				ops, _ := e.AllowedOps(ctx, v, "", "")
				out = append(out, item{v.Name, v.Description, v.BaseURL, len(ops), len(v.Ops) > 0})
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
				return text(obj{{"services", out}, {"proposed_waiting_for_user", strings.Join(waiting, ", ")}}), nil, nil
			case len(out) == 0:
				return text(obj{{"services", out}, {"hint", "No services yet. If you know the API you need, propose it with suggest_service; the user sets it up in the sparekey UI."}}), nil, nil
			}
			return text(out), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "search", Description: "Find allowed operations. Filters are optional and take * wildcards. With just a service, small results list operations and large ones return path groups: pass a group as path to go down.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, any, error) {
			waitForReview(ctx, e, in)
			res, err := search(ctx, e, in)
			if err != nil {
				return errorResult("bad_request", err.Error(), false), nil, nil
			}
			return text(res), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "http_request", Description: "Call an allowed operation; sparekey adds the credential. A body over budget is cut or outlined and comes with a handle: call again with handle plus pick (JSON) or offset (text) to read more without calling the API again. Binary answers come back as a file id (images are also shown); send files with body_file or form_files."},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in httpIn) (*mcp.CallToolResult, any, error) {
			return httpRequest(ctx, e, req, in), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "upload_url", Description: "Agents with a shell only: get a one-time URL to send a local file to sparekey. Gives a file id for http_request body_file or form_files."},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
			return uploadURL(e, req, o), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "suggest_paths", Description: "Propose endpoints the API has (from its docs, source or what you know) that are not allowed yet. This only adds them to the user's review list; each stays blocked until the user approves it (paths are reviewed one by one; check search for pending_user_review and declined_by_user).",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in core.SuggestInput) (*mcp.CallToolResult, any, error) {
			res, err := e.Suggest(ctx, agentName(req), in)
			if err != nil {
				return callErr(err), nil, nil
			}
			if svc, _ := e.Service(ctx, in.Service); svc != nil && o.AdminURL != "" && res.Pending > 0 {
				res.ReviewURL = o.AdminURL + "/#/service/" + svc.ID
			}
			return text(res), nil, nil
		}))
	mcp.AddTool(s, &mcp.Tool{Name: "suggest_service", Description: "Propose an API the user hasn't set up yet: name, base URL, auth type if known, and the endpoints you need. The user reviews it and adds the credential in the sparekey UI (show them review_url); you never send or see one.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true}},
		safe(func(ctx context.Context, req *mcp.CallToolRequest, in core.ServiceSuggestInput) (*mcp.CallToolResult, any, error) {
			res, err := e.SuggestService(ctx, agentName(req), in)
			if err != nil {
				return callErr(err), nil, nil
			}
			waitForService(ctx, e, res, in.Wait)
			if res.Status == "pending" && o.AdminURL != "" {
				res.ReviewURL = o.AdminURL + "/#/proposal/" + res.ID
			}
			return text(res), nil, nil
		}))
	return s
}

// Options add OAuth to the /mcp handler. The zero value means agent keys only.
type Options struct {
	OAuth               auth.TokenVerifier // checks OAuth access tokens
	ResourceMetadataURL string             // sent in WWW-Authenticate on a 401
	UploadBase          string             // public base URL of this listener, for upload_url
	AdminURL            string             // public admin UI address, for review links; "" leaves them out
}

// Handler returns the /mcp handler with bearer auth.
func Handler(e *core.Engine, o Options) http.Handler {
	srv := newServer(e, o)
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return auth.RequireBearerToken(verifier(e.S, o.OAuth), &auth.RequireBearerTokenOptions{ResourceMetadataURL: o.ResourceMetadataURL})(h)
}
