// Package admin serves the web UI and its JSON API on a separate listener
// from the MCP endpoint, so the two can be exposed differently.
package admin

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/argon2"

	"sparekey-mcp/internal/clientip"
	"sparekey-mcp/internal/clients"
	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/mcpsrv"
	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/push"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/spec"
	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/store"
)

//go:embed web
var webFS embed.FS

type Server struct {
	E                *core.Engine
	RequireEncrypted bool   // reject plaintext secret submissions
	CookieSecure     string // "auto" | "true" | "false"
	SSO              *sso.Provider
	PublicURL        string // where the admin UI is reached, for the sign-in callback
	LocalLogin       bool   // allow user name and password sign-in
	SSOName          string // the identity provider, as the sign-in button names it
	SSOIcon          string // its logo, a key of providerIcons; "" for the generic one
	BootstrapUser    string // the local admin; the admin email's first SSO sign-in takes it over
	OAuthEnabled     bool   // MCP clients can connect with OAuth (shows Connected apps)
	OAuthReason      string // why OAuth is off, when it is
	OAuthIssuer      string
	OAuthCIMD        bool   // client metadata documents (claude.ai, ChatGPT) accepted
	MCPURL           string // public MCP endpoint, shown in the UI
	// Setup, if set, serves the MCP listener's /setup and /setup.json here
	// too, so an agent given only the address the user signs in at finds
	// the MCP URL.
	Setup      http.Handler
	Push       *push.Notifier   // browser notifications; nil when off
	Proxies    clientip.Trusted // reverse proxies whose X-Forwarded-For is believed
	SessionTTL time.Duration    // how long an unused sign-in lasts; 0 = DefaultSessionTTL

	mu        sync.Mutex
	fails     map[string][]time.Time // per client address, attempts in flight included
	lastProbe map[string]time.Time   // per service, for probeGap
	pkChal    map[string]pkChallenge // passkey challenges in flight
}

type userKey struct{}

func (s *Server) owner(r *http.Request) string { return core.Owner(r.Context()) }
func (s *Server) me(r *http.Request) *store.User {
	u, _ := r.Context().Value(userKey{}).(*store.User)
	return u
}

// DefaultSessionTTL is how long a browser stays signed in without being used
// (SPAREKEY_SESSION_DAYS). Each use moves the end forward; sign-ins are in the
// database, so restarts and upgrades keep them.
const DefaultSessionTTL = 14 * 24 * time.Hour

// renewEvery limits how often a busy session is written back: at most once
// an hour (or a 24th of a shorter TTL), not on every request.
func (s *Server) renewEvery() time.Duration { return min(time.Hour, s.sessionTTL()/24) }

func sessionHash(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{Name: "kh_session", Value: tok, Path: "/", HttpOnly: true, Secure: s.secure(r),
		SameSite: http.SameSiteStrictMode, MaxAge: int(s.sessionTTL().Seconds())})
}

func (s *Server) sessionTTL() time.Duration {
	if s.SessionTTL > 0 {
		return s.SessionTTL
	}
	return DefaultSessionTTL
}

// ---- passwords (argon2id, PHC string with its own random salt) ----

func HashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	// OWASP's argon2id baseline (46 MiB, t=1, p=1): strong, and small enough
	// that the login semaphore keeps memory bounded.
	h := argon2.IDKey([]byte(pw), salt, 1, 46*1024, 1, 32)
	b := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=47104,t=1,p=1$%s$%s", b.EncodeToString(salt), b.EncodeToString(h))
}

// argonSlots bounds concurrent password checks (each holds tens of MiB).
var argonSlots = make(chan struct{}, 2)

// dummyHash is checked for unknown users, so a wrong name costs as much time
// as a wrong password.
var dummyHash = HashPassword("sparekey-dummy-password")

func CheckPassword(phc, pw string) bool {
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil || m > 256*1024 || t > 10 || t < 1 || p < 1 || p > 8 {
		return false
	}
	b := base64.RawStdEncoding
	salt, err1 := b.DecodeString(parts[4])
	want, err2 := b.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 25<<20))
	return dec.Decode(v)
}

// authed returns the signed-in user, or nil. A disabled or deleted user's
// sessions stop working at once. Use renews the sign-in (see renewEvery),
// in the database and in the browser's cookie.
func (s *Server) authed(w http.ResponseWriter, r *http.Request) *store.User {
	c, err := r.Cookie("kh_session")
	if err != nil || c.Value == "" {
		return nil
	}
	h := sessionHash(c.Value)
	ss, err := s.E.S.UISession(h)
	if err != nil || ss == nil {
		return nil
	}
	u, err := s.E.S.UserByID(ss.UserID)
	if err != nil || u == nil || u.Disabled {
		return nil
	}
	now := time.Now()
	if now.Sub(time.UnixMilli(ss.LastUsed)) >= s.renewEvery() {
		if s.E.S.TouchUISession(h, now.UnixMilli(), now.Add(s.sessionTTL()).UnixMilli()) == nil {
			s.setSessionCookie(w, r, c.Value)
		}
	}
	return u
}

// startSession signs user id in on this browser.
func (s *Server) startSession(w http.ResponseWriter, r *http.Request, id string) error {
	tok := rnd()
	if err := s.E.S.AddUISession(sessionHash(tok), id, time.Now().Add(s.sessionTTL()).UnixMilli()); err != nil {
		return err
	}
	s.setSessionCookie(w, r, tok)
	return nil
}

func rnd() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) secure(r *http.Request) bool {
	switch s.CookieSecure {
	case "true":
		return true
	case "false":
		return false
	}
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// ---- handler ----

func (s *Server) Handler() http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("POST /api/login", s.login)
	api.HandleFunc("POST /api/logout", s.logout)
	api.HandleFunc("GET /api/auth-config", s.authConfig)
	api.HandleFunc("GET /api/me", func(w http.ResponseWriter, r *http.Request) {
		hidden, _ := s.E.S.TrustNoteHidden(s.owner(r))
		writeJSON(w, 200, map[string]any{"ok": true, "user": s.me(r), "oauth": s.OAuthEnabled, "mcp_url": s.MCPURL, "pending_approvals": s.E.PendingCount(s.owner(r)), "trust_note_hidden": hidden})
	})
	api.HandleFunc("PUT /api/me/trust-note", s.setTrustNote)
	api.HandleFunc("GET /api/approvals", s.listApprovals)
	api.HandleFunc("POST /api/approvals/{id}/approve", s.confirmed(s.decideApproval(true)))
	api.HandleFunc("POST /api/approvals/{id}/deny", s.decideApproval(false))
	api.HandleFunc("POST /api/approvals/{id}/always", s.confirmed(s.alwaysAllow))
	api.HandleFunc("POST /api/approvals/{id}/for/{minutes}", s.confirmed(s.allowFor))
	api.HandleFunc("POST /api/timed/{id}/end", s.endTimed)
	api.HandleFunc("PUT /api/keys/{key}/expiry", s.setExpiry(s.E.S.SetKeyExpires, s.keyExpiry, "key"))
	api.HandleFunc("PUT /api/grants/{id}/expiry", s.setExpiry(s.E.S.SetGrantExpires, s.grantExpiry, "id"))
	api.HandleFunc("PUT /api/keys/{key}/name", s.renameKey)
	api.HandleFunc("PUT /api/grants/{id}/name", s.renameGrant)
	api.HandleFunc("PUT /api/services/{id}/expiry", s.setExpiry(s.E.S.SetCredExpires, s.credExpiry, "id"))
	api.HandleFunc("GET /api/push", s.pushState)
	api.HandleFunc("POST /api/push/subscribe", s.pushSubscribe)
	api.HandleFunc("POST /api/push/unsubscribe", s.pushUnsubscribe)
	api.HandleFunc("POST /api/push/test", s.pushTest)
	api.HandleFunc("GET /api/users", s.adminOnly(s.listUsers))
	api.HandleFunc("POST /api/users/{id}/disable", s.adminOnly(s.disableUser))
	api.HandleFunc("POST /api/users/{id}/enable", s.adminOnly(s.confirmed(s.enableUser)))
	api.HandleFunc("POST /api/users/{id}/signout", s.adminOnly(s.confirmed(s.signOutUser)))
	api.HandleFunc("GET /api/invites", s.adminOnly(s.listInvites))
	api.HandleFunc("POST /api/invites", s.adminOnly(s.confirmed(s.createInvite)))
	api.HandleFunc("DELETE /api/invites/{id}", s.adminOnly(s.deleteInvite))
	api.HandleFunc("DELETE /api/users/{id}", s.adminOnly(s.deleteUser))
	api.HandleFunc("GET /api/grants", s.listGrants)
	api.HandleFunc("DELETE /api/grants/{id}", s.revokeGrant)
	api.HandleFunc("PUT /api/grants/{id}/access", s.confirmed(s.putGrantAccess))
	api.HandleFunc("GET /api/oauth", s.oauthState)
	api.HandleFunc("PUT /api/oauth/paused", s.adminOnly(s.setOAuthPaused))
	api.HandleFunc("POST /api/oauth/disconnect-all", s.adminOnly(s.disconnectAll))
	api.HandleFunc("GET /api/transport-key", s.transportKey)
	api.HandleFunc("GET /api/services", s.listServices)
	api.HandleFunc("POST /api/services", s.saveService)
	api.HandleFunc("GET /api/services/{id}", s.getService)
	api.HandleFunc("PUT /api/services/{id}", s.confirmed(s.saveService))
	api.HandleFunc("DELETE /api/services/{id}", s.deleteService)
	api.HandleFunc("PUT /api/services/{id}/secret/{field}", s.putSecret)
	api.HandleFunc("PUT /api/services/{id}/off", s.setServiceOff)
	api.HandleFunc("POST /api/services/{id}/spec", s.importSpec)
	api.HandleFunc("GET /api/services/{id}/tree", s.tree)
	api.HandleFunc("PUT /api/services/{id}/rules", s.confirmed(s.putRules))
	api.HandleFunc("PUT /api/services/{id}/notes", s.putNote)
	api.HandleFunc("POST /api/services/{id}/check", s.check)
	api.HandleFunc("DELETE /api/services/{id}/discovered", s.clearDiscovered)
	api.HandleFunc("GET /api/services/{id}/probe-plan", s.probePlan)
	api.HandleFunc("POST /api/services/{id}/probe", s.probe)
	api.HandleFunc("POST /api/services/{id}/suggested/approve", s.confirmed(s.approveSuggested))
	api.HandleFunc("POST /api/services/{id}/suggested/dismiss", s.dropSuggested(true))
	api.HandleFunc("POST /api/services/{id}/suggested/ignore", s.dropSuggested(false))
	api.HandleFunc("GET /api/service-suggestions", s.listServiceSuggestions)
	api.HandleFunc("POST /api/service-suggestions/{id}/accept", s.confirmed(s.acceptServiceSuggestion))
	api.HandleFunc("POST /api/service-suggestions/{id}/decline", s.declineServiceSuggestion)
	api.HandleFunc("POST /api/service-suggestions/{id}/ignore", s.ignoreServiceSuggestion)
	api.HandleFunc("GET /api/service-suggestions/declined", s.listDeclinedServices)
	api.HandleFunc("POST /api/service-suggestions/{id}/restore", s.restoreServiceSuggestion)
	api.HandleFunc("POST /api/services/{id}/declined/allow", s.confirmed(s.allowDeclined))
	api.HandleFunc("GET /api/keys", s.listKeys)
	api.HandleFunc("POST /api/keys", s.confirmed(s.createKey))
	api.HandleFunc("DELETE /api/keys/{id}", s.revokeKey)
	api.HandleFunc("PUT /api/keys/{key}/services", s.confirmed(s.putKeyServices))
	api.HandleFunc("GET /api/services/{id}/keys", s.keyAccess)
	api.HandleFunc("POST /api/services/{id}/access", s.confirmed(s.addAccess))
	api.HandleFunc("PUT /api/services/{id}/keys/{key}/rules", s.confirmed(s.putKeyRules))
	api.HandleFunc("GET /api/clients", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(clients.Raw())
	})
	api.HandleFunc("GET /api/audit", s.audit)
	api.HandleFunc("GET /api/passkeys", s.listPasskeys)
	api.HandleFunc("POST /api/passkeys/challenge", s.passkeyChallenge)
	api.HandleFunc("POST /api/passkeys/register/begin", s.confirmed(s.registerBegin))
	api.HandleFunc("POST /api/passkeys/register", s.registerPasskey)
	api.HandleFunc("DELETE /api/passkeys/{id}", s.confirmed(s.deletePasskey))
	api.HandleFunc("GET /api/usage", s.usage)

	cop := http.NewCrossOriginProtection()
	apiH := cop.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if (r.Method == "POST" || r.Method == "PUT" || r.Method == "PATCH") && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			fail(w, 415, errors.New("content-type must be application/json"))
			return
		}
		if r.URL.Path == "/api/login" || r.URL.Path == "/api/auth-config" {
			api.ServeHTTP(w, r)
			return
		}
		u := s.authed(w, r)
		if u == nil {
			fail(w, 401, errors.New("login required"))
			return
		}
		ctx := context.WithValue(core.WithOwner(r.Context(), u.ID), userKey{}, u)
		api.ServeHTTP(w, r.WithContext(ctx))
	}))

	sub, _ := fs.Sub(webFS, "web")
	static := http.FileServerFS(sub)
	root := http.NewServeMux()
	root.Handle("/api/", apiH)
	root.HandleFunc("GET /auth/login", s.ssoLogin)
	root.HandleFunc("GET /auth/callback", s.ssoCallback)
	root.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	if s.Setup != nil {
		root.Handle("GET /setup", s.Setup)
		root.Handle("GET /setup.json", s.Setup)
	}
	root.Handle("/", static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		root.ServeHTTP(w, r)
	})
}

const maxLoginFails = 10 // per client address per minute

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.LocalLogin {
		fail(w, 403, errors.New("password sign-in is turned off; use single sign-on"))
		return
	}
	ip := s.Proxies.Client(r) // behind a proxy RemoteAddr is the proxy, shared by everyone
	now := time.Now()
	// Count this attempt before checking the password, so parallel guesses
	// can't all slip in under the limit; a success takes it back.
	s.mu.Lock()
	if s.fails == nil {
		s.fails = map[string][]time.Time{}
	}
	for k, ts := range s.fails {
		keep := ts[:0]
		for _, t := range ts {
			if t.After(now.Add(-time.Minute)) {
				keep = append(keep, t)
			}
		}
		if len(keep) == 0 {
			delete(s.fails, k)
		} else {
			s.fails[k] = keep
		}
	}
	tooMany := len(s.fails[ip]) >= maxLoginFails
	if !tooMany {
		s.fails[ip] = append(s.fails[ip], now)
	}
	s.mu.Unlock()
	if tooMany {
		fail(w, 429, errors.New("too many failed logins, wait a minute"))
		return
	}
	undo := func() {
		s.mu.Lock()
		ts := s.fails[ip]
		for i, t := range ts {
			if t.Equal(now) {
				s.fails[ip] = append(ts[:i:i], ts[i+1:]...)
				break
			}
		}
		s.mu.Unlock()
	}
	var in struct{ User, Password string }
	if err := readJSON(r, &in); err != nil {
		undo()
		fail(w, 400, err)
		return
	}
	select {
	case argonSlots <- struct{}{}:
	case <-time.After(5 * time.Second):
		undo()
		fail(w, 429, errors.New("busy, try again"))
		return
	case <-r.Context().Done():
		undo()
		return
	}
	u, _ := s.E.S.UserByName(in.User)
	hash := dummyHash
	if u != nil {
		hash = u.PwHash
	}
	ok := CheckPassword(hash, in.Password) && u != nil && !u.Disabled
	<-argonSlots
	if !ok {
		time.Sleep(300 * time.Millisecond)
		fail(w, 401, errors.New("wrong user or password"))
		return
	}
	undo()
	s.E.S.TouchLogin(u.ID)
	if err := s.startSession(w, r, u.ID); err != nil {
		fail(w, 500, errors.New("could not sign in"))
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("kh_session"); err == nil && c.Value != "" {
		s.E.S.DeleteUISession(sessionHash(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: "kh_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) transportKey(w http.ResponseWriter, r *http.Request) {
	pub := s.E.Transport.PublicKey().Bytes()
	writeJSON(w, 200, map[string]string{"alg": "ECDH-P256+HKDF-SHA256+A256GCM", "public_key": base64.RawURLEncoding.EncodeToString(pub),
		"kid": s.E.KEK.ID})
}

func (s *Server) svc(w http.ResponseWriter, r *http.Request) *store.Service {
	v, err := s.E.S.Service(s.owner(r), r.PathValue("id"))
	if err != nil {
		fail(w, 500, err)
		return nil
	}
	if v == nil {
		fail(w, 404, errors.New("no such service"))
		return nil
	}
	return v
}

// setServiceOff switches a service off or on: {"off": true|false}. Off,
// no agent call goes through; rules, credentials and keys stay as they are.
func (s *Server) setServiceOff(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Off *bool `json:"off"`
	}
	if err := readJSON(r, &in); err != nil || in.Off == nil {
		fail(w, 400, errors.New(`send {"off": true} or {"off": false}`))
		return
	}
	if !*in.Off && !s.passOrFail(w, r) { // switching off needs no passkey
		return
	}
	if err := s.E.S.SetServiceOff(s.owner(r), r.PathValue("id"), *in.Off); err != nil {
		fail(w, 404, err)
		return
	}
	v, _ := s.E.S.Service(s.owner(r), r.PathValue("id"))
	off := int64(0)
	if v != nil {
		off = v.Off
	}
	writeJSON(w, 200, map[string]any{"ok": true, "off": off})
}

func (s *Server) listServices(w http.ResponseWriter, r *http.Request) {
	v, err := s.E.S.Services(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	if v == nil {
		v = []*store.Service{}
	}
	for _, x := range v {
		if p, err := s.E.S.SuggestedList(x.ID); err == nil {
			x.Pending = len(p)
		}
	}
	writeJSON(w, 200, v)
}

func (s *Server) getService(w http.ResponseWriter, r *http.Request) {
	if v := s.svc(w, r); v != nil {
		writeJSON(w, 200, v)
	}
}

func validName(n string) bool { return store.ValidName(n) }

func (s *Server) saveService(w http.ResponseWriter, r *http.Request) {
	var in store.Service
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	v := &in
	wipe := false
	if id := r.PathValue("id"); id != "" {
		old := s.svc(w, r)
		if old == nil {
			return
		}
		in.ID, in.Ops = old.ID, old.Ops
		// The base URL's origin never changes (store.SaveService refuses
		// it). Anything else that changes where or how the token travels
		// invalidates stored secrets: auth type or header/param name, the
		// custom CA, or for oauth2 where the client secret goes (the token
		// URL's origin).
		if originOf(old.BaseURL) != originOf(strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")) {
			fail(w, 400, store.ErrOriginLocked)
			return
		}
		wipe = old.AuthType != in.AuthType || !strings.EqualFold(old.AuthName, in.AuthName) ||
			strings.TrimSpace(old.CAPEM) != strings.TrimSpace(in.CAPEM) ||
			(in.AuthType == "oauth2" && originOf(old.TokenURL) != originOf(strings.TrimSpace(in.TokenURL)))
	} else {
		in.ID = ""
	}
	v.OwnerID = s.owner(r)
	v.Name = strings.ToLower(strings.TrimSpace(v.Name))
	if !validName(v.Name) {
		fail(w, 400, errors.New("name: 1-40 chars of a-z, 0-9, - or _"))
		return
	}
	if _, ok := core.SecretFields[v.AuthType]; !ok {
		fail(w, 400, errors.New("auth_type must be bearer, header, query, basic, oauth2, github_app, session or none"))
		return
	}
	if v.AuthType == "oauth2" {
		v.TokenURL, v.TokenScope = strings.TrimSpace(v.TokenURL), strings.Join(strings.Fields(v.TokenScope), " ")
		if v.TokenAuth == "" {
			v.TokenAuth = "basic"
		}
		if err := proxy.ValidateTokenSettings(v); err != nil {
			fail(w, 400, err)
			return
		}
	} else {
		v.TokenURL, v.TokenScope, v.TokenAuth = "", "", ""
	}
	if v.AuthType == "session" {
		// The password only ever goes to the base URL's origin, which
		// the origin lock already guards.
		if err := proxy.ValidateLogin(v); err != nil {
			fail(w, 400, err)
			return
		}
	} else {
		v.Login = nil
	}
	if (v.AuthType == "header" || v.AuthType == "query") && strings.TrimSpace(v.AuthName) == "" {
		fail(w, 400, errors.New("auth_name is required for header and query auth"))
		return
	}
	if v.MaxRespKB <= 0 {
		v.MaxRespKB = 1024
	}
	if v.MaxRespKB > 10240 {
		v.MaxRespKB = 10240
	}
	if v.TimeoutS <= 0 || v.TimeoutS > 300 {
		v.TimeoutS = 30
	}
	v.BaseURL = strings.TrimRight(strings.TrimSpace(v.BaseURL), "/")
	if _, err := proxy.ValidateBaseURL(v); err != nil {
		fail(w, 400, err)
		return
	}
	if err := proxy.ValidateExtraHeaders(v); err != nil {
		fail(w, 400, err)
		return
	}
	if err := proxy.ValidateDefaultHeaders(v); err != nil {
		fail(w, 400, err)
		return
	}
	ft, err := proxy.NormTypes(v.FileTypes)
	if err != nil {
		fail(w, 400, fmt.Errorf("file_types: %w", err))
		return
	}
	v.FileTypes = ft
	if err := s.E.S.SaveService(v); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			err = errors.New("a service with that name exists")
		}
		fail(w, 400, err)
		return
	}
	if wipe {
		s.E.S.DB.Exec(`DELETE FROM credentials WHERE service_id=?`, v.ID)
	}
	s.E.P.Forget(v.ID)
	out, _ := s.E.S.Service(s.owner(r), v.ID)
	writeJSON(w, 200, out)
}

// setTrustNote hides (or shows again) the "only add APIs you trust" note
// on the new service screen, for this user.
func (s *Server) setTrustNote(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Hidden bool `json:"hidden"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.E.S.SetTrustNoteHidden(s.owner(r), in.Hidden); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"trust_note_hidden": in.Hidden})
}

func (s *Server) deleteService(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	s.E.S.DeleteService(s.owner(r), v.ID)
	s.E.P.Forget(v.ID)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// putSecret takes either {"envelope":{...}} (sealed in the browser) or {"value":"..."}.
// Secrets are write-only: no endpoint ever returns them.
func (s *Server) putSecret(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	field := r.PathValue("field")
	var in struct {
		Envelope *seal.TransportEnvelope `json:"envelope"`
		Value    *string                 `json:"value"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	var plain []byte
	switch {
	case in.Envelope != nil:
		p, err := seal.OpenTransport(s.E.Transport, *in.Envelope, "credential:"+v.ID+":"+field)
		if err != nil {
			fail(w, 400, err)
			return
		}
		plain = p
	case in.Value != nil && !s.RequireEncrypted:
		plain = []byte(*in.Value)
	default:
		fail(w, 400, errors.New("send an encrypted envelope (plaintext secrets are disabled)"))
		return
	}
	if len(plain) == 0 || len(plain) > 16<<10 {
		fail(w, 400, errors.New("secret must be 1 byte to 16 KB"))
		return
	}
	if v.AuthType == "github_app" {
		var err error
		switch field {
		case "app_id":
			err = proxy.ValidateAppID(string(plain))
		case "installation_id":
			err = proxy.ValidateInstallationID(string(plain))
		case "private_key":
			_, err = proxy.ParseRSAKey(string(plain))
		}
		if err != nil {
			fail(w, 400, err)
			return
		}
	}
	if err := s.E.SetSecret(v, field, plain); err != nil {
		fail(w, 400, err)
		return
	}
	// Secrets this short are redacted only next to their auth label (see
	// proxy.shortForms), so the UI tells the user.
	short := len(plain) < 6 && field != "username" && field != "client_id" && !proxy.PublicFields[field]
	writeJSON(w, 200, map[string]any{"ok": true, "encrypted_in_transit": in.Envelope != nil, "short": short})
}

func (s *Server) importSpec(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in struct {
		Text string `json:"text"`
		URL  string `json:"url"`
		// A spec that "Test connection" found: the probe step and check
		// path. It is fetched from the service's own origin with the token.
		ProbeStep *int   `json:"probe_step"`
		ProbePath string `json:"probe_path"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	doc := []byte(in.Text)
	if in.ProbeStep != nil {
		d, err := s.E.FetchSpec(r.Context(), v, in.ProbePath, *in.ProbeStep)
		if err != nil {
			fail(w, 400, err)
			return
		}
		doc = d
	} else if in.URL != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		d, err := s.E.P.Fetch(ctx, v, in.URL, 20<<20)
		if err != nil {
			fail(w, 400, err)
			return
		}
		doc = d
	}
	res, err := spec.Parse(doc)
	if err != nil {
		fail(w, 400, err)
		return
	}
	// A docs page or an empty spec parses (YAML takes almost anything), so
	// "imported 0" would look like success while search stays empty.
	if len(res.Ops) == 0 {
		fail(w, 400, errors.New("no API operations found: is this the OpenAPI or Swagger document itself (JSON or YAML), not a docs page?"))
		return
	}
	v.Ops = res.Ops
	if err := s.E.S.SaveService(v); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"title": res.Title, "version": res.Version, "operations": len(res.Ops), "server": res.Server, "base_path": res.BasePath})
}

func (s *Server) tree(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	rs, _ := s.E.S.Rules(v.ID)
	disc, _ := s.E.S.DiscoveredList(v.ID)
	sug, _ := s.E.S.SuggestedList(v.ID)
	ops := v.Ops
	if ops == nil {
		ops = []store.Op{}
	}
	// Name the key behind each suggestion, and say whether it can be allowed
	// for that key alone: only when the service rules already allow it.
	keys := map[string]string{}
	if ks, err := s.E.S.AgentKeys(s.owner(r)); err == nil {
		for _, k := range ks {
			keys[k.ID] = k.Name
		}
	}
	type sugItem struct {
		store.Suggested
		KeyName string `json:"key_name,omitempty"`
		KeyOnly bool   `json:"key_only,omitempty"`
	}
	sugs := make([]sugItem, 0, len(sug))
	for _, x := range sug {
		it := sugItem{Suggested: x, KeyName: keys[x.KeyID]}
		if d := rules.Decide(rs, x.Method, x.Path, v.CaseInsensitive); x.KeyID != "" && d != nil && d.Effect == rules.Allow {
			it.KeyOnly = true
		}
		sugs = append(sugs, it)
	}
	declined, _ := s.E.S.DeclinedList(v.ID)
	notes, _ := s.E.S.PathNotes(v.ID)
	if notes == nil {
		notes = []store.PathNote{}
	}
	writeJSON(w, 200, map[string]any{"service": v, "ops": ops, "rules": rs, "discovered": disc, "suggested": sugs, "declined": declined, "notes": notes})
}

// putNote writes, replaces or (blank) clears a path note as the user. A note
// never changes access, so it needs no confirmation.
func (s *Server) putNote(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in struct{ Method, Path, Note string }
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	m, err := rules.NormMethod(strings.ToUpper(strings.TrimSpace(in.Method)))
	if err != nil || !strings.HasPrefix(in.Path, "/") {
		fail(w, 400, errors.New("method and path required"))
		return
	}
	if err := s.E.S.SetPathNote(v.ID, m, in.Path, core.CleanPathNote(in.Note), ""); err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// cleanRules checks and de-duplicates a rule set sent by the UI.
func cleanRules(in []rules.Rule) ([]rules.Rule, error) {
	seen := map[string]bool{}
	out := make([]rules.Rule, 0, len(in))
	for _, x := range in {
		x.Method = strings.ToUpper(strings.TrimSpace(x.Method))
		if x.Method != "*" {
			if _, err := rules.NormMethod(x.Method); err != nil || x.Method == "HEAD" {
				return nil, fmt.Errorf("rule method %q", x.Method)
			}
		}
		if err := rules.ValidatePattern(x.Pattern); err != nil {
			return nil, fmt.Errorf("rule %s: %w", x.Pattern, err)
		}
		if !x.Effect.Valid() {
			return nil, errors.New("effect must be allow, ask or deny")
		}
		k := x.Method + " " + x.Pattern
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, rules.Rule{Method: x.Method, Pattern: x.Pattern, Effect: x.Effect, Purpose: core.CleanNote(x.Purpose), PurposeBy: x.PurposeBy})
	}
	return out, nil
}

// keepPurposeBy credits a rule's purpose to the agent that wrote it only
// while the text is unchanged; once the user edits it, it is theirs. The UI
// can't claim an agent wrote something it didn't.
func keepPurposeBy(old, next []rules.Rule) {
	by := map[string]rules.Rule{}
	for _, r := range old {
		by[r.Method+" "+r.Pattern] = r
	}
	for i := range next {
		o, ok := by[next[i].Method+" "+next[i].Pattern]
		if ok && o.PurposeBy != "" && o.Purpose == next[i].Purpose {
			next[i].PurposeBy = o.PurposeBy
		} else {
			next[i].PurposeBy = ""
		}
	}
}

func (s *Server) putRules(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in []rules.Rule
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	out, err := cleanRules(in)
	if err != nil {
		fail(w, 400, err)
		return
	}
	old, err := s.E.S.Rules(v.ID)
	if err != nil {
		fail(w, 500, err)
		return
	}
	keepPurposeBy(old, out)
	if err := s.E.S.ReplaceRules(r.Context(), v.ID, out); err != nil {
		fail(w, 500, err)
		return
	}
	rs, _ := s.E.S.Rules(v.ID)
	writeJSON(w, 200, rs)
}

// ownKey returns the caller's agent key named in the path, or writes 404.
func (s *Server) ownKey(w http.ResponseWriter, r *http.Request) *store.AgentKey {
	k, err := s.E.S.AgentKey(r.PathValue("key"))
	if err != nil || k == nil || k.OwnerID != s.owner(r) {
		fail(w, 404, errors.New("no such agent key"))
		return nil
	}
	return k
}

// keyAccess lists the user's agent keys as one service sees them: whether
// each may use it, and the key's own rules there.
func (s *Server) keyAccess(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	ks, err := s.E.S.AgentKeys(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	type item struct {
		ID      string       `json:"id"`
		Name    string       `json:"name"`
		Revoked bool         `json:"revoked"`
		Sees    bool         `json:"sees"`
		Rules   []rules.Rule `json:"rules"`
	}
	out := []item{}
	for _, k := range ks {
		sees, _ := s.E.S.KeySees(k.ID, v.ID)
		rs, _ := s.E.S.KeyRules(v.ID, k.ID)
		out = append(out, item{k.ID, k.Name, k.Revoked, sees, rs})
	}
	writeJSON(w, 200, out)
}

// addAccess lets the listed agent keys and connected apps use a service
// (usually one just added). Keys and apps that see every service already
// can; unknown or other users' ids are skipped.
func (s *Server) addAccess(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in struct {
		Keys   []string `json:"keys"`
		Grants []string `json:"grants"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	n := 0
	for _, k := range in.Keys {
		if s.E.S.GrantKeyService(s.owner(r), k, v.ID) == nil {
			n++
		}
	}
	for _, g := range in.Grants {
		if s.E.S.GrantAddService(s.owner(r), g, v.ID) == nil {
			n++
		}
	}
	writeJSON(w, 200, map[string]int{"ok": n})
}

// putKeyRules sets one key's own rules on a service. They can only narrow
// what the service rules allow.
func (s *Server) putKeyRules(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	k := s.ownKey(w, r)
	if k == nil {
		return
	}
	var in []rules.Rule
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	out, err := cleanRules(in)
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.E.S.ReplaceKeyRules(r.Context(), v.ID, k.ID, out); err != nil {
		fail(w, 500, err)
		return
	}
	rs, _ := s.E.S.KeyRules(v.ID, k.ID)
	writeJSON(w, 200, rs)
}

// putKeyServices limits a key to some services, or lets it see all of them.
func (s *Server) putKeyServices(w http.ResponseWriter, r *http.Request) {
	k := s.ownKey(w, r)
	if k == nil {
		return
	}
	var in struct {
		All      bool     `json:"all"`
		Services []string `json:"services"`
		ReadOnly *bool    `json:"read_only"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.E.S.SetKeyServices(s.owner(r), k.ID, in.All, in.Services); err != nil {
		fail(w, 400, err)
		return
	}
	if in.ReadOnly != nil {
		if err := s.E.S.SetKeyReadOnly(s.owner(r), k.ID, *in.ReadOnly); err != nil {
			fail(w, 400, err)
			return
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) check(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in struct{ Method, Path string }
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	m, err := rules.NormMethod(in.Method)
	if err != nil {
		writeJSON(w, 200, map[string]string{"decision": "deny", "why": err.Error()})
		return
	}
	// The tester takes a query too (?api=X&method=list), for rules with
	// query conditions.
	rawPath, rawQ := rules.Split(in.Path)
	p, err := rules.Canonical(rawPath)
	if err != nil {
		writeJSON(w, 200, map[string]string{"decision": "deny", "why": "path rejected: " + err.Error()})
		return
	}
	if proxy.LoginPath(v, p) {
		writeJSON(w, 200, map[string]string{"decision": "deny", "why": "the login path is never open to agents"})
		return
	}
	rs, _ := s.E.S.Rules(v.ID)
	if q, err := url.ParseQuery(rawQ); err == nil && len(q) > 0 {
		p += "?" + q.Encode()
	}
	x := rules.Decide(rs, m, p, v.CaseInsensitive)
	if x == nil {
		writeJSON(w, 200, map[string]string{"decision": "deny", "why": "no rule matches (default deny)"})
		return
	}
	writeJSON(w, 200, map[string]string{"decision": string(x.Effect), "why": x.Method + " " + x.Pattern})
}

// Agent-proposed services. Accepting one doesn't create anything: the user
// creates the service in the usual form (prefilled), then accept moves the
// proposed paths into that service's review list.

func (s *Server) listServiceSuggestions(w http.ResponseWriter, r *http.Request) {
	list, err := s.E.S.SuggestedServices(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	grants, _ := s.E.S.Grants(s.owner(r))
	type view struct {
		*store.SuggestedService
		GrantID string `json:"grant_id,omitempty"` // the connected app that proposed it
	}
	out := make([]view, len(list))
	for i, x := range list {
		out[i] = view{SuggestedService: x}
		if x.KeyID == "" {
			out[i].GrantID = proposerGrant(x.Agent, grants)
		}
	}
	writeJSON(w, 200, out)
}

// proposerGrant finds the connected app behind a proposal's agent label.
// Calls through a connected app carry no key id, only the label, which ends
// in " #" and the last 6 characters of the app's agent id (see
// store.AgentLabel). The name part is ignored, since the app may have been
// renamed since. It returns "" unless exactly one app matches.
func proposerGrant(agent string, grants []*store.OAuthGrant) string {
	i := strings.LastIndex(agent, " #")
	if i < 0 || len(agent)-i-2 != 6 {
		return ""
	}
	tail, found := agent[i+2:], ""
	for _, g := range grants {
		if aid := store.GrantAgentID(g.ID); len(aid) > 6 && aid[len(aid)-6:] == tail {
			if found != "" {
				return ""
			}
			found = g.ID
		}
	}
	return found
}

func (s *Server) serviceSuggestion(w http.ResponseWriter, r *http.Request) *store.SuggestedService {
	x, err := s.E.S.SuggestedServiceByID(s.owner(r), r.PathValue("id"))
	if err != nil || x == nil {
		fail(w, 404, errors.New("no such suggestion"))
		return nil
	}
	return x
}

func (s *Server) acceptServiceSuggestion(w http.ResponseWriter, r *http.Request) {
	x := s.serviceSuggestion(w, r)
	if x == nil {
		return
	}
	var in struct {
		ServiceID string `json:"service_id"`
		GrantKey  bool   `json:"grant_key"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	svc, err := s.E.S.Service(s.owner(r), in.ServiceID)
	if err != nil || svc == nil {
		fail(w, 400, errors.New("create the service first, then accept"))
		return
	}
	paths := x.Paths[:0:0]
	for _, p := range x.Paths {
		if !proxy.LoginPath(svc, p.Path) { // never queue the login path for review
			paths = append(paths, p)
		}
	}
	if len(paths) > 0 {
		if _, _, err := s.E.S.AddSuggested(svc.ID, x.Agent, x.KeyID, paths); err != nil {
			fail(w, 500, err)
			return
		}
	}
	if in.GrantKey && x.KeyID != "" {
		if err := s.E.S.GrantKeyService(s.owner(r), x.KeyID, svc.ID); err != nil {
			fail(w, 500, err)
			return
		}
	}
	s.E.S.DeleteSuggestedService(s.owner(r), x.ID)
	// queued lets the UI's "Approve as suggested" allow exactly these.
	queued := make([]map[string]string, 0, len(paths))
	for _, p := range paths {
		queued = append(queued, map[string]string{"method": p.Method, "path": p.Path})
	}
	writeJSON(w, 200, map[string]any{"ok": true, "paths": len(paths), "queued": queued})
}

func (s *Server) declineServiceSuggestion(w http.ResponseWriter, r *http.Request) {
	if x := s.serviceSuggestion(w, r); x != nil {
		s.E.S.DeclineSuggestedService(s.owner(r), x.ID)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

// ignoreServiceSuggestion drops a proposal as if it was never made: no
// decline is kept, so the agent may propose it again any time.
func (s *Server) ignoreServiceSuggestion(w http.ResponseWriter, r *http.Request) {
	if x := s.serviceSuggestion(w, r); x != nil {
		if err := s.E.S.DeleteSuggestedService(s.owner(r), x.ID); err != nil {
			fail(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

func (s *Server) listDeclinedServices(w http.ResponseWriter, r *http.Request) {
	list, err := s.E.S.DeclinedServices(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, list)
}

// restoreServiceSuggestion undoes a decline: the proposal is back for review.
func (s *Server) restoreServiceSuggestion(w http.ResponseWriter, r *http.Request) {
	if x := s.serviceSuggestion(w, r); x != nil {
		s.E.S.RestoreSuggestedService(s.owner(r), x.ID)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

// allowDeclined allows a path the user declined earlier: reads as allow,
// changes as ask unless writes is "allow".
func (s *Server) allowDeclined(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in struct {
		Method string `json:"method"`
		Path   string `json:"path"`
		Writes string `json:"writes"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	if in.Writes != "" && in.Writes != "ask" && in.Writes != "allow" {
		fail(w, 400, errors.New("writes must be ask or allow"))
		return
	}
	dl, err := s.E.S.DeclinedList(v.ID)
	if err != nil {
		fail(w, 500, err)
		return
	}
	found := false
	for _, x := range dl {
		found = found || (x.Method == in.Method && x.Path == in.Path)
	}
	if !found {
		fail(w, 400, fmt.Errorf("%s %s was not declined recently", in.Method, in.Path))
		return
	}
	rs, err := s.E.S.Rules(v.ID)
	if err != nil {
		fail(w, 500, err)
		return
	}
	eff := rules.Ask
	if core.ReadMethod(in.Method) || in.Writes == "allow" {
		eff = rules.Allow
	}
	replaced := false
	for i := range rs {
		if rs[i].Method == in.Method && rs[i].Pattern == in.Path {
			rs[i].Effect, replaced = eff, true
		}
	}
	if !replaced {
		rs = append(rs, rules.Rule{Method: in.Method, Pattern: in.Path, Effect: eff})
	}
	if err := s.E.S.ReplaceRules(r.Context(), v.ID, rs); err != nil {
		fail(w, 500, err)
		return
	}
	s.E.S.Undecline(v.ID, in.Method, in.Path)
	writeJSON(w, 200, map[string]string{"effect": string(eff)})
}

func (s *Server) clearDiscovered(w http.ResponseWriter, r *http.Request) {
	if v := s.svc(w, r); v != nil {
		s.E.S.ClearDiscovered(v.ID)
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

func (s *Server) listKeys(w http.ResponseWriter, r *http.Request) {
	k, err := s.E.S.AgentKeys(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, k)
}

func (s *Server) createKey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name    string
		Expires int64 `json:"expires"` // unix ms; 0 = never
	}
	if err := readJSON(r, &in); err != nil || strings.TrimSpace(in.Name) == "" || len(in.Name) > 60 {
		fail(w, 400, errors.New("name required (max 60 chars)"))
		return
	}
	if in.Expires < 0 || in.Expires > maxExpiry {
		fail(w, 400, errors.New("expires must be 0 (never) or a date before the year 3000"))
		return
	}
	plain, k := mcpsrv.NewAgentKey(s.owner(r), strings.TrimSpace(in.Name))
	k.Expires = in.Expires
	if err := s.E.S.AddAgentKey(k); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]string{"id": k.ID, "name": k.Name, "key": plain})
}

func (s *Server) revokeKey(w http.ResponseWriter, r *http.Request) {
	s.E.S.RevokeAgentKey(s.owner(r), r.PathValue("id"))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	a, err := s.E.S.AuditList(s.owner(r), q.Get("service"), q.Get("decision"), limit)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, a)
}

// usage sums the audit log for the usage view: calls over time, tokens
// saved by compact output, and the latest status of each service.
func (s *Server) usage(w http.ResponseWriter, r *http.Request) {
	bucket, n := int64(time.Hour/time.Millisecond), 24
	switch r.URL.Query().Get("range") {
	case "7d":
		bucket, n = int64(6*time.Hour/time.Millisecond), 28
	case "30d":
		bucket, n = int64(24*time.Hour/time.Millisecond), 30
	}
	to := (time.Now().UnixMilli()/bucket + 1) * bucket
	u, err := s.E.S.Usage(s.owner(r), to, bucket, n)
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, u)
}

// Bootstrap makes sure the local admin user exists. A password from the
// environment always wins; otherwise one is generated and never shown.
func Bootstrap(e *core.Engine, user, password string, _ bool) (*store.User, error) {
	return BootstrapFile(e, user, password, "")
}

// BootstrapFile is Bootstrap that writes a generated password to saveTo
// (mode 0600) instead of the log: logs are often shipped to Loki or the like
// and read by more people than should be admin. An empty saveTo (password
// sign-in off) keeps it nowhere.
func BootstrapFile(e *core.Engine, user, password, saveTo string) (*store.User, error) {
	u, err := e.S.UserByName(user)
	if err != nil {
		return nil, err
	}
	switch {
	case password != "":
		if u == nil || !CheckPassword(u.PwHash, password) {
			u, err = e.S.UpsertUser(user, HashPassword(password), store.RoleAdmin)
		}
	case u == nil:
		pw := rnd()[:20]
		if saveTo != "" {
			// Written before the user exists, so a failed write never
			// leaves an admin whose password nobody knows.
			if err := os.WriteFile(saveTo, []byte(pw+"\n"), 0o600); err != nil {
				return nil, fmt.Errorf("could not save the generated admin password (%w); set SPAREKEY_ADMIN_PASSWORD_FILE instead", err)
			}
			os.Chmod(saveTo, 0o600) // an existing file keeps its old mode otherwise
		}
		u, err = e.S.UpsertUser(user, HashPassword(pw), store.RoleAdmin)
		if saveTo != "" && err == nil {
			log.Printf("created admin user %q; its generated password is in %s (set SPAREKEY_ADMIN_PASSWORD_FILE to manage it)", user, saveTo)
		}
	}
	return u, err
}

type suggestedReq struct {
	Items []store.Suggested `json:"items"`
	All   bool              `json:"all"`
	// KeyOnly allows each item only for the agent key that proposed it,
	// which works when the service rules already allow it.
	KeyOnly bool `json:"key_only"`
	// Writes is how approved POST, PUT, PATCH and DELETE paths are added:
	// "allow", or "ask" (the default: each call waits for the user's OK).
	Writes string `json:"writes"`
	// Effect, when set ("allow" or "ask"), applies to every item, reads
	// included, and wins over Writes: it is the button the user pressed.
	Effect string `json:"effect"`
}

// approveSuggested turns the chosen suggestions into exact rules (allow for
// reads; ask for writes unless the user picks allow) and removes them from
// the review list. Only reachable from the admin UI.
func (s *Server) approveSuggested(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in suggestedReq
	if err := readJSON(r, &in); err != nil || len(in.Items) == 0 {
		fail(w, 400, errors.New("items required"))
		return
	}
	if in.Writes != "" && in.Writes != "ask" && in.Writes != "allow" {
		fail(w, 400, errors.New("writes must be ask or allow"))
		return
	}
	if in.Effect != "" && in.Effect != "ask" && in.Effect != "allow" {
		fail(w, 400, errors.New("effect must be ask or allow"))
		return
	}
	effect := func(m string) rules.Effect {
		if in.Effect != "" {
			return rules.Effect(in.Effect)
		}
		if core.ReadMethod(m) || in.Writes == "allow" {
			return rules.Allow
		}
		return rules.Ask
	}
	pending, _ := s.E.S.SuggestedList(v.ID)
	byPath := map[string]store.Suggested{}
	for _, x := range pending {
		byPath[x.Method+" "+x.Path] = x
	}
	rs, err := s.E.S.Rules(v.ID)
	if err != nil {
		fail(w, 500, err)
		return
	}
	// keyAdds collects, per agent key, paths to add to that key's own rules.
	keyAdds := map[string][]store.Suggested{}
	for _, x := range in.Items {
		k := x.Method + " " + x.Path
		p, ok := byPath[k]
		if !ok {
			fail(w, 400, fmt.Errorf("%s is not in the suggestion list", k))
			return
		}
		if in.KeyOnly {
			// Only for the proposing key, and only where the service rules
			// already allow it: key rules never widen the service.
			d := rules.Decide(rs, p.Method, p.Path, v.CaseInsensitive)
			if p.KeyID == "" || d == nil || d.Effect != rules.Allow {
				fail(w, 400, fmt.Errorf("%s can't be allowed for one key: the service rules don't allow it yet", k))
				return
			}
			keyAdds[p.KeyID] = append(keyAdds[p.KeyID], p)
			continue
		}
		// The rule keeps what the agent said it needs the path for (or,
		// without that, what it said the path does), credited to the agent.
		why := p.Purpose
		if why == "" {
			why = p.Note
		}
		by := ""
		if why != "" {
			by = p.Agent
			if by == "" {
				by = "an agent"
			}
		}
		replaced := false
		for i := range rs {
			if rs[i].Method == x.Method && rs[i].Pattern == x.Path {
				rs[i].Effect, replaced = effect(x.Method), true
				if rs[i].Purpose == "" && why != "" {
					rs[i].Purpose, rs[i].PurposeBy = why, by
				}
			}
		}
		if !replaced {
			rs = append(rs, rules.Rule{Method: x.Method, Pattern: x.Path, Effect: effect(x.Method), Purpose: why, PurposeBy: by})
		}
		// The agent's note on how to call it becomes the path note, unless
		// one is there already.
		if p.Note != "" {
			if old, _ := s.E.S.PathNote(v.ID, p.Method, p.Path); old == nil {
				s.E.S.SetPathNote(v.ID, p.Method, p.Path, p.Note, cmp.Or(p.Agent, "an agent"))
			}
		}
		// A key with its own allow list on this service would still be
		// blocked, so the path goes on its list too.
		if p.KeyID != "" {
			keyAdds[p.KeyID] = append(keyAdds[p.KeyID], p)
		}
	}
	if !in.KeyOnly {
		if err := s.E.S.ReplaceRules(r.Context(), v.ID, rs); err != nil {
			fail(w, 500, err)
			return
		}
	}
	for key, items := range keyAdds {
		if kk, _ := s.E.S.AgentKey(key); kk == nil || kk.OwnerID != v.OwnerID {
			continue
		}
		krs, err := s.E.S.KeyRules(v.ID, key)
		if err != nil {
			fail(w, 500, err)
			return
		}
		hasAllow := false
		for _, x := range krs {
			hasAllow = hasAllow || x.Effect == rules.Allow
		}
		if !in.KeyOnly && !hasAllow {
			continue
		}
		for _, x := range items {
			replaced := false
			for i := range krs {
				if krs[i].Method == x.Method && krs[i].Pattern == x.Path {
					krs[i].Effect, replaced = rules.Allow, true
				}
			}
			if !replaced {
				krs = append(krs, rules.Rule{Method: x.Method, Pattern: x.Path, Effect: rules.Allow})
			}
		}
		if err := s.E.S.ReplaceKeyRules(r.Context(), v.ID, key, krs); err != nil {
			fail(w, 500, err)
			return
		}
	}
	s.E.S.RemoveSuggested(v.ID, in.Items)
	for _, x := range in.Items {
		s.E.S.Undecline(v.ID, x.Method, x.Path)
	}
	writeJSON(w, 200, map[string]int{"approved": len(in.Items)})
}

// dropSuggested takes suggestions off the review list. Declining also
// remembers them for DeclinedFor, so the agent can't propose them again
// meanwhile; ignoring drops them as if they were never made.
func (s *Server) dropSuggested(decline bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := s.svc(w, r)
		if v == nil {
			return
		}
		var in suggestedReq
		if err := readJSON(r, &in); err != nil {
			fail(w, 400, err)
			return
		}
		items := in.Items
		if in.All {
			items = nil
		} else if len(items) == 0 {
			fail(w, 400, errors.New("items or all required"))
			return
		}
		if decline {
			if err := s.E.S.Decline(v.ID, items); err != nil {
				fail(w, 500, err)
				return
			}
		}
		if err := s.E.S.RemoveSuggested(v.ID, items); err != nil {
			fail(w, 500, err)
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	}
}

// probePlan lists the GETs "Test connection" may make, in order.
func (s *Server) probePlan(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	writeJSON(w, 200, map[string]any{"base": strings.TrimRight(v.BaseURL, "/"), "has_spec": len(v.Ops) > 0,
		"steps": core.ProbePlan(v, r.URL.Query().Get("path"))})
}

// probeGap keeps "Test connection" to one request a second per service, so
// a run of guesses doesn't look like a scan to a WAF or fail2ban.
const probeGap = time.Second

// pace waits until this service may be probed again.
func (s *Server) pace(r *http.Request, id string) error {
	s.mu.Lock()
	if s.lastProbe == nil {
		s.lastProbe = map[string]time.Time{}
	}
	now := time.Now()
	at := s.lastProbe[id].Add(probeGap)
	if at.Before(now) {
		at = now
	}
	s.lastProbe[id] = at
	for k, t := range s.lastProbe {
		if now.Sub(t) > time.Minute {
			delete(s.lastProbe, k)
		}
	}
	s.mu.Unlock()
	select {
	case <-time.After(time.Until(at)):
		return nil
	case <-r.Context().Done():
		return r.Context().Err()
	}
}

// probe runs one step of the plan: a GET with the credential injected.
// It returns the status and a hint, never the body.
func (s *Server) probe(w http.ResponseWriter, r *http.Request) {
	v := s.svc(w, r)
	if v == nil {
		return
	}
	var in struct {
		Path string `json:"path"`
		Step int    `json:"step"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.pace(r, v.ID); err != nil {
		return
	}
	writeJSON(w, 200, s.E.ProbeStepAt(r.Context(), v, in.Path, in.Step))
}

func originOf(u string) string { return store.Origin(u) }
