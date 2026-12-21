package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// Calls under an "ask" rule wait for the user. The agent gets an id at once
// (nothing is held open), the user approves or denies it in the admin UI,
// and the agent sends the very same call again, which then goes through
// once. Pending calls live in memory: a restart drops them, and the agent
// just asks again.

const (
	// AskTimeout is how long a held call waits for the user.
	AskTimeout = 15 * time.Minute
	// AskUseWithin is how long an approved call may be sent again.
	AskUseWithin = 10 * time.Minute
	// MaxPendingPerUser caps calls waiting for one user.
	MaxPendingPerUser = 50
	// MaxPendingPerAgent caps one agent's waiting calls, so a looping agent
	// can't take every place and hold up the user's other agents.
	MaxPendingPerAgent = 20
)

// Approval states.
const (
	Pending  = "pending"
	Approved = "approved"
	Rejected = "denied"
	Expired  = "expired"
	Used     = "used"
)

// Approval is one call held for the user.
type Approval struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Agent   string `json:"agent"`
	Service string `json:"service"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Query   string `json:"query,omitempty"`
	// Summary is the agent's own description of the call (untrusted, shown
	// as the agent's words). Action is sparekey's: from the API spec
	// (ActionFrom "api_docs") or the method and path ("path").
	Summary    string `json:"summary,omitempty"`
	Action     string `json:"action"`
	ActionFrom string `json:"action_from"`
	// Purpose is what the matching rule is for, as written when it was added.
	Purpose string `json:"purpose,omitempty"`
	Body    string `json:"body,omitempty"` // a short preview, secrets masked
	// Truncated says Body is cut short. BodyFull then holds more of it
	// (secrets masked too), and FullCut says even that is only the start.
	Truncated bool   `json:"truncated,omitempty"`
	BodyFull  string `json:"body_full,omitempty"`
	FullCut   bool   `json:"full_cut,omitempty"`
	Rule      string `json:"rule"`
	// CanAlways says "Always allow" can turn this into a standing allow
	// rule for the method and path.
	CanAlways     bool   `json:"can_always"`
	alwaysPattern string // the rule Always allow adds (path plus query conditions)
	Created       int64  `json:"created"`
	Expires       int64  `json:"expires"` // when it stops waiting, or when an approval lapses
	Decided       int64  `json:"decided,omitempty"`
	// Like counts this agent's other waiting calls that "Allow like this"
	// would also cover.
	Like int `json:"like,omitempty"`

	owner, caller, fp, svcID string
	// The ask rule that held it, the key it came on ("" for a connected
	// app) and the rules that decided it, for timed allows and for checking
	// that the rules haven't changed when the user answers.
	ruleMethod, rulePattern, keyID, digest string
	fromKey                                bool
	busy                                   bool // a rule is being written for it: no other answer meanwhile
}

func (x *Approval) sameKind(y *Approval) bool {
	return x.owner == y.owner && x.caller == y.caller && x.svcID == y.svcID && x.Method == y.Method &&
		x.ruleMethod == y.ruleMethod && x.rulePattern == y.rulePattern && x.fromKey == y.fromKey && x.digest == y.digest
}

// PendingApproval is the error an agent gets when its call waits for the user.
type PendingApproval struct {
	ID      string
	State   string
	Expires time.Time
	Msg     string
	URL     string // where the user approves it; "" when the admin URL is unknown
}

func (p *PendingApproval) Error() string { return p.Msg }

// NoteBodyMax is the longest note body a notification carries whole.
const NoteBodyMax = 300

// Note is something worth telling the user about right away.
type Note struct {
	Kind  string // "approval" or "suggestion"
	Title string
	Body  string
	Tag   string // notifications with the same tag replace each other
	URL   string // admin UI path to open, e.g. "/#approvals"
	// For approvals: the id, and whether the note shows the whole call (no
	// query or body, path not cut off). Only then may the notification
	// offer Allow; otherwise it offers Open.
	Approval string
	Whole    bool
}

type approvals struct {
	mu    sync.Mutex
	byID  map[string]*Approval
	timed map[string]*Timed
	// hinted records callers already told about summary, so an agent whose
	// client has an older tool list (no summary field) isn't asked each time.
	hinted map[string]bool
}

// summaryHint reports whether caller should still be told about summary,
// and marks it told. Once per caller while the server runs.
func (e *Engine) summaryHint(caller string) bool {
	a := &e.appr
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.hinted[caller] {
		return false
	}
	if a.hinted == nil {
		a.hinted = map[string]bool{}
	}
	a.hinted[caller] = true
	return true
}

type callerKey struct{}

// WithCaller marks ctx with who is calling (agent key or OAuth grant), so an
// approval is used only by the connection it was asked for.
func WithCaller(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, callerKey{}, id)
}

func caller(ctx context.Context) string {
	if id, _ := ctx.Value(callerKey{}).(string); id != "" {
		return id
	}
	return KeyID(ctx)
}

// fingerprint identifies a call exactly: who, where, and what it sends.
func fingerprint(owner, caller, svcID, m, p string, q map[string][]string, headers map[string]string, body []byte) string {
	h := sha256.New()
	w := func(s string) { fmt.Fprintf(h, "%d:%s|", len(s), s) }
	w(owner)
	w(caller)
	w(svcID)
	w(m)
	w(p)
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		w(k)
		for _, v := range q[k] {
			w(v)
		}
	}
	hk := make([]string, 0, len(headers))
	for k := range headers {
		hk = append(hk, strings.ToLower(k))
	}
	sort.Strings(hk)
	for _, k := range hk {
		w(k)
		for kk, v := range headers {
			if strings.EqualFold(kk, k) {
				w(v)
			}
		}
	}
	b := sha256.Sum256(body)
	w(hex.EncodeToString(b[:]))
	return hex.EncodeToString(h.Sum(nil))
}

// sweep marks calls whose time ran out and forgets old ones. Caller holds mu.
func (a *approvals) sweep(now time.Time) {
	ms := now.UnixMilli()
	for id, x := range a.byID {
		if (x.State == Pending || x.State == Approved) && ms >= x.Expires {
			x.State, x.Decided = Expired, ms
		}
		if x.State != Pending && x.State != Approved && ms-max(x.Decided, x.Created) > int64(time.Hour/time.Millisecond) {
			delete(a.byID, id)
		}
	}
}

// askResult is what Call does with a call under an ask rule.
type askResult struct {
	run     bool      // approved: make the call (it is now used)
	pending *Approval // held or still waiting: tell the agent
	err     error     // refused (denied by the user, or too many waiting)
	fresh   bool      // a new approval was created: tell the user
}

func (e *Engine) ask(owner, cl, fp string, mk func() *Approval) askResult {
	a := &e.appr
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.byID == nil {
		a.byID = map[string]*Approval{}
	}
	now := time.Now()
	a.sweep(now)
	var waiting *Approval
	n, mine := 0, 0
	for _, x := range a.byID {
		if x.owner == owner && x.State == Pending {
			n++
			if x.caller == cl {
				mine++
			}
		}
		if x.fp != fp {
			continue
		}
		switch x.State {
		case Approved:
			x.State, x.Decided = Used, now.UnixMilli()
			return askResult{run: true}
		case Rejected:
			// Say no once per denial, then let a later identical call ask again.
			x.State = Used
			return askResult{err: &Denied{fmt.Sprintf("sparekey: the user denied this %s %s on %s (approval %s). Do not send it again unless the user asks you to.", x.Method, x.Path, x.Service, x.ID)}}
		case Pending:
			waiting = x
		}
	}
	if waiting != nil {
		return askResult{pending: waiting}
	}
	if n >= MaxPendingPerUser {
		return askResult{err: &Denied{fmt.Sprintf("sparekey: %d calls are already waiting for the user's approval. Wait for the user before sending more.", n)}}
	}
	if mine >= MaxPendingPerAgent {
		return askResult{err: &Denied{fmt.Sprintf("sparekey: %d of your calls are already waiting for the user's approval. Wait for the user before sending more.", mine)}}
	}
	x := mk()
	x.ID = "ap_" + strings.ToLower(store.NewID())
	x.State, x.owner, x.caller, x.fp = Pending, owner, cl, fp
	x.Created, x.Expires = now.UnixMilli(), now.Add(AskTimeout).UnixMilli()
	a.byID[x.ID] = x
	return askResult{pending: x, fresh: true}
}

// Approvals lists a user's held calls, newest first: pending ones and those
// decided in the last hour.
func (e *Engine) Approvals(owner string) []Approval {
	a := &e.appr
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweep(time.Now())
	out := []Approval{}
	for _, x := range a.byID {
		if x.owner != owner {
			continue
		}
		c := *x
		if x.State == Pending {
			for _, y := range a.byID {
				if y != x && y.State == Pending && x.sameKind(y) {
					c.Like++
				}
			}
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

// PendingCount counts a user's calls waiting for approval.
func (e *Engine) PendingCount(owner string) int {
	n := 0
	for _, x := range e.Approvals(owner) {
		if x.State == Pending {
			n++
		}
	}
	return n
}

var errNoApproval = errors.New("no such call waiting for approval")

// Decide approves or denies a held call of owner's. by names who decided,
// for the audit log. Denying a call also ends that agent's timed allows.
func (e *Engine) Decide(owner, id string, approve bool, by string) (*Approval, error) {
	return e.decide(owner, id, approve, by, false)
}

// claim marks a pending call as being answered, so no other answer lands
// while a rule is written for it.
func (e *Engine) claim(owner, id string) (*Approval, error) {
	a := &e.appr
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweep(time.Now())
	x := a.byID[id]
	if x == nil || x.owner != owner {
		return nil, errNoApproval
	}
	if x.State != Pending {
		return nil, fmt.Errorf("this call is already %s", x.State)
	}
	if x.busy {
		return nil, errors.New("this call is being answered already")
	}
	x.busy = true
	return x, nil
}

// decide answers a held call. claimed says the caller holds it through
// claim, and the claim ends here.
func (e *Engine) decide(owner, id string, approve bool, by string, claimed bool) (*Approval, error) {
	a := &e.appr
	a.mu.Lock()
	now := time.Now()
	a.sweep(now)
	x := a.byID[id]
	if x == nil || x.owner != owner {
		a.mu.Unlock()
		return nil, errNoApproval
	}
	if claimed {
		x.busy = false
	}
	if x.State != Pending {
		a.mu.Unlock()
		return nil, fmt.Errorf("this call is already %s", x.State)
	}
	if x.busy {
		a.mu.Unlock()
		return nil, errors.New("this call is being answered already")
	}
	x.Decided = now.UnixMilli()
	dec := "reject"
	if approve {
		x.State, x.Expires, dec = Approved, now.Add(AskUseWithin).UnixMilli(), "approve"
	} else {
		x.State = Rejected
		a.endTimedFor(owner, x.caller, "you denied one of its calls", now.UnixMilli())
	}
	c := *x
	a.mu.Unlock()
	e.S.AddAudit(&store.Audit{OwnerID: owner, Agent: c.Agent, AgentID: c.caller, Service: c.Service, Method: c.Method, Path: c.Path, Query: c.Query,
		Decision: dec, Rule: c.Rule + " (" + c.ID + ", by " + by + ")"})
	return &c, nil
}

// AlwaysAllow approves a pending call and adds a standing allow rule for
// its method and exact path on the service, so the next such call goes
// through without asking. The rule is written first: if it can't be, the
// call stays pending.
func (e *Engine) AlwaysAllow(ctx context.Context, owner, id, by string) (*Approval, error) {
	x, err := e.claim(owner, id)
	if err != nil {
		return nil, err
	}
	e.appr.mu.Lock()
	c := *x
	e.appr.mu.Unlock()
	release := func() { e.appr.mu.Lock(); x.busy = false; e.appr.mu.Unlock() }
	if !c.CanAlways {
		release()
		return nil, errors.New("this call can't become a standing rule here (an agent key's own rule asks for it, or the path has wildcard characters); allow it once, or change the rules on the service's page")
	}
	// The rule is written as the call was seen. If the rules changed since
	// (a deny added, say), writing it could quietly undo that change.
	if now, err := e.currentDigest(c.svcID, c.keyID); err != nil || now != c.digest {
		release()
		if err != nil {
			return nil, err
		}
		return nil, errRulesChanged
	}
	svc, err := e.S.Service(owner, c.svcID)
	if err == nil && svc == nil {
		err = errors.New("the service is gone")
	}
	if err != nil {
		release()
		return nil, err
	}
	rs, err := e.S.Rules(svc.ID)
	if err != nil {
		release()
		return nil, err
	}
	replaced := false
	for i := range rs {
		if rs[i].Method == c.Method && rs[i].Pattern == c.alwaysPattern {
			rs[i].Effect, replaced = rules.Allow, true
		}
	}
	if !replaced {
		rs = append(rs, rules.Rule{Method: c.Method, Pattern: c.alwaysPattern, Effect: rules.Allow})
	}
	if err := e.S.ReplaceRules(ctx, svc.ID, rs); err != nil {
		release()
		return nil, err
	}
	// The audit row says the rule was added: "(ap_..., by NAME; now always allowed)".
	return e.decide(owner, id, true, by+"; now always allowed", true)
}

// CheckApproval reports on a held call the agent on ctx asked for. With
// wait > 0 it waits up to that long for the user to decide.
func (e *Engine) CheckApproval(ctx context.Context, id string, wait time.Duration) (*Approval, error) {
	owner, cl := Owner(ctx), caller(ctx)
	deadline := time.Now().Add(wait)
	for {
		e.appr.mu.Lock()
		e.appr.sweep(time.Now())
		x := e.appr.byID[id]
		var c Approval
		if x != nil {
			c = *x
		}
		e.appr.mu.Unlock()
		if x == nil || c.owner != owner || c.caller != cl {
			return nil, errNoApproval
		}
		if c.State != Pending || !time.Now().Before(deadline) {
			return &c, nil
		}
		t := time.NewTimer(min(time.Second, time.Until(deadline)))
		select {
		case <-ctx.Done():
			t.Stop()
			return &c, nil
		case <-t.C:
		}
	}
}

// notify tells the user, if a notifier is set. It never blocks the call.
func (e *Engine) notify(owner string, n Note) {
	if e.Notify != nil {
		go e.Notify(owner, n)
	}
}

var secretField = regexp.MustCompile(`(?i)("[^"]*(?:key|token|secret|pass|auth|sig|cookie)[^"]*"\s*:\s*)("(?:[^"\\]|\\.)*"|[^,}\]\s]+)`)

// bodyView is a masked view of a request body for the approval screen:
// the first 4000 bytes, and whether the body was longer. Values of fields
// named like secrets are masked, and so is any stored credential of the
// service that shows up.
func bodyView(body []byte, file bool, scrub func(string) string) (string, bool) {
	if len(body) == 0 {
		return "", false
	}
	if file {
		return fmt.Sprintf("(file, %d bytes)", len(body)), false
	}
	s, cut := string(body), false
	if len(s) > 4000 {
		s, cut = s[:4000], true
	}
	s = strings.ToValidUTF8(s, "?")
	if scrub != nil {
		s = scrub(s)
	}
	if json.Valid([]byte(s)) || strings.HasPrefix(strings.TrimSpace(s), "{") {
		s = secretField.ReplaceAllString(s, `$1"***"`)
	}
	return s, cut
}

// previewLen is how much of a body the approval card shows at first.
const previewLen = 600

// bodyPreview is the short view: the first 600 characters of bodyView.
func bodyPreview(body []byte, file bool, scrub func(string) string) string {
	s, _ := bodyView(body, file, scrub)
	if r := []rune(s); len(r) > previewLen {
		s = string(r[:previewLen]) + "…"
	}
	return s
}

// Headline is what the call does, in the words the user sees first: the
// agent's summary if it gave one, else sparekey's own description.
func (x *Approval) Headline() string {
	if x.Summary != "" {
		return x.Summary
	}
	return x.Action
}

// noteTitleMax keeps notification titles to what phones show on one or two lines.
const noteTitleMax = 100

// approvalNote is the notification for a held call. The title says what it
// does; the body says who asks where, and always carries the real method
// and path, so an agent's summary can't hide the actual call. A query or
// body the note can't show is named, and then the note offers no Allow.
func approvalNote(x *Approval, query, reqBody bool) Note {
	more := query || reqBody
	title := x.Headline()
	if x.Summary == "" {
		title += " on " + x.Service
	}
	if r := []rune(title); len(r) > noteTitleMax-1 {
		title = strings.TrimSpace(string(r[:noteTitleMax-2])) + "…"
	}
	title += "?"
	who := x.Agent + " · " + x.Service
	if x.Summary != "" {
		who = "Described by " + x.Agent + " · " + x.Service
	}
	call := x.Method + " " + x.Path
	body := who + "\n" + call
	switch {
	case query && reqBody:
		body += "\n+ query and body: open to review"
	case query:
		body += "\n+ query: open to review"
	case reqBody:
		body += "\n+ request body: open to review"
	}
	return Note{Kind: "approval", Title: title, Body: body, Tag: x.ID, URL: "/#/approvals/" + x.ID, Approval: x.ID,
		Whole: !more && len([]rune(body)) <= NoteBodyMax}
}
