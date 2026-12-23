package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"sparekey-mcp/internal/core"
)

// ---- calls waiting for approval ----

func (s *Server) listApprovals(w http.ResponseWriter, r *http.Request) {
	list := s.E.Approvals(s.owner(r))
	n := 0
	for _, x := range list {
		if x.State == "pending" {
			n++
		}
	}
	writeJSON(w, 200, map[string]any{"approvals": list, "pending": n, "timed": s.E.TimedList(s.owner(r)), "timed_max": core.TimedMaxCalls})
}

func (s *Server) decideApproval(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		by := "user"
		if u := s.me(r); u != nil {
			by = u.Name
		}
		x, err := s.E.Decide(s.owner(r), r.PathValue("id"), approve, by)
		if err != nil {
			fail(w, 409, err)
			return
		}
		writeJSON(w, 200, x)
	}
}

// alwaysAllow approves a waiting call and adds a standing allow rule for
// its method and exact path.
func (s *Server) alwaysAllow(w http.ResponseWriter, r *http.Request) {
	by := "user"
	if u := s.me(r); u != nil {
		by = u.Name
	}
	x, err := s.E.AlwaysAllow(r.Context(), s.owner(r), r.PathValue("id"), by)
	if err != nil {
		fail(w, 409, err)
		return
	}
	writeJSON(w, 200, x)
}

// allowFor approves a waiting call and lets the same agent's calls under
// the same ask rule through for a while. The minutes are in the path, so a
// passkey confirmation covers them.
func (s *Server) allowFor(w http.ResponseWriter, r *http.Request) {
	by := "user"
	if u := s.me(r); u != nil {
		by = u.Name
	}
	min, err := strconv.Atoi(r.PathValue("minutes"))
	if err != nil {
		fail(w, 400, errors.New("minutes must be a number"))
		return
	}
	x, g, err := s.E.AllowFor(r.Context(), s.owner(r), r.PathValue("id"), time.Duration(min)*time.Minute, by)
	if err != nil {
		fail(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]any{"approval": x, "timed": g})
}

// endTimed ends a timed allow now. Narrowing, so no passkey.
func (s *Server) endTimed(w http.ResponseWriter, r *http.Request) {
	by := "user"
	if u := s.me(r); u != nil {
		by = u.Name
	}
	if err := s.E.EndTimed(s.owner(r), r.PathValue("id"), by); err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// ---- expiry ----

type expiryIn struct {
	Expires int64 `json:"expires"` // unix ms; 0 = never
}

// maxExpiry keeps a typo (year 20260) out of the database.
var maxExpiry = time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

func readExpiry(r *http.Request) (int64, error) {
	var in expiryIn
	if err := readJSON(r, &in); err != nil {
		return 0, err
	}
	if in.Expires < 0 || in.Expires > maxExpiry {
		return 0, errors.New("expires must be 0 (never) or a date before the year 3000")
	}
	return in.Expires, nil
}

// extends says whether moving an expiry from cur to at gives more time:
// lifting it, or a later date. Setting or bringing forward a date takes
// access away and needs no passkey.
func extends(cur, at int64) bool { return cur != 0 && (at == 0 || at > cur) }

// setExpiry changes when a key, connected app or credential stops working.
// Giving more time (a revived key works again) needs the passkey, like
// creating a key does.
func (s *Server) setExpiry(set func(owner, id string, at int64) error, cur func(owner, id string) (int64, bool), param string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at, err := readExpiry(r)
		if err != nil {
			fail(w, 400, err)
			return
		}
		was, ok := cur(s.owner(r), r.PathValue(param))
		if !ok {
			fail(w, 404, errors.New("not found"))
			return
		}
		if extends(was, at) && !s.passOrFail(w, r) {
			return
		}
		if err := set(s.owner(r), r.PathValue(param), at); err != nil {
			fail(w, 404, err)
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "expires": at})
	}
}

// ---- browser push ----

func (s *Server) pushState(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		writeJSON(w, 200, map[string]any{"enabled": false})
		return
	}
	subs, err := s.E.S.PushSubs(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	for _, p := range subs {
		p.Host = hostOf(p.Endpoint)
		sum := sha256.Sum256([]byte(p.Endpoint))
		p.EP = hex.EncodeToString(sum[:])
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "public_key": s.Push.V.PublicKey(), "subs": subs})
}

func (s *Server) pushSubscribe(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		fail(w, 404, errors.New("browser notifications are turned off on this server"))
		return
	}
	var in struct {
		Endpoint string `json:"endpoint"`
		Keys     struct {
			P256dh string `json:"p256dh"`
			Auth   string `json:"auth"`
		} `json:"keys"`
		Label       string `json:"label"`
		Approvals   bool   `json:"approvals"`
		Suggestions bool   `json:"suggestions"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	p, err := s.Push.Subscribe(s.owner(r), in.Endpoint, in.Keys.P256dh, in.Keys.Auth, in.Label, in.Approvals, in.Suggestions)
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": p.ID})
}

func (s *Server) pushUnsubscribe(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID       string `json:"id"`
		Endpoint string `json:"endpoint"`
	}
	if err := readJSON(r, &in); err != nil || (in.ID == "" && in.Endpoint == "") {
		fail(w, 400, errors.New("id or endpoint required"))
		return
	}
	key := in.ID
	if key == "" {
		key = in.Endpoint
	}
	if err := s.E.S.DeletePushSub(s.owner(r), key); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) pushTest(w http.ResponseWriter, r *http.Request) {
	if s.Push == nil {
		fail(w, 404, errors.New("browser notifications are turned off on this server"))
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	readJSON(r, &in)
	n, err := s.Push.Test(s.owner(r), in.ID)
	if err != nil {
		fail(w, 502, errors.New("the browser's push service refused the message; try turning notifications off and on again"))
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "sent": n})
}

func hostOf(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func (s *Server) keyExpiry(owner, id string) (int64, bool) {
	k, err := s.E.S.AgentKey(id)
	if err != nil || k == nil || k.OwnerID != owner {
		return 0, false
	}
	return k.Expires, true
}

func (s *Server) grantExpiry(owner, id string) (int64, bool) {
	gs, err := s.E.S.Grants(owner)
	if err != nil {
		return 0, false
	}
	for _, g := range gs {
		if g.ID == id {
			return g.Expires, true
		}
	}
	return 0, false
}

func (s *Server) credExpiry(owner, id string) (int64, bool) {
	v, err := s.E.S.Service(owner, id)
	if err != nil || v == nil {
		return 0, false
	}
	return v.CredExpires, true
}
