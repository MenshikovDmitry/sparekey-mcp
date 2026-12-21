// Package core ties the store, encryption, rules and upstream proxy together.
package core

import (
	"context"
	"crypto/ecdh"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

type Engine struct {
	S         *store.Store
	KEK       *seal.KEK
	Box       *seal.Box
	Transport *ecdh.PrivateKey
	P         *proxy.Proxy
	// Notify, if set, tells a user about a call waiting for approval or a
	// new suggestion (browser push). It runs on its own goroutine.
	Notify func(owner string, n Note)
	// AdminURL is the admin UI as browsers see it; "" leaves links to it
	// out of agent answers.
	AdminURL string

	appr approvals
}

type ownerKey struct{}

// WithOwner marks ctx as acting for user id: the admin session's user, or
// the user an agent key or OAuth token belongs to.
func WithOwner(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ownerKey{}, id)
}

// Owner is the user ctx acts for, "" if none (which matches nothing).
func Owner(ctx context.Context) string {
	id, _ := ctx.Value(ownerKey{}).(string)
	return id
}

type keyKey struct{}

// WithKey marks ctx as a call made with agent key id, whose own limits then
// apply. OAuth grants and admin actions carry no key and see every service.
func WithKey(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, keyKey{}, id)
}

// KeyID is the agent key ctx acts with, "" for none.
func KeyID(ctx context.Context) string {
	id, _ := ctx.Value(keyKey{}).(string)
	return id
}

type limitKey struct{}

// Limit narrows a connection beyond the rules: an OAuth sign-in limited on
// the consent screen, or a read-only agent key. The zero value limits nothing.
type Limit struct {
	Services []string // service ids; nil means every service
	ReadOnly bool     // only GET and HEAD
}

// WithLimit marks ctx as acting under l.
func WithLimit(ctx context.Context, l Limit) context.Context {
	return context.WithValue(ctx, limitKey{}, l)
}

// LimitOf is the limit on ctx.
func LimitOf(ctx context.Context) Limit {
	l, _ := ctx.Value(limitKey{}).(Limit)
	return l
}

// ReadMethod reports whether m only reads.
func ReadMethod(m string) bool {
	m = strings.ToUpper(m)
	return m == "GET" || m == "HEAD"
}

// link is a page of the admin UI as the user's browser reaches it, or "".
func (e *Engine) link(page string) string {
	if e.AdminURL == "" {
		return ""
	}
	return strings.TrimRight(e.AdminURL, "/") + page
}

// Service finds a service of ctx's owner by name or id, as the agent key on
// ctx sees it: a service outside the key's list does not exist for it.
func (e *Engine) Service(ctx context.Context, nameOrID string) (*store.Service, error) {
	svc, err := e.S.Service(Owner(ctx), nameOrID)
	if err != nil || svc == nil {
		return nil, err
	}
	if ok, err := e.Visible(ctx, svc); !ok || err != nil {
		return nil, err
	}
	return svc, nil
}

// Visible reports whether the agent key on ctx may see svc.
func (e *Engine) Visible(ctx context.Context, svc *store.Service) (bool, error) {
	if l := LimitOf(ctx); l.Services != nil && !slices.Contains(l.Services, svc.ID) {
		return false, nil
	}
	k := KeyID(ctx)
	if k == "" {
		return true, nil
	}
	return e.S.KeySees(k, svc.ID)
}

// Services lists ctx's owner's services the agent key on ctx may see.
func (e *Engine) Services(ctx context.Context) ([]*store.Service, error) {
	all, err := e.S.Services(Owner(ctx))
	if err != nil || (KeyID(ctx) == "" && LimitOf(ctx).Services == nil) {
		return all, err
	}
	var out []*store.Service
	for _, v := range all {
		if ok, _ := e.Visible(ctx, v); ok {
			out = append(out, v)
		}
	}
	return out, nil
}

// decider decides calls on one service for ctx: the user's service rules
// are the ceiling, and the agent key's own rules, if any, only narrow them.
type decider struct {
	svc, key []rules.Rule
	keyAllow bool // the key has allow rules here: anything else is denied for it
	readOnly bool // the connection may only read
	off      bool // the user switched the service off: everything is denied
	fold     bool
	service  *store.Service
}

func (e *Engine) decider(ctx context.Context, svc *store.Service) (*decider, error) {
	rs, err := e.S.Rules(svc.ID)
	if err != nil {
		return nil, err
	}
	d := &decider{svc: rs, fold: svc.CaseInsensitive, service: svc, readOnly: LimitOf(ctx).ReadOnly, off: svc.Off != 0}
	if k := KeyID(ctx); k != "" {
		if d.key, err = e.S.KeyRules(svc.ID, k); err != nil {
			return nil, err
		}
		for _, r := range d.key {
			if r.Effect == rules.Allow {
				d.keyAllow = true
			}
		}
	}
	return d, nil
}

// decide returns the deciding rule (nil: default deny) and whether the
// key's own rules are what denied it. A key's ask rule turns what the
// service allows into ask; it never opens what the service denies.
func (d *decider) decide(m, p string) (*rules.Rule, bool) {
	// The login endpoint takes the real password: no rule can open it.
	// A switched-off service opens nothing either.
	if path, _ := rules.Split(p); d.off || d.service != nil && proxy.LoginPath(d.service, path) {
		return nil, false
	}
	var kr *rules.Rule
	if len(d.key) > 0 {
		kr = rules.Decide(d.key, m, p, d.fold)
		if kr != nil && kr.Effect == rules.Deny {
			return kr, true
		}
		if kr == nil && d.keyAllow {
			return nil, true
		}
	}
	r := rules.Decide(d.svc, m, p, d.fold)
	if kr != nil && kr.Effect == rules.Ask && r != nil && r.Effect == rules.Allow {
		return kr, false
	}
	return r, false
}

// isKeyRule reports whether r is one of the key's own rules.
func (d *decider) isKeyRule(r *rules.Rule) bool {
	for i := range d.key {
		if r == &d.key[i] {
			return true
		}
	}
	return false
}

func (d *decider) allowed(m, p string) bool {
	return d.effect(m, p) == rules.Allow
}

// permitted reports whether a call may go through, at once or once the
// user approves it.
func (d *decider) permitted(m, p string) bool {
	e := d.effect(m, p)
	return e == rules.Allow || e == rules.Ask
}

// effect is what happens to a call: allow, ask or deny.
func (d *decider) effect(m, p string) rules.Effect {
	if d.readOnly && !ReadMethod(m) {
		return rules.Deny
	}
	r, _ := d.decide(m, p)
	if r == nil {
		return rules.Deny
	}
	return r.Effect
}

const sentinel = "sparekey-sentinel"

// New loads (or creates on first run) the data key and checks the master key.
func New(s *store.Store, kek *seal.KEK) (*Engine, error) {
	dekID, _ := s.GetMeta("dek_id")
	var dek []byte
	if dekID == "" {
		dekID = store.NewID()
		wrapped, d := kek.NewDEK(dekID)
		dek = d
		box := seal.NewBox(dekID, dek)
		for k, v := range map[string]string{"dek_id": dekID, "dek_wrapped": wrapped, "dek_kek_id": kek.ID,
			"sentinel": box.Seal(seal.Ctx{Table: "meta", Row: "sentinel", Col: "v"}, []byte(sentinel))} {
			if err := s.SetMeta(k, v); err != nil {
				return nil, err
			}
		}
	} else {
		kekID, _ := s.GetMeta("dek_kek_id")
		if kekID != kek.ID {
			return nil, fmt.Errorf("master key mismatch: database was sealed with key %s, got %s", kekID, kek.ID)
		}
		wrapped, _ := s.GetMeta("dek_wrapped")
		var err error
		if dek, err = kek.UnwrapDEK(dekID, wrapped); err != nil {
			return nil, err
		}
	}
	box := seal.NewBox(dekID, dek)
	sv, _ := s.GetMeta("sentinel")
	if p, err := box.Open(seal.Ctx{Table: "meta", Row: "sentinel", Col: "v"}, sv); err != nil || string(p) != sentinel {
		return nil, errors.New("sentinel check failed: wrong master key or tampered database")
	}
	return &Engine{S: s, KEK: kek, Box: box, Transport: kek.TransportKey(), P: proxy.New()}, nil
}

var SecretFields = map[string][]string{
	"bearer": {"token"}, "header": {"token"}, "query": {"token"}, "basic": {"username", "password"},
	"oauth2": {"client_id", "client_secret"}, "session": {"password"}, "none": {},
	"github_app": {"app_id", "installation_id", "private_key"},
}

// OptionalSecretFields may be set but aren't required.
var OptionalSecretFields = map[string][]string{"session": {"username"}}

// ctx binds a sealed credential to its owner, row and field, so a value
// copied to another user's or service's row won't open.
func (e *Engine) ctx(svc *store.Service, rowID, field string) seal.Ctx {
	return seal.Ctx{Owner: svc.OwnerID, Table: "credentials", Row: rowID, Col: field}
}

// SetSecret seals and stores one credential field.
func (e *Engine) SetSecret(svc *store.Service, field string, plain []byte) error {
	ok := false
	for _, f := range append(SecretFields[svc.AuthType], OptionalSecretFields[svc.AuthType]...) {
		ok = ok || f == field
	}
	if !ok {
		return fmt.Errorf("auth type %s has no field %q", svc.AuthType, field)
	}
	id, _, err := e.S.CredentialRowID(svc.ID, field)
	if err != nil {
		return err
	}
	return e.S.PutCredential(svc.OwnerID, svc.ID, id, field, e.Box.Seal(e.ctx(svc, id, field), plain))
}

var errNoSecret = errors.New("credential not set")

func (e *Engine) secrets(svc *store.Service) (proxy.Secrets, error) {
	cs, err := e.S.Credentials(svc.ID)
	if err != nil {
		return nil, err
	}
	out := proxy.Secrets{}
	for _, c := range cs {
		p, err := e.Box.Open(e.ctx(svc, c.ID, c.Field), c.CT)
		if err != nil {
			return nil, fmt.Errorf("credential %s: %w", c.Field, err)
		}
		out[c.Field] = string(p)
	}
	for _, f := range SecretFields[svc.AuthType] {
		if out[f] == "" {
			return nil, fmt.Errorf("service %s has no %s set: %w", svc.Name, f, errNoSecret)
		}
	}
	return out, nil
}

// CallInput is what the agent sends through http_get or http_write.
type CallInput struct {
	Service string            `json:"service" jsonschema:"service name from list_services"`
	Method  string            `json:"method" jsonschema:"GET, HEAD, POST, PUT, PATCH or DELETE"`
	Path    string            `json:"path" jsonschema:"path relative to the service base URL, starting with /; percent-encode special characters; no query string"`
	Query   map[string]any    `json:"query,omitempty" jsonschema:"query parameters; values are strings, numbers, booleans or arrays of them"`
	Headers map[string]string `json:"headers,omitempty" jsonschema:"optional headers (Accept, Content-Type, If-Match and a few others); auth headers are ignored"`
	Body    any               `json:"body,omitempty" jsonschema:"request body: a JSON value, or a string sent as-is"`
	// Summary is the agent's plain description of the call, shown to the
	// user when it needs approval. It is not part of the call: a resend
	// with a different summary is the same call.
	Summary string `json:"summary,omitempty"`
	RawBody []byte `json:"-"` // a file body; replaces Body
	// FormNames lists the text fields of a multipart RawBody, so a rule's
	// query conditions can't be bypassed by sending the same name there.
	FormNames []string `json:"-"`
}

type Denied struct{ Msg string }

func (d *Denied) Error() string { return d.Msg }

func queryValues(q map[string]any) (map[string][]string, error) {
	out := map[string][]string{}
	for k, v := range q {
		switch t := v.(type) {
		case []any:
			for _, x := range t {
				s, err := scalar(x)
				if err != nil {
					return nil, fmt.Errorf("query %s: %w", k, err)
				}
				out[k] = append(out[k], s)
			}
		default:
			s, err := scalar(t)
			if err != nil {
				return nil, fmt.Errorf("query %s: %w", k, err)
			}
			out[k] = []string{s}
		}
	}
	return out, nil
}

func scalar(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	case float64, bool, json.Number, int, int64:
		return fmt.Sprint(t), nil
	case nil:
		return "", nil
	}
	return "", errors.New("values must be strings, numbers or booleans")
}

// redactQuery is the query as the audit log keeps it: the service's own
// credential parameter masked by name, plus anything named like a secret.
func redactQuery(q map[string][]string, svc *store.Service) string {
	authParam := ""
	if svc != nil && svc.AuthType == "query" {
		authParam = svc.AuthName
	} else if svc != nil && svc.AuthType == "session" && svc.Login != nil && svc.Login.SendAs == "query" {
		authParam = svc.Login.SendName
	}
	var parts []string
	for k, vs := range q {
		l := strings.ToLower(k)
		for _, v := range vs {
			if (authParam != "" && strings.EqualFold(k, authParam)) || strings.Contains(l, "key") || strings.Contains(l, "token") || strings.Contains(l, "secret") || strings.Contains(l, "pass") || strings.Contains(l, "auth") || strings.Contains(l, "sig") {
				v = "***"
			}
			if r := []rune(v); len(r) > 80 {
				v = string(r[:80]) + "…"
			}
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, "&")
}

// loginPathWhy explains a refused login path: sparekey holds the session,
// so the agent must not sign in itself or ask for the path.
const loginPathWhy = "that is the service's login endpoint; sparekey signs in for you, and agents can never call it. Call the endpoint you need directly"

// Call runs one agent request: canonicalise, decide, audit, forward.
func (e *Engine) Call(ctx context.Context, agent string, in CallInput) (*proxy.Response, error) {
	start := time.Now()
	owner := Owner(ctx)
	a := &store.Audit{OwnerID: owner, Agent: agent, AgentID: caller(ctx), Service: in.Service, Method: strings.ToUpper(in.Method), Path: in.Path}
	fail := func(decision string, err error) (*proxy.Response, error) {
		a.Decision, a.Error, a.DurationMS = decision, err.Error(), time.Since(start).Milliseconds()
		e.S.AddAudit(a)
		return nil, err
	}
	svc, err := e.Service(ctx, in.Service)
	if err != nil {
		return fail("error", err)
	}
	if svc == nil {
		return fail("deny", &Denied{fmt.Sprintf("unknown service %q (call list_services)", in.Service)})
	}
	m, err := rules.NormMethod(in.Method)
	if err != nil {
		return fail("deny", &Denied{err.Error()})
	}
	p, err := rules.Canonical(in.Path)
	if err != nil {
		return fail("deny", &Denied{"path rejected: " + err.Error()})
	}
	q, err := queryValues(in.Query)
	if err != nil {
		return fail("deny", &Denied{err.Error()})
	}
	a.Query = redactQuery(q, svc)
	if svc.Off != 0 {
		return fail("deny", &Denied{fmt.Sprintf("sparekey: %s is switched off: the user turned it off in the sparekey UI, so no call goes through. Tell the user if you need it on; retrying or suggesting paths won't help.", svc.Name)})
	}
	dc, err := e.decider(ctx, svc)
	if err != nil {
		return fail("error", err)
	}
	if dc.readOnly && !ReadMethod(m) {
		return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is blocked: this connection is read-only (the user chose that when they connected it). Only GET and HEAD work; do not propose writes with suggest_paths.", strings.ToUpper(in.Method), p, svc.Name)})
	}
	if proxy.LoginPath(svc, p) {
		return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is blocked: %s.", strings.ToUpper(in.Method), p, svc.Name, loginPathWhy)})
	}
	if store.Expired(svc.CredExpires) {
		return fail("deny", &Denied{fmt.Sprintf("sparekey: the credential the user stored for %s expired on %s, so sparekey no longer uses it. Ask the user to renew it in the sparekey UI; retrying won't help.", svc.Name, time.UnixMilli(svc.CredExpires).UTC().Format("2006-01-02 15:04 UTC"))})
	}
	var body []byte
	switch b := in.Body.(type) {
	case nil:
	case string:
		body = []byte(b)
	default:
		body, _ = json.Marshal(b)
	}
	if in.RawBody != nil {
		body = in.RawBody
	}
	pq := withQuery(p, q)
	r, byKey := dc.decide(m, pq)
	if name := dc.bodySetsCond(m, pq, body, in.RawBody != nil, in.FormNames); name != "" {
		return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is blocked: the rules check the query parameter %q, so send it only in query, not in the body or form.", strings.ToUpper(in.Method), p, svc.Name, name)})
	}
	approved := false
	if r != nil && r.Effect == rules.Ask {
		a.Rule = "ask: " + r.Method + " " + r.Pattern
		if byKey {
			a.Rule = "key " + a.Rule
		}
		cl := caller(ctx)
		var scrub func(string) string
		if sec, err := e.secrets(svc); err == nil {
			scrub = proxy.NewRedactor(svc, sec).Func()
		}
		full, fullCut := bodyView(body, in.RawBody != nil, scrub)
		preview := bodyPreview(body, in.RawBody != nil, scrub)
		fromKey := dc.isKeyRule(r)
		digest := dc.digest()
		fp := fingerprint(owner, cl, svc.ID, m, p, q, in.Headers, body)
		tid := ""
		if !e.held(fp) {
			tid = e.useTimed(owner, cl, svc.ID, m, r, fromKey, digest)
		}
		res := askResult{run: tid != ""}
		if tid == "" {
			res = e.ask(owner, cl, fp, func() *Approval {
				x := &Approval{Agent: agent, Service: svc.Name, Method: m, Path: p, Query: a.Query, Body: preview, Rule: r.Method + " " + r.Pattern,
					Summary: CleanSummary(in.Summary), Purpose: r.Purpose,
					Truncated: fullCut || preview != full, FullCut: fullCut, svcID: svc.ID}
				x.Action, x.ActionFrom = describe(svc, m, p)
				x.alwaysPattern, x.CanAlways = alwaysPattern(p, q, r)
				x.CanAlways = x.CanAlways && !fromKey
				x.ruleMethod, x.rulePattern, x.fromKey, x.keyID, x.digest = r.Method, r.Pattern, fromKey, KeyID(ctx), digest
				if preview != full {
					x.BodyFull = full
				}
				return x
			})
		}
		switch {
		case res.err != nil:
			return fail("deny", res.err)
		case res.pending != nil:
			x := res.pending
			msg := fmt.Sprintf("sparekey: %s %s on %s needs the user's approval each time. It is waiting as %s until %s. Ask the user to approve it (send them approval_url if given), then call check_approval with this id (it can wait for the answer); once approved, send the exact same call again within %d minutes.",
				m, p, svc.Name, x.ID, time.UnixMilli(x.Expires).UTC().Format("15:04 UTC"), int(AskUseWithin/time.Minute))
			if x.Summary == "" && res.fresh && e.summaryHint(cl) {
				msg += ` The user sees it as "` + x.Action + `". If your http_write has a summary field, fill it in on calls that may need approval: what the call does in plain words, naming the thing (Delete the 3D model "Rabbit"). Clients with an older tool list may not show it yet.`
			}
			pa := &PendingApproval{ID: x.ID, State: x.State, Expires: time.UnixMilli(x.Expires), URL: e.link("/#/approvals/" + x.ID), Msg: msg}
			if !res.fresh {
				return nil, pa
			}
			n := approvalNote(x, a.Query != "", len(body) > 0)
			e.notify(owner, n)
			return fail("ask", pa)
		}
		approved = true
		if tid != "" {
			a.Rule += " (allowed for a while: " + tid + ")"
		} else {
			a.Rule += " (approved)"
		}
	}
	if !approved && (r == nil || r.Effect != rules.Allow) {
		e.S.Discover(svc.ID, m, p)
		if r != nil {
			a.Rule = r.Method + " " + r.Pattern
		}
		if byKey {
			a.Rule = "key: " + a.Rule
			if ExplicitDeny(r) {
				return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is blocked for this agent key: the user denied %s %s for it. Do not propose it with suggest_paths; if the task really needs it, tell the user why and let them decide.", strings.ToUpper(in.Method), p, svc.Name, r.Method, r.Pattern)})
			}
			if pend := e.pendingFor(svc, m, pq); pend != "" {
				return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is not allowed for this agent key yet: it is already waiting for the user's review (suggested as %s). Ask the user to approve it in the sparekey UI.", strings.ToUpper(in.Method), p, svc.Name, pend)})
			}
			return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is not allowed for this agent key: the user limited this key to a set of endpoints, and this is not one of them (search shows what the key may call).%s If you need it, propose it with suggest_paths (with a short note) and ask the user to approve it in the sparekey UI.", strings.ToUpper(in.Method), p, svc.Name, near(e.nearMiss(ctx, svc, dc, m, p)))})
		}
		if ExplicitDeny(r) {
			return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is blocked: the user explicitly denied %s %s. Do not propose it with suggest_paths; if the task really needs it, tell the user why and let them decide.", strings.ToUpper(in.Method), p, svc.Name, r.Method, r.Pattern)})
		}
		why := "no rule allows it (default deny)"
		if r != nil {
			why = fmt.Sprintf("only a broad rule (%s %s) covers it", r.Method, r.Pattern)
		}
		if pend := e.pendingFor(svc, m, pq); pend != "" {
			return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is not allowed yet: it is already waiting for the user's review (suggested as %s). Do not propose it again; ask the user to approve it in the sparekey UI.", strings.ToUpper(in.Method), p, svc.Name, pend)})
		}
		return fail("deny", &Denied{fmt.Sprintf("sparekey: %s %s on %s is not allowed yet: %s.%s If you need it, propose it with suggest_paths (with a short note) and ask the user to approve it in the sparekey UI.", strings.ToUpper(in.Method), p, svc.Name, why, near(e.nearMiss(ctx, svc, dc, m, p)))})
	}
	if !approved {
		a.Rule = r.Method + " " + r.Pattern
	}
	sec, err := e.secrets(svc)
	if err != nil {
		return fail("error", err)
	}
	// Belt and braces: the agent never has the secret, but if a value in
	// its query matches one anyway, the audit log must not keep it.
	a.Query, _ = proxy.NewRedactor(svc, sec).Apply(a.Query)
	resp, err := e.P.Do(ctx, svc, sec, proxy.Request{Method: strings.ToUpper(in.Method), Path: p, Query: q, Headers: in.Headers, Body: body, Large: in.RawBody != nil})
	if err != nil {
		return fail("error", fmt.Errorf("upstream: %w", err))
	}
	a.Decision, a.Status, a.RespBytes, a.DurationMS = "allow", resp.Status, resp.Bytes, time.Since(start).Milliseconds()
	if e.S.AddAudit(a) == nil {
		resp.AuditID = a.ID
	}
	resp.Note = e.trackNote(svc, m, pq, resp.Status)
	return resp, nil
}

// trackNote finds the path note covering a call and records whether the
// call worked, so search can say when a note may be out of date: 400, 415
// and 422 are the answers a wrong recipe (params, type, body) gives.
func (e *Engine) trackNote(svc *store.Service, method, pq string, status int) *store.PathNote {
	worked := status >= 200 && status < 300
	if !worked && status != 400 && status != 415 && status != 422 {
		return nil
	}
	notes, err := e.S.PathNotes(svc.ID)
	if err != nil || len(notes) == 0 {
		return nil
	}
	rs := make([]rules.Rule, len(notes))
	for i, n := range notes {
		rs[i] = rules.Rule{Method: n.Method, Pattern: n.Path, Effect: rules.Allow}
	}
	r := rules.Decide(rs, method, pq, svc.CaseInsensitive)
	if r == nil {
		return nil
	}
	n := notes[slices.IndexFunc(rs, func(x rules.Rule) bool { return x.Method == r.Method && x.Pattern == r.Pattern })]
	if worked {
		e.S.NoteWorked(svc.ID, n.Method, n.Path, n)
		n.Fails = 0
	} else {
		e.S.NoteFailed(svc.ID, n.Method, n.Path)
		n.Fails++
	}
	return &n
}

// FetchFile gets a file from a URL for use as a request body, with an audit
// row. Only the scheme, host and path go into the audit log.
func (e *Engine) FetchFile(ctx context.Context, agent, raw string) (*proxy.File, error) {
	start := time.Now()
	a := &store.Audit{OwnerID: Owner(ctx), Agent: agent, AgentID: caller(ctx), Service: "(file url)", Method: "GET", Path: raw}
	if u, err := url.Parse(raw); err == nil {
		a.Path = u.Scheme + "://" + u.Host + u.EscapedPath()
	}
	f, err := e.P.FetchFile(ctx, raw)
	a.DurationMS = time.Since(start).Milliseconds()
	if err != nil {
		a.Decision, a.Error = "error", err.Error()
		e.S.AddAudit(a)
		return nil, err
	}
	a.Decision, a.Status, a.RespBytes = "allow", 200, len(f.Data)
	e.S.AddAudit(a)
	return f, nil
}

// AllowedOp is one allowed operation, as search returns it.
type AllowedOp struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Summary string `json:"summary,omitempty"`
	Params  string `json:"params,omitempty"`
	Ask     bool   `json:"ask,omitempty"` // each call waits for the user's approval
}

// AllowedOps lists spec operations the rules allow; with no spec, the allow rules.
func (e *Engine) AllowedOps(ctx context.Context, svc *store.Service, prefix, method string) ([]AllowedOp, error) {
	if svc.Off != 0 {
		return nil, nil
	}
	dc, err := e.decider(ctx, svc)
	if err != nil {
		return nil, err
	}
	rs := dc.svc
	method = strings.ToUpper(method)
	var out []AllowedOp
	keep := func(m, p string) bool {
		return (prefix == "" || strings.HasPrefix(p, prefix)) && (method == "" || method == m) && !proxy.LoginPath(svc, p) &&
			(!dc.readOnly || ReadMethod(m) || m == "*")
	}
	if len(svc.Ops) > 0 {
		for _, op := range svc.Ops {
			if !keep(op.Method, op.Path) {
				continue
			}
			if ef := dc.effect(op.Method, op.Path); ef != rules.Deny {
				out = append(out, AllowedOp{op.Method, op.Path, op.Summary, op.Params, ef == rules.Ask})
			}
		}
		// Exact allow rules for endpoints the spec does not list (e.g. approved suggestions).
		inSpec := map[string]bool{}
		for _, op := range svc.Ops {
			inSpec[op.Method+" "+op.Path] = true
		}
		for _, r := range rs {
			if r.Effect == rules.Deny || r.Method == "*" || inSpec[r.Method+" "+r.Pattern] || strings.Contains(r.Pattern, "*") || !keep(r.Method, r.Pattern) {
				continue
			}
			if ef := dc.effect(r.Method, r.Pattern); ef != rules.Deny {
				out = append(out, AllowedOp{Method: r.Method, Path: r.Pattern, Summary: "allowed by rule (not in the API spec)", Ask: ef == rules.Ask})
			}
		}
		// A key's own exact allow rules inside a broader service rule, such as
		// GET /notes/1 under GET /notes/**, are what that key may call.
		listed := map[string]bool{}
		for _, o := range out {
			listed[o.Method+" "+o.Path] = true
		}
		for _, r := range dc.key {
			if r.Effect != rules.Allow || r.Method == "*" || strings.Contains(r.Pattern, "*") || listed[r.Method+" "+r.Pattern] || !keep(r.Method, r.Pattern) {
				continue
			}
			if dc.allowed(r.Method, r.Pattern) {
				listed[r.Method+" "+r.Pattern] = true
				out = append(out, AllowedOp{Method: r.Method, Path: r.Pattern, Summary: "allowed for this key"})
			}
		}
		return out, nil
	}
	for _, r := range rs {
		if r.Effect != rules.Deny && keep(r.Method, r.Pattern) && keyCovers(dc, r) {
			out = append(out, AllowedOp{Method: r.Method, Path: r.Pattern, Summary: "allowed by rule (no API spec imported)", Ask: r.Effect == rules.Ask || keyAsks(dc, r)})
		}
	}
	// With no spec, a key's own allow rules that sit inside a broader
	// service rule are what the key may call.
	for _, r := range dc.key {
		if r.Effect == rules.Allow && keep(r.Method, r.Pattern) && dc.allowed(r.Method, strings.ReplaceAll(r.Pattern, "*", "x")) && !hasRule(rs, r) {
			out = append(out, AllowedOp{Method: r.Method, Path: r.Pattern, Summary: "allowed for this key (no API spec imported)"})
		}
	}
	return out, nil
}

// keyCovers reports whether a service allow rule survives the key's limits:
// as written, with wildcards read as any one segment.
func keyCovers(dc *decider, r rules.Rule) bool {
	if len(dc.key) == 0 {
		return true
	}
	m := r.Method
	if m == "*" {
		m = "GET"
	}
	return dc.permitted(m, strings.ReplaceAll(r.Pattern, "*", "x"))
}

// keyAsks reports whether the key's own rules make r ask.
func keyAsks(dc *decider, r rules.Rule) bool {
	m := r.Method
	if m == "*" {
		m = "GET"
	}
	return dc.effect(m, strings.ReplaceAll(r.Pattern, "*", "x")) == rules.Ask
}

func hasRule(rs []rules.Rule, r rules.Rule) bool {
	for _, x := range rs {
		if x.Method == r.Method && x.Pattern == r.Pattern {
			return true
		}
	}
	return false
}

// ExplicitDeny reports whether a deny comes from a rule aimed at this endpoint
// (no wildcards), as opposed to default deny or a broad "deny everything" rule.
func ExplicitDeny(r *rules.Rule) bool {
	if r == nil || r.Effect != rules.Deny {
		return false
	}
	for _, s := range rules.Segments(r.Pattern) {
		if s == "*" || s == "**" {
			return false
		}
	}
	return true
}

// CountAllowedSpecOps counts spec operations the rules allow.
func (e *Engine) CountAllowedSpecOps(ctx context.Context, svc *store.Service) int {
	dc, err := e.decider(ctx, svc)
	if err != nil {
		return 0
	}
	n := 0
	for _, op := range svc.Ops {
		if dc.permitted(op.Method, op.Path) {
			n++
		}
	}
	return n
}

// StillAllowed re-checks a call (with its query, which query-condition
// rules read) against the current rules, e.g. before serving a slice of
// an earlier result.
func (e *Engine) StillAllowed(ctx context.Context, service, method, path string, query map[string]any) bool {
	svc, err := e.Service(ctx, service)
	if err != nil || svc == nil {
		return false
	}
	m, err := rules.NormMethod(method)
	if err != nil {
		return false
	}
	p, err := rules.Canonical(path)
	if err != nil {
		return false
	}
	q, err := queryValues(query)
	if err != nil || svc.Off != 0 {
		return false
	}
	dc, err := e.decider(ctx, svc)
	return err == nil && dc.permitted(m, withQuery(p, q))
}

// withQuery joins a canonical path and the call's query the way
// rules.Decide reads them; query-condition rules match on it.
func withQuery(p string, q map[string][]string) string {
	if len(q) == 0 {
		return p
	}
	return p + "?" + url.Values(q).Encode()
}

// alwaysPattern is the standing rule "Always allow" would add for a call:
// the literal path, plus the deciding rule's query conditions with the
// values this call sent, so allowing one Synology API never allows all.
func alwaysPattern(p string, q map[string][]string, r *rules.Rule) (string, bool) {
	if !rules.Literal(p) {
		return "", false
	}
	cs := rules.Conds(r.Pattern)
	if len(cs) == 0 {
		return p, true
	}
	parts := make([]string, len(cs))
	for i, c := range cs {
		vs := q[c.Name]
		if len(vs) != 1 {
			return "", false
		}
		parts[i] = c.Name + "=" + vs[0]
	}
	pat := p + "?" + strings.Join(parts, "&")
	return pat, rules.ValidatePattern(pat) == nil
}

// bodySetsCond reports the name of a query condition (of any rule that
// could decide this call) that the body also sets. Many servers (PHP,
// Synology DSM) read such a name from the body too, which would let a
// call pass the rule with one value and run another.
func (d *decider) bodySetsCond(m, pq string, body []byte, raw bool, formNames []string) string {
	path, _ := rules.Split(pq)
	var cs []rules.Cond
	for _, set := range [][]rules.Rule{d.svc, d.key} {
		for _, r := range set {
			if r.Method != "*" && r.Method != m {
				continue
			}
			c := rules.Conds(r.Pattern)
			if len(c) == 0 {
				continue
			}
			rp, _ := rules.Split(r.Pattern)
			if rules.Decide([]rules.Rule{{Method: r.Method, Pattern: rp, Effect: r.Effect}}, m, path, d.fold) != nil {
				cs = append(cs, c...)
			}
		}
	}
	if len(cs) == 0 {
		return ""
	}
	for _, f := range formNames {
		for _, c := range cs {
			if strings.EqualFold(f, c.Name) {
				return c.Name
			}
		}
	}
	if raw {
		return "" // a file: its bytes are not fields
	}
	return rules.BodyNames(body, cs)
}

// pendingFor returns the pending suggestion that covers method m on path p,
// as "METHOD /path", or "" if none does.
func (e *Engine) pendingFor(svc *store.Service, m, p string) string {
	pend, _ := e.S.SuggestedList(svc.ID)
	for _, x := range pend {
		r := rules.Rule{Method: x.Method, Pattern: x.Path, Effect: rules.Allow}
		if rules.ValidatePattern(x.Path) != nil {
			continue
		}
		if rules.Decide([]rules.Rule{r}, m, p, svc.CaseInsensitive) != nil {
			return x.Method + " " + x.Path
		}
	}
	return ""
}
