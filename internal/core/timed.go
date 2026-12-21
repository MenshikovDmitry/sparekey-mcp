package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// A timed allow is "Allow like this for N minutes" on a held call: for that
// one agent (key or connected app), the same service and method, and the
// same ask rule, calls go through without asking until the time or the call
// cap runs out. It lives in memory next to held calls, so a restart ends it.
// It only ever stands in for the user's yes on an ask rule: deny, default
// deny, read-only, a switched-off service and the login path are all decided
// before it is looked at. Any change to the service's or the key's rules
// ends it, because the rules it was given under are no longer the ones that
// decide.

// TimedChoices are the windows a timed allow may run for. The timer starts
// when the user presses the button and never extends with use.
var TimedChoices = []time.Duration{10 * time.Minute, time.Hour}

// TimedMaxCalls caps the calls one timed allow lets through.
const TimedMaxCalls = 50

// Timed is one active or recently ended timed allow.
type Timed struct {
	ID      string `json:"id"`
	Agent   string `json:"agent"`
	Service string `json:"service"`
	Method  string `json:"method"`
	// Rule is the ask rule it stands in for ("POST /models/*/files").
	Rule    string `json:"rule"`
	Created int64  `json:"created"`
	Expires int64  `json:"expires"`
	Used    int    `json:"used"`
	Max     int    `json:"max"`
	// Ended is when it stopped early, and Why says why ("" while active).
	Ended int64  `json:"ended,omitempty"`
	Why   string `json:"why,omitempty"`

	owner, caller, svcID, keyID string
	ruleMethod, rulePattern     string
	fromKey                     bool
	digest                      string
}

func (g *Timed) active(ms int64) bool { return g.Ended == 0 && ms < g.Expires && g.Used < g.Max }

// rulesDigest fingerprints the rules that decide calls on a service for one
// key: method, pattern and effect of each service rule and key rule. A
// rule's purpose text doesn't count.
func rulesDigest(svc, key []rules.Rule) string {
	line := func(prefix string, rs []rules.Rule) []string {
		out := make([]string, 0, len(rs))
		for _, r := range rs {
			out = append(out, fmt.Sprintf("%s|%d:%s|%d:%s|%s", prefix, len(r.Method), r.Method, len(r.Pattern), r.Pattern, r.Effect))
		}
		sort.Strings(out)
		return out
	}
	h := sha256.New()
	for _, l := range append(line("s", svc), line("k", key)...) {
		h.Write([]byte(l + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (d *decider) digest() string { return rulesDigest(d.svc, d.key) }

// currentDigest reads the rules as they are now for a service and key.
func (e *Engine) currentDigest(svcID, keyID string) (string, error) {
	rs, err := e.S.Rules(svcID)
	if err != nil {
		return "", err
	}
	var kr []rules.Rule
	if keyID != "" {
		if kr, err = e.S.KeyRules(svcID, keyID); err != nil {
			return "", err
		}
	}
	return rulesDigest(rs, kr), nil
}

var errRulesChanged = errors.New("the rules for this call changed after it was held, so it can't be allowed this way; allow it once, or let the agent send it again")

// sweepTimed forgets timed allows that ended over an hour ago. Caller holds mu.
func (a *approvals) sweepTimed(now time.Time) {
	ms := now.UnixMilli()
	for id, g := range a.timed {
		end := g.Ended
		if end == 0 && !g.active(ms) {
			end = min(g.Expires, ms)
		}
		if end != 0 && ms-end > int64(time.Hour/time.Millisecond) {
			delete(a.timed, id)
		}
	}
}

// held reports whether this exact call is already waiting or approved, so
// a resent approved call uses its own approval, not a timed allow's count.
func (e *Engine) held(fp string) bool {
	a := &e.appr
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sweep(time.Now())
	for _, x := range a.byID {
		if x.fp == fp && (x.State == Pending || x.State == Approved) {
			return true
		}
	}
	return false
}

// useTimed reports whether an active timed allow covers this call, counts
// the use and returns its id. digest is the rules that decide it now.
func (e *Engine) useTimed(owner, cl, svcID, m string, r *rules.Rule, fromKey bool, digest string) string {
	a := &e.appr
	a.mu.Lock()
	defer a.mu.Unlock()
	ms := time.Now().UnixMilli()
	for _, g := range a.timed {
		if g.owner != owner || g.caller != cl || g.svcID != svcID || g.Method != m || !g.active(ms) {
			continue
		}
		if g.ruleMethod != r.Method || g.rulePattern != r.Pattern || g.fromKey != fromKey {
			continue
		}
		if g.digest != digest {
			g.Ended, g.Why = ms, "rules changed"
			continue
		}
		g.Used++
		return g.ID
	}
	return ""
}

// AllowFor approves a held call and lets the same agent's calls under the
// same ask rule, service and method through for d, up to TimedMaxCalls,
// counting this one. Calls of that agent already waiting that it covers are
// approved too. The rules must be the ones the call was held under.
func (e *Engine) AllowFor(ctx context.Context, owner, id string, d time.Duration, by string) (*Approval, *Timed, error) {
	ok := false
	for _, c := range TimedChoices {
		ok = ok || c == d
	}
	if !ok {
		return nil, nil, errors.New("pick 10 or 60 minutes")
	}
	x, err := e.claim(owner, id)
	if err != nil {
		return nil, nil, err
	}
	release := func() { e.appr.mu.Lock(); x.busy = false; e.appr.mu.Unlock() }
	now, err := e.currentDigest(x.svcID, x.keyID)
	if err != nil {
		release()
		return nil, nil, err
	}
	if now != x.digest {
		release()
		return nil, nil, errRulesChanged
	}
	a := &e.appr
	a.mu.Lock()
	x.busy = false
	if x.State != Pending {
		a.mu.Unlock()
		return nil, nil, fmt.Errorf("this call is already %s", x.State)
	}
	t := time.Now()
	g := &Timed{ID: "ta_" + strings.ToLower(store.NewID()), Agent: x.Agent, Service: x.Service, Method: x.Method,
		Rule: x.ruleMethod + " " + x.rulePattern, Created: t.UnixMilli(), Expires: t.Add(d).UnixMilli(), Max: TimedMaxCalls,
		owner: owner, caller: x.caller, svcID: x.svcID, keyID: x.keyID,
		ruleMethod: x.ruleMethod, rulePattern: x.rulePattern, fromKey: x.fromKey, digest: x.digest}
	if a.timed == nil {
		a.timed = map[string]*Timed{}
	}
	a.timed[g.ID] = g
	// This call, then the others it covers that are waiting, oldest first.
	var also []*Approval
	for _, y := range a.byID {
		if y != x && y.State == Pending && !y.busy && x.sameKind(y) {
			also = append(also, y)
		}
	}
	sort.Slice(also, func(i, j int) bool { return also[i].Created < also[j].Created })
	decided := []Approval{}
	for _, y := range append([]*Approval{x}, also...) {
		if g.Used >= g.Max {
			break
		}
		g.Used++
		y.State, y.Decided, y.Expires = Approved, t.UnixMilli(), t.Add(AskUseWithin).UnixMilli()
		decided = append(decided, *y)
	}
	c, cg := *x, *g
	a.mu.Unlock()
	mins := int(d / time.Minute)
	for _, y := range decided {
		e.S.AddAudit(&store.Audit{OwnerID: owner, Agent: y.Agent, AgentID: y.caller, Service: y.Service, Method: y.Method, Path: y.Path, Query: y.Query,
			Decision: "approve", Rule: fmt.Sprintf("%s (%s, by %s; allowed for %d min as %s)", y.Rule, y.ID, by, mins, g.ID)})
	}
	return &c, &cg, nil
}

// TimedList lists a user's timed allows, newest first: active ones and
// those that ended in the last hour. One whose rules changed shows as ended.
func (e *Engine) TimedList(owner string) []Timed {
	a := &e.appr
	a.mu.Lock()
	a.sweepTimed(time.Now())
	ms := time.Now().UnixMilli()
	var mine, live []*Timed
	for _, g := range a.timed {
		if g.owner == owner {
			mine = append(mine, g)
			if g.active(ms) {
				live = append(live, g)
			}
		}
	}
	a.mu.Unlock()
	// Only the ids and digest are read outside the lock; they never change.
	for _, g := range live {
		if d, err := e.currentDigest(g.svcID, g.keyID); err == nil && d != g.digest {
			a.mu.Lock()
			if g.Ended == 0 {
				g.Ended, g.Why = ms, "rules changed"
			}
			a.mu.Unlock()
		}
	}
	a.mu.Lock()
	out := make([]Timed, 0, len(mine))
	for _, g := range mine {
		out = append(out, *g)
	}
	a.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out
}

// EndTimed ends one of owner's timed allows now.
func (e *Engine) EndTimed(owner, id, by string) error {
	a := &e.appr
	a.mu.Lock()
	g := a.timed[id]
	if g == nil || g.owner != owner {
		a.mu.Unlock()
		return errors.New("no such timed allow")
	}
	if !g.active(time.Now().UnixMilli()) {
		a.mu.Unlock()
		return nil
	}
	g.Ended, g.Why = time.Now().UnixMilli(), "ended by "+by
	c := *g
	a.mu.Unlock()
	e.S.AddAudit(&store.Audit{OwnerID: owner, Agent: c.Agent, AgentID: c.caller, Service: c.Service, Method: c.Method, Decision: "reject",
		Rule: fmt.Sprintf("%s (%s ended by %s after %d calls)", c.Rule, c.ID, by, c.Used)})
	return nil
}

// endTimedFor ends a caller's active timed allows, as when the user denies
// one of its calls. Caller holds mu.
func (a *approvals) endTimedFor(owner, cl, why string, ms int64) {
	for _, g := range a.timed {
		if g.owner == owner && g.caller == cl && g.active(ms) {
			g.Ended, g.Why = ms, why
		}
	}
}
