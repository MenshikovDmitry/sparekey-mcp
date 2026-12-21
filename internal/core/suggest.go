package core

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// MaxSuggestPerCall caps how many paths one suggest_paths call may send.
const MaxSuggestPerCall = 50

// SuggestItem is one path an agent proposes. It is only a proposal: it never
// becomes a rule unless the user approves it in the admin UI.
type SuggestItem struct {
	Method  string `json:"method" jsonschema:"GET, POST, PUT, PATCH or DELETE"`
	Path    string `json:"path" jsonschema:"path below the service base URL, e.g. /repos/{owner}/{repo}/issues; use {name} for variable segments. For APIs that pick the operation by query parameter, add those after ?, e.g. /webapi/entry.cgi?api=SYNO.FileStation.List&method=list (* = any value)"`
	Note    string `json:"note,omitempty" jsonschema:"what the endpoint does, plus anything not obvious for calling it (params, content type, example body), max 400 characters. Leave out when obvious. On a path you can already call it replaces that path's note, no review needed"`
	Purpose string `json:"purpose,omitempty" jsonschema:"what you need it for, in plain words for the person reviewing it, e.g. 'read open issues to write the weekly summary' (max 200 characters)"`
}

type SuggestInput struct {
	Service string        `json:"service" jsonschema:"service name from list_services"`
	Paths   []SuggestItem `json:"paths" jsonschema:"endpoints you know this API has (max 50 per call)"`
}

type SuggestSkip struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type SuggestResult struct {
	Service   string        `json:"service"`
	Added     int           `json:"added"`
	Noted     int           `json:"notes_saved,omitempty"` // notes on paths already allowed
	Pending   int           `json:"-"`                     // added now or already waiting: worth a review link
	ReviewURL string        `json:"review_url,omitempty"`
	Skipped   []SuggestSkip `json:"skipped,omitempty"`
	Message   string        `json:"message"`
}

// CleanNote tidies agent-written text for display: no control characters,
// single spaces, at most 200 characters.
func CleanNote(s string) string { return cleanNote(s) }

func cleanNote(s string) string { return cleanText(s, 200) }

// CleanPathNote tidies a path note the same way, up to store.MaxNoteLen.
func CleanPathNote(s string) string { return cleanText(s, store.MaxNoteLen) }

func cleanText(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

var templateSeg = regexp.MustCompile(`^\{[A-Za-z0-9_-]{1,64}\}$`)

// suggestPath validates a proposed path: a concrete path or a template with
// {name} segments; no globs.
func suggestPath(p string) (string, error) {
	if len(p) > 300 {
		return "", fmt.Errorf("path too long")
	}
	if err := rules.ValidatePattern(p); err != nil {
		return "", err
	}
	segs := rules.Segments(p)
	for _, seg := range segs {
		if seg == "*" || seg == "**" {
			return "", fmt.Errorf("wildcards are not allowed; list concrete endpoints, using {name} for variable parts")
		}
	}
	if len(segs) == 0 || strings.HasPrefix(segs[0], "{") {
		return "", fmt.Errorf("the first path segment must be literal (e.g. /repos/{owner}), not a {variable}")
	}
	// A {name} must be a whole segment; check the rest as a concrete path.
	concrete := make([]string, len(segs))
	for i, seg := range segs {
		if strings.ContainsAny(seg, "{}") {
			if !templateSeg.MatchString(seg) {
				return "", fmt.Errorf("segment %q: a {name} must be a whole segment of letters, digits, _ or -", seg)
			}
			concrete[i] = "x"
		} else {
			concrete[i] = seg
		}
	}
	if _, err := rules.Canonical("/" + strings.Join(concrete, "/")); err != nil {
		return "", err
	}
	return p, nil
}

// Suggest records proposed endpoints for review. It cannot create or change rules.
func (e *Engine) Suggest(ctx context.Context, agent string, in SuggestInput) (*SuggestResult, error) {
	a := &store.Audit{OwnerID: Owner(ctx), Agent: agent, AgentID: caller(ctx), Service: in.Service, Method: "SUGGEST", Decision: "suggest"}
	svc, err := e.Service(ctx, in.Service)
	if err != nil {
		return nil, err
	}
	if svc == nil {
		a.Decision, a.Error = "deny", "unknown service"
		e.S.AddAudit(a)
		return nil, &Denied{fmt.Sprintf("unknown service %q (call list_services)", in.Service)}
	}
	if len(in.Paths) == 0 {
		return nil, &Denied{"paths is empty"}
	}
	if len(in.Paths) > MaxSuggestPerCall {
		return nil, &Denied{fmt.Sprintf("at most %d paths per call; split them into several calls", MaxSuggestPerCall)}
	}
	dc, err := e.decider(ctx, svc)
	if err != nil {
		return nil, err
	}
	res := &SuggestResult{Service: svc.Name}
	var ok []store.Suggested
	seen := map[string]bool{}
	declined := map[string]bool{}
	if dl, err := e.S.DeclinedList(svc.ID); err == nil {
		for _, x := range dl {
			declined[x.Method+" "+x.Path] = true
		}
	}
	for _, x := range in.Paths {
		m, err := rules.NormMethod(x.Method)
		if err != nil {
			res.Skipped = append(res.Skipped, SuggestSkip{x.Method, x.Path, err.Error()})
			continue
		}
		p, err := suggestPath(x.Path)
		if err != nil {
			res.Skipped = append(res.Skipped, SuggestSkip{m, x.Path, err.Error()})
			continue
		}
		if seen[m+" "+p] {
			continue
		}
		seen[m+" "+p] = true
		if path, _ := rules.Split(p); proxy.LoginPath(svc, path) {
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, loginPathWhy})
			continue
		}
		if r, byKey := dc.decide(m, p); r != nil && (r.Effect == rules.Ask || r.Effect == rules.Allow) {
			// A note on a path the caller may use already needs no review:
			// it changes nothing about what is allowed.
			if note := CleanPathNote(x.Note); note != "" {
				if err := e.S.SetPathNote(svc.ID, m, p, note, cmp.Or(agent, "an agent")); err != nil {
					res.Skipped = append(res.Skipped, SuggestSkip{m, p, "note not saved: " + err.Error()})
				} else {
					res.Noted++
				}
				continue
			}
			why := "already allowed"
			if r.Effect == rules.Ask {
				why = "already allowed with the user's approval for each call; just call it"
			}
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, why})
			continue
		} else if ExplicitDeny(r) {
			why := "the user explicitly denied this; ask them directly if you really need it"
			if byKey {
				why = "the user explicitly denied this for this agent key; ask them directly if you really need it"
			}
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, why})
			continue
		}
		if declined[m+" "+p] {
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, "the user declined this recently; if you really need it, ask them: they can press Allow again under Declined recently on the service's page"})
			continue
		}
		ok = append(ok, store.Suggested{Method: m, Path: p, Note: CleanPathNote(x.Note), Purpose: cleanNote(x.Purpose)})
	}
	added, full, err := e.S.AddSuggested(svc.ID, agent, KeyID(ctx), ok)
	if err != nil {
		return nil, err
	}
	res.Added = added
	if added > 0 {
		e.notify(Owner(ctx), Note{Kind: "suggestion", Title: fmt.Sprintf("%s suggests %d path(s) on %s", agent, added, svc.Name), Body: ok[0].Method + " " + ok[0].Path, Tag: "sug-" + svc.ID, URL: "/#/service/" + svc.ID})
	}
	res.Pending = len(ok)
	if full {
		res.Pending = added
	}
	if dup := len(ok) - added; dup > 0 && !full {
		res.Skipped = append(res.Skipped, SuggestSkip{"", "", fmt.Sprintf("%d already waiting for review", dup)})
	}
	if full {
		res.Skipped = append(res.Skipped, SuggestSkip{"", "", fmt.Sprintf("review queue for this service is full (%d); the user needs to review it first", store.MaxSuggested)})
	}
	if res.Noted > 0 && len(ok) == 0 {
		res.Message = "Notes saved; search shows them. Nothing needed review."
		a.Rule = fmt.Sprintf("notes %d", res.Noted)
		e.S.AddAudit(a)
		return res, nil
	}
	res.Message = "Suggestions are not permissions. The user allows or declines each path in the sparekey UI. search shows what is still pending_user_review and what was declined_by_user; search with wait=25 waits for the review. Do not call a path until search lists it."
	if res.Pending > 0 {
		res.Message = "Suggestions are not permissions. Send the user review_url: they allow or decline each path there (writes are allowed as ask: each call then needs their OK). " + strings.TrimPrefix(res.Message, "Suggestions are not permissions. The user allows or declines each path in the sparekey UI. ")
	}
	first := ""
	if len(ok) > 0 {
		first = ok[0].Method + " " + ok[0].Path
	}
	a.Path = first
	a.Rule = fmt.Sprintf("added %d of %d", added, len(in.Paths))
	if res.Noted > 0 {
		a.Rule += fmt.Sprintf(", notes %d", res.Noted)
	}
	e.S.AddAudit(a)
	return res, nil
}

// ServiceSuggestInput is a service an agent proposes. It is only a proposal:
// the user creates the service, and sets its credentials, in the admin UI.
type ServiceSuggestInput struct {
	Name           string        `json:"name" jsonschema:"short service name: lowercase a-z, 0-9, - or _ (max 40)"`
	BaseURL        string        `json:"base_url,omitempty" jsonschema:"the API's base URL, e.g. https://git.example.com/api/v1 (needed to propose; leave out to check on an earlier proposal)"`
	AuthType       string        `json:"auth_type,omitempty" jsonschema:"how the API authenticates: bearer (Authorization: Bearer <token>), header (a custom header such as X-API-Key: <token>; give auth_name and auth_prefix), query (?<auth_name>=<token>), basic (username and password), oauth2 (client credentials: client ID and secret swapped for a token at token_url), github_app (a GitHub App: app ID, installation ID and private key, swapped for an installation token at the base URL), session (username and password posted to a login endpoint; give login) or none"`
	AuthName       string        `json:"auth_name,omitempty" jsonschema:"header: the header name (e.g. X-API-Key, PRIVATE-TOKEN); query: the parameter name (e.g. api_key)"`
	AuthPrefix     string        `json:"auth_prefix,omitempty" jsonschema:"header: text before the token in the header value, e.g. 'Token ' (often empty)"`
	TokenURL       string        `json:"token_url,omitempty" jsonschema:"oauth2: the token endpoint, e.g. https://git.example.com/oauth/token (on the base URL's host where possible)"`
	TokenScope     string        `json:"token_scope,omitempty" jsonschema:"oauth2: space separated scopes to request; ask for everything the API offers (sparekey's rules are the real limit), e.g. 'public read write upload'"`
	TokenAuth      string        `json:"token_auth,omitempty" jsonschema:"oauth2: how the client ID and secret are sent to token_url: basic (HTTP basic, the default) or body (form fields)"`
	DefaultHeaders []string      `json:"default_headers,omitempty" jsonschema:"headers the API needs on every call, as 'Name: value', e.g. 'Accept: application/json' (no credentials; max 10)"`
	SpecURL        string        `json:"spec_url,omitempty" jsonschema:"URL of the API's OpenAPI or Swagger JSON, if it publishes one; sparekey imports it so search lists every endpoint"`
	Login          *store.Login  `json:"login,omitempty" jsonschema:"session: how to log in. method, path (below base_url), body with {{username}} and {{password}} inside strings, body_type json|form, token_from json|cookie|header, token_key, send_as header|cookie|query, send_name, send_value (e.g. 'Bearer {{token}}')"`
	Description    string        `json:"description,omitempty" jsonschema:"what the service is, in a few words"`
	DocsURL        string        `json:"docs_url,omitempty" jsonschema:"link to the API docs or OpenAPI spec, if you know one"`
	Note           string        `json:"note,omitempty" jsonschema:"anything else that helps the user set it up, e.g. how its login works (max 200 characters)"`
	KeyHelp        string        `json:"key_help,omitempty" jsonschema:"where the user gets the key, token or password, in plain steps for a non-technical person, e.g. 'In Gitea: your avatar > Settings > Applications > Generate Token, tick read and write for repository' (max 200 characters); shown next to the box they paste it into"`
	KeyURL         string        `json:"key_url,omitempty" jsonschema:"the page in the app where the user creates that key, if you know it, e.g. https://git.example.com/user/settings/applications"`
	Purpose        string        `json:"purpose,omitempty" jsonschema:"what you need this API for, in plain words for the person reviewing it, e.g. 'track my 3D print models and tag new uploads' (max 200 characters)"`
	Paths          []SuggestItem `json:"paths,omitempty" jsonschema:"endpoints you need (max 50), as in suggest_paths"`
	Wait           int           `json:"wait,omitempty" jsonschema:"seconds (max 25) to wait for the user to review it before answering"`
}

type ServiceSuggestResult struct {
	ID        string        `json:"-"`
	Name      string        `json:"name"`
	Status    string        `json:"status"`
	ReviewURL string        `json:"review_url,omitempty"`
	Paths     int           `json:"paths,omitempty"`
	Skipped   []SuggestSkip `json:"skipped,omitempty"`
	Message   string        `json:"message"`
}

var suggestAuth = map[string]bool{"": true, "bearer": true, "header": true, "query": true, "basic": true, "oauth2": true, "github_app": true, "session": true, "none": true}

// suggestURL checks a proposed http(s) URL: absolute, no credentials, no
// fragment. It is shown to the user and used only once they accept it.
func suggestURL(raw string, query bool) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 300 || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Fragment != "" || (!query && u.RawQuery != "") ||
		strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", fmt.Errorf("must be an absolute http(s) URL with no user, password or #fragment")
	}
	return raw, nil
}

// SuggestService records a proposed service for the user to review. It
// creates nothing: no service, rule or credential.
func (e *Engine) SuggestService(ctx context.Context, agent string, in ServiceSuggestInput) (*ServiceSuggestResult, error) {
	owner := Owner(ctx)
	name := strings.ToLower(strings.TrimSpace(in.Name))
	if !store.ValidName(name) {
		return nil, &Denied{"name: 1-40 characters of a-z, 0-9, - or _"}
	}
	if svc, _ := e.S.Service(owner, name); svc != nil {
		if ok, _ := e.Visible(ctx, svc); !ok {
			return nil, &Denied{fmt.Sprintf("a service named %q already exists but this agent key can't use it; ask the user", name)}
		}
		msg := "This service exists; use it as usual (search shows what is allowed). Propose more endpoints with suggest_paths."
		if b := strings.TrimSpace(in.BaseURL); b != "" && strings.TrimRight(b, "/") != strings.TrimRight(svc.BaseURL, "/") {
			if store.Origin(b) != store.Origin(svc.BaseURL) {
				msg = "This service exists with base URL " + svc.BaseURL + ". Its host can't change: propose a new service under another name for the new address."
			} else {
				msg = "This service exists with base URL " + svc.BaseURL + "; a proposal can't change it. The user can change the path in the service's settings."
			}
		}
		return &ServiceSuggestResult{Name: name, Status: "created", Message: msg}, nil
	}
	if strings.TrimSpace(in.BaseURL) == "" {
		st, id := e.S.SuggestedServiceStatus(owner, name)
		res := &ServiceSuggestResult{ID: id, Name: name, Status: st}
		switch st {
		case "pending":
			res.Message = "Still waiting for the user's review. Show the user review_url (if given)."
		case "declined":
			res.Message = "The user declined a service with this name recently. If you really need it, ask them: they can press Review again next to it on the Services page."
		default:
			return nil, &Denied{fmt.Sprintf("no proposal named %q; to propose one, give base_url too", name)}
		}
		return res, nil
	}
	base, err := suggestURL(in.BaseURL, false)
	if err != nil {
		return nil, &Denied{"base_url " + err.Error() + " or ?query"}
	}
	if loopbackHost(base) && (e.P == nil || !e.P.AllowLoopback) {
		return nil, &Denied{"base_url points at localhost, which from sparekey is its own machine and always blocked. Use the address the app has on the network: its LAN IP (e.g. 192.168.1.20) or host name. If the user only knows localhost, ask what computer the app runs on, or find its network address"}
	}
	docs := ""
	if in.DocsURL != "" {
		if docs, err = suggestURL(in.DocsURL, true); err != nil {
			return nil, &Denied{"docs_url " + err.Error()}
		}
	}
	at := strings.ToLower(strings.TrimSpace(in.AuthType))
	if !suggestAuth[at] {
		return nil, &Denied{"auth_type must be bearer, header, query, basic, oauth2, github_app, session or none (or left out)"}
	}
	settings, err := suggestSettings(in, base, at)
	if err != nil {
		return nil, err
	}
	if len(in.Paths) > MaxSuggestPerCall {
		return nil, &Denied{fmt.Sprintf("at most %d paths; suggest the rest with suggest_paths once the service exists", MaxSuggestPerCall)}
	}
	res := &ServiceSuggestResult{Name: name}
	x := &store.SuggestedService{OwnerID: owner, Name: name, Description: cleanNote(in.Description), BaseURL: base, AuthType: at, DocsURL: docs,
		Note: cleanNote(in.Note), Purpose: cleanNote(in.Purpose), Agent: agent, KeyID: KeyID(ctx), Paths: []store.Suggested{}, Settings: settings}
	seen := map[string]bool{}
	for _, p := range in.Paths {
		m, err := rules.NormMethod(p.Method)
		if err != nil {
			res.Skipped = append(res.Skipped, SuggestSkip{p.Method, p.Path, err.Error()})
			continue
		}
		path, err := suggestPath(p.Path)
		if err != nil {
			res.Skipped = append(res.Skipped, SuggestSkip{m, p.Path, err.Error()})
			continue
		}
		if !seen[m+" "+path] {
			seen[m+" "+path] = true
			x.Paths = append(x.Paths, store.Suggested{Method: m, Path: path, Note: CleanPathNote(p.Note), Purpose: cleanNote(p.Purpose), Agent: agent, KeyID: KeyID(ctx)})
		}
	}
	res.Status, err = e.S.AddSuggestedService(x)
	if err != nil {
		return nil, err
	}
	res.ID = x.ID
	switch res.Status {
	case "added":
		res.Status, res.Paths = "pending", len(x.Paths)
		e.notify(owner, Note{Kind: "suggestion", Title: agent + " proposes a new service", Body: name + " at " + base, Tag: "sugsvc-" + name, URL: "/#/proposal/" + x.ID})
		res.Message = "Proposed; nothing exists yet. Send the user review_url and say where to get the key (your key_help): on that page they paste it and press Save and check. Next they press Allow or Ask on each of your paths (Ask: each call waits for their OK; it is the suggested choice for POST, PUT, PATCH, DELETE). Then call suggest_service with just the name and wait=25 until status is created."

	case "pending":
		res.Message = "A proposal with this name is already waiting for the user's review; it was left as it was. Show the user review_url (if given)."
	case "declined":
		res.Message = "The user declined a service with this name recently. If you really need it, ask them: they can press Review again next to it on the Services page."
	case "full":
		res.Message = fmt.Sprintf("The user has %d proposed services waiting for review; ask them to review those first.", store.MaxSuggestedServices)
	}
	e.S.AddAudit(&store.Audit{OwnerID: owner, Agent: agent, AgentID: caller(ctx), Service: name, Method: "SUGGEST", Path: base, Decision: "suggest", Rule: "service " + res.Status})
	return res, nil
}

// suggestSettings checks the non-secret settings of a proposal. They only
// fill in the user's form; the user sees them and saves the service.
func suggestSettings(in ServiceSuggestInput, base, at string) (*store.SuggestedSettings, error) {
	x := &store.SuggestedSettings{AuthName: strings.TrimSpace(in.AuthName), AuthPrefix: in.AuthPrefix, TokenScope: strings.TrimSpace(in.TokenScope),
		TokenAuth: strings.ToLower(strings.TrimSpace(in.TokenAuth)), DefaultHeaders: in.DefaultHeaders, Login: in.Login, KeyHelp: cleanNote(in.KeyHelp)}
	if len(x.AuthName) > 100 || len(x.AuthPrefix) > 40 || len(x.TokenScope) > 1000 {
		return nil, &Denied{"auth_name, auth_prefix or token_scope is too long"}
	}
	probe := &store.Service{BaseURL: base, AuthType: at, AuthName: x.AuthName, TokenScope: x.TokenScope, TokenAuth: x.TokenAuth,
		DefaultHeaders: append([]string{}, x.DefaultHeaders...), Login: x.Login, AllowHTTP: true}
	if err := proxy.ValidateDefaultHeaders(probe); err != nil {
		return nil, &Denied{err.Error()}
	}
	x.DefaultHeaders = probe.DefaultHeaders
	if in.TokenURL != "" {
		tu, err := suggestURL(in.TokenURL, true)
		if err != nil {
			return nil, &Denied{"token_url " + err.Error()}
		}
		probe.TokenURL = tu
		if err := proxy.ValidateTokenSettings(probe); err != nil {
			return nil, &Denied{err.Error()}
		}
		x.TokenURL = tu
		b, _ := url.Parse(base)
		t, _ := url.Parse(tu)
		x.TokenURLForeign = b == nil || t == nil || !strings.EqualFold(b.Host, t.Host)
	}
	if in.KeyURL != "" {
		ku, err := suggestURL(in.KeyURL, true)
		if err != nil {
			return nil, &Denied{"key_url " + err.Error()}
		}
		x.KeyURL = ku
	}
	if in.SpecURL != "" {
		su, err := suggestURL(in.SpecURL, true)
		if err != nil {
			return nil, &Denied{"spec_url " + err.Error()}
		}
		x.SpecURL = su
	}
	if x.Login != nil {
		if at != "session" {
			return nil, &Denied{"login applies to auth_type session only"}
		}
		if err := proxy.ValidateLogin(probe); err != nil {
			return nil, &Denied{"login: " + err.Error()}
		}
		x.Login = probe.Login
	}
	if x.AuthName == "" && x.AuthPrefix == "" && x.TokenURL == "" && x.TokenScope == "" && x.TokenAuth == "" &&
		len(x.DefaultHeaders) == 0 && x.SpecURL == "" && x.Login == nil && x.KeyHelp == "" && x.KeyURL == "" {
		return nil, nil
	}
	return x, nil
}

// loopbackHost says whether rawURL points at localhost: from sparekey that
// is sparekey's own machine or container, rarely what the user meant.
func loopbackHost(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	h := u.Hostname()
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
