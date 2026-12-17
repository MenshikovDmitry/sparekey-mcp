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
	Body    string `json:"body,omitempty"` // a short preview, secrets masked
	Rule    string `json:"rule"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"` // when it stops waiting, or when an approval lapses
	Decided int64  `json:"decided,omitempty"`

	owner, caller, fp string
}

// PendingApproval is the error an agent gets when its call waits for the user.
type PendingApproval struct {
	ID      string
	State   string
	Expires time.Time
	Msg     string
}

func (p *PendingApproval) Error() string { return p.Msg }

// Note is something worth telling the user about right away.
type Note struct {
	Kind  string // "approval" or "suggestion"
	Title string
	Body  string
	Tag   string // notifications with the same tag replace each other
	URL   string // admin UI path to open, e.g. "/#approvals"
}

type approvals struct {
	mu   sync.Mutex
	byID map[string]*Approval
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
	n := 0
	for _, x := range a.byID {
		if x.owner == owner && x.State == Pending {
			n++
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
		if x.owner == owner {
			out = append(out, *x)
		}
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
// for the audit log.
func (e *Engine) Decide(owner, id string, approve bool, by string) (*Approval, error) {
	a := &e.appr
	a.mu.Lock()
	now := time.Now()
	a.sweep(now)
	x := a.byID[id]
	if x == nil || x.owner != owner {
		a.mu.Unlock()
		return nil, errNoApproval
	}
	if x.State != Pending {
		a.mu.Unlock()
		return nil, fmt.Errorf("this call is already %s", x.State)
	}
	x.Decided = now.UnixMilli()
	dec := "reject"
	if approve {
		x.State, x.Expires, dec = Approved, now.Add(AskUseWithin).UnixMilli(), "approve"
	} else {
		x.State = Rejected
	}
	c := *x
	a.mu.Unlock()
	e.S.AddAudit(&store.Audit{OwnerID: owner, Agent: c.Agent, AgentID: c.caller, Service: c.Service, Method: c.Method, Path: c.Path, Query: c.Query,
		Decision: dec, Rule: c.Rule + " (" + c.ID + ", by " + by + ")"})
	return &c, nil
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

// bodyPreview is a short, masked view of a request body for the approval
// screen. Values of fields named like secrets are masked, and so is any
// stored credential of the service that shows up.
func bodyPreview(body []byte, file bool, scrub func(string) string) string {
	if len(body) == 0 {
		return ""
	}
	if file {
		return fmt.Sprintf("(file, %d bytes)", len(body))
	}
	s := string(body)
	if len(s) > 4000 {
		s = s[:4000]
	}
	s = strings.ToValidUTF8(s, "?")
	if scrub != nil {
		s = scrub(s)
	}
	if json.Valid([]byte(s)) || strings.HasPrefix(strings.TrimSpace(s), "{") {
		s = secretField.ReplaceAllString(s, `$1"***"`)
	}
	if r := []rune(s); len(r) > 600 {
		s = string(r[:600]) + "…"
	}
	return s
}
