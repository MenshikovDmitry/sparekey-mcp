// Package oauth makes sparekey an OAuth 2.1 authorization server for MCP
// clients (claude.ai, Claude Desktop, Cursor and others). Clients register
// themselves (RFC 7591), the user signs in through the OIDC provider and
// approves the client, and the client gets an opaque access token and a
// refresh token that rotates. Tokens are stored hashed.
package oauth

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
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"

	"sparekey-mcp/internal/clientip"
	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/store"
)

type Server struct {
	S             *store.Store
	SSO           *sso.Provider
	Issuer        string // public base URL of the MCP listener, no trailing slash
	AccessTTL     time.Duration
	RefreshTTL    time.Duration
	BootstrapUser string
	// Fetch gets client metadata documents (CIMD). It must refuse private
	// addresses; nil turns CIMD off.
	Fetch *http.Client
	// Proxies are the reverse proxies whose X-Forwarded-For is believed,
	// for per-client registration limits.
	Proxies clientip.Trusted

	mu       sync.Mutex
	cimd     map[string]*cimdEntry
	consents map[string]*consent
	codes    map[string]*code
	hits     map[string][]time.Time // token requests per client, for the limit
}

type authReq struct {
	ClientID, ClientName, RedirectURI, Challenge, State string
	Offline                                             bool // asked for offline_access
}

type consent struct {
	req     *authReq
	user    string
	binding string
	exp     time.Time
	svcs    []string // the user's service ids when the page was shown
}

type code struct {
	req   *authReq
	user  string
	lim   limits
	exp   time.Time
	used  bool
	grant string // set once used, so a replayed code revokes what it made
}

// reuseGrace: a refresh token replayed this soon after rotation is refused
// but not treated as theft (clients retry after network errors).
var reuseGrace = time.Minute

const (
	codeTTL        = 5 * time.Minute
	consentTTL     = 10 * time.Minute
	tokenLimit     = 30 // token requests per client per minute
	regLimit       = 60 // client registrations per address per hour
	maxClients     = 5000
	unusedClientAt = time.Hour // registered clients with no grant are removed after this
	flowCookie     = "sk_oauth"
	accessPrefix   = "skt_"
	refreshPrefix  = "skr_"
)

func (s *Server) init() {
	s.mu.Lock()
	if s.codes == nil {
		s.codes, s.consents, s.hits, s.cimd = map[string]*code{}, map[string]*consent{}, map[string][]time.Time{}, map[string]*cimdEntry{}
	}
	s.mu.Unlock()
}

// Resource is the protected resource: the MCP endpoint.
func (s *Server) Resource() string { return s.Issuer + "/mcp" }

// MetadataURL is sent with a 401 so clients find the authorization server.
func (s *Server) MetadataURL() string { return s.Issuer + "/.well-known/oauth-protected-resource/mcp" }

func (s *Server) secure() bool { return strings.HasPrefix(s.Issuer, "https://") }

// Routes adds the OAuth endpoints to the MCP listener's mux.
func (s *Server) Routes(mux *http.ServeMux) {
	s.init()
	mux.HandleFunc("GET /.well-known/oauth-protected-resource", cors(s.prm(s.Issuer)))
	mux.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", cors(s.prm(s.Resource())))
	mux.HandleFunc("GET /.well-known/oauth-authorization-server", cors(s.asMeta))
	mux.HandleFunc("OPTIONS /.well-known/{x...}", cors(nil))
	mux.HandleFunc("POST /oauth/register", cors(s.register))
	mux.HandleFunc("POST /oauth/token", cors(s.token))
	mux.HandleFunc("POST /oauth/revoke", cors(s.revoke))
	mux.HandleFunc("OPTIONS /oauth/{x}", cors(nil))
	mux.HandleFunc("GET /oauth/authorize", s.authorize)
	mux.HandleFunc("GET /oauth/callback", s.callback)
	mux.HandleFunc("POST /oauth/consent", s.consent)
	mux.HandleFunc("GET /oauth/style.css", style)
}

// Prune drops expired codes and consents and old OAuth rows; call it now and then.
func (s *Server) Prune() {
	s.init()
	now := time.Now()
	s.mu.Lock()
	for k, c := range s.codes {
		if now.After(c.exp) {
			delete(s.codes, k)
		}
	}
	for k, c := range s.consents {
		if now.After(c.exp) {
			delete(s.consents, k)
		}
	}
	for k, e := range s.cimd {
		if now.After(e.exp) {
			delete(s.cimd, k)
		}
	}
	for k, ts := range s.hits {
		if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > time.Minute {
			delete(s.hits, k)
		}
	}
	s.mu.Unlock()
	s.S.PruneOAuth(unusedClientAt)
}

// cors lets browser-based clients (the MCP Inspector, web apps) use the
// public endpoints. They need no cookies, so any origin is fine.
func cors(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, MCP-Protocol-Version")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		if r.Method == http.MethodOptions || h == nil {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h(w, r)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func oauthErr(w http.ResponseWriter, code int, kind, desc string) {
	if code == 401 {
		w.Header().Set("WWW-Authenticate", `Basic realm="sparekey"`)
	}
	writeJSON(w, code, map[string]string{"error": kind, "error_description": desc})
}

func rnd() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func hash(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// ---- metadata ----

// prm serves protected resource metadata (RFC 9728) for resource: the MCP
// endpoint at its own path, the base URL at the root.
func (s *Server) prm(resource string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"resource":                 resource,
			"authorization_servers":    []string{s.Issuer},
			"bearer_methods_supported": []string{"header"},
			"scopes_supported":         scopes,
			"resource_name":            "sparekey",
		})
	}
}

// scopes: mcp is everything a sign-in allows; offline_access is accepted
// for clients that ask for it (refresh tokens are issued either way).
var scopes = []string{"mcp", "offline_access"}

func (s *Server) asMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"scopes_supported":                               scopes,
		"client_id_metadata_document_supported":          s.Fetch != nil,
		"issuer":                                         s.Issuer,
		"authorization_endpoint":                         s.Issuer + "/oauth/authorize",
		"token_endpoint":                                 s.Issuer + "/oauth/token",
		"registration_endpoint":                          s.Issuer + "/oauth/register",
		"revocation_endpoint":                            s.Issuer + "/oauth/revoke",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none", "client_secret_post", "client_secret_basic"},
		"revocation_endpoint_auth_methods_supported":     []string{"none", "client_secret_post", "client_secret_basic"},
		"authorization_response_iss_parameter_supported": true,
	})
}

// okResource accepts the MCP endpoint (RFC 8707), and the base URL, which
// some clients send instead.
func (s *Server) okResource(v string) bool {
	v = strings.TrimRight(v, "/")
	return v == s.Resource() || v == s.Issuer
}

// ---- registration (RFC 7591) ----

var badSchemes = map[string]bool{"javascript": true, "data": true, "file": true, "vbscript": true, "about": true, "blob": true,
	"ftp": true, "ws": true, "wss": true, "": true}

// validRedirect allows https, http to this machine only (native apps,
// RFC 8252), and app schemes such as cursor://.
func validRedirect(raw string) bool {
	if len(raw) > 2000 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil || badSchemes[strings.ToLower(u.Scheme)] {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return u.Host != ""
	case "http":
		h := u.Hostname()
		return h == "localhost" || h == "127.0.0.1" || h == "::1"
	}
	return true
}

func cleanName(s string) string {
	b := strings.Builder{}
	for _, c := range strings.TrimSpace(s) {
		if c >= 0x20 && c != 0x7f {
			b.WriteRune(c)
		}
	}
	out := []rune(b.String())
	if len(out) > 80 {
		out = out[:80]
	}
	if len(out) == 0 {
		return "MCP client"
	}
	return string(out)
}

func (s *Server) paused() bool {
	v, _ := s.S.GetMeta(store.OAuthPausedKey)
	return v == "1"
}

const pausedMsg = "New app sign-ins are paused by the sparekey admin. Try again later or ask them."

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if s.paused() {
		oauthErr(w, 503, "temporarily_unavailable", pausedMsg)
		return
	}
	var in struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
		GrantTypes   []string `json:"grant_types"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		oauthErr(w, 400, "invalid_client_metadata", "send the client metadata as JSON")
		return
	}
	ip := s.Proxies.Client(r)
	if s.S.CountClientsSince(ip, time.Now().Add(-time.Hour)) >= regLimit || s.S.CountClients() >= maxClients {
		oauthErr(w, 429, "temporarily_unavailable", "too many client registrations; try again later")
		return
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		oauthErr(w, 400, "invalid_redirect_uri", "give 1 to 10 redirect_uris")
		return
	}
	for _, u := range in.RedirectURIs {
		if !validRedirect(u) {
			oauthErr(w, 400, "invalid_redirect_uri", "redirect URIs must be https, http on localhost, or an app scheme, without a fragment: "+u)
			return
		}
	}
	for _, g := range in.GrantTypes {
		if g != "authorization_code" && g != "refresh_token" {
			oauthErr(w, 400, "invalid_client_metadata", "grant type "+g+" is not supported")
			return
		}
	}
	c := &store.OAuthClient{ID: "skc_" + rnd()[:24], Name: cleanName(in.ClientName), RedirectURIs: in.RedirectURIs, CreatedBy: ip}
	method, secret := "none", ""
	if in.AuthMethod == "client_secret_post" || in.AuthMethod == "client_secret_basic" {
		method, secret = in.AuthMethod, rnd()
		c.SecretHash = hash(secret)
	}
	if err := s.S.AddOAuthClient(c); err != nil {
		log.Printf("oauth: register: %v", err)
		oauthErr(w, 500, "server_error", "could not save the client")
		return
	}
	out := map[string]any{
		"client_id": c.ID, "client_id_issued_at": c.Created / 1000, "client_name": c.Name, "redirect_uris": c.RedirectURIs,
		"token_endpoint_auth_method": method, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"},
	}
	if secret != "" {
		out["client_secret"], out["client_secret_expires_at"] = secret, 0
	}
	writeJSON(w, 201, out)
}

// ---- authorization ----

func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	if s.paused() {
		page(w, 503, "Sign-ins paused", pausedMsg, "")
		return
	}
	q := r.URL.Query()
	c, err := s.lookupClient(r.Context(), q.Get("client_id"))
	if isCIMD(q.Get("client_id")) && err != nil {
		log.Printf("oauth: client metadata %s: %v", q.Get("client_id"), err)
		page(w, 400, "This app can't sign in", "sparekey could not use the app's client metadata: "+err.Error()+".", "")
		return
	}
	if err != nil || c == nil {
		page(w, 400, "Unknown app", "This app is not registered with sparekey, or its registration expired. Remove the connector in the app and add it again.", "")
		return
	}
	ru := q.Get("redirect_uri")
	if ru == "" && len(c.RedirectURIs) == 1 {
		ru = c.RedirectURIs[0]
	}
	ok := false
	for _, x := range c.RedirectURIs {
		ok = ok || x == ru
	}
	if !ok {
		page(w, 400, "Wrong return address", "The app asked to return to an address it did not register. Nothing was sent to it.", "")
		return
	}
	// From here on, errors go back to the app, but only to an app someone
	// has connected before: anyone can register a client, and its return
	// address would make this an open redirect.
	known := s.S.ClientHasGrant(c.ID)
	back := func(kind, desc string) {
		if !known {
			page(w, 400, "This app's sign-in request is not valid", desc+".", "")
			return
		}
		redirectBack(w, r, ru, s.Issuer, url.Values{"error": {kind}, "error_description": {desc}, "state": {q.Get("state")}})
	}
	if q.Get("response_type") != "code" {
		back("unsupported_response_type", "only response_type=code is supported")
		return
	}
	ch := q.Get("code_challenge")
	if q.Get("code_challenge_method") != "S256" || len(ch) != 43 {
		back("invalid_request", "PKCE with code_challenge_method=S256 is required")
		return
	}
	if res := q.Get("resource"); res != "" && !s.okResource(res) {
		back("invalid_target", "this server only issues tokens for "+s.Resource())
		return
	}
	if s.SSO == nil {
		back("server_error", "sign-in is not configured on this sparekey")
		return
	}
	req := &authReq{ClientID: c.ID, ClientName: c.Name, RedirectURI: ru, Challenge: ch, State: q.Get("state"),
		Offline: slices.Contains(strings.Fields(q.Get("scope")), "offline_access")}
	u, binding, err := s.SSO.Start(r.Context(), s.Issuer+"/oauth/callback", req)
	if err != nil {
		log.Printf("oauth: %v", err)
		back("temporarily_unavailable", "the identity provider is not reachable")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: binding, Path: "/oauth/", HttpOnly: true, Secure: s.secure(),
		SameSite: http.SameSiteLaxMode, MaxAge: 900})
	http.Redirect(w, r, u, http.StatusFound)
}

func redirectBack(w http.ResponseWriter, r *http.Request, ru, iss string, v url.Values) {
	u, _ := url.Parse(ru) // validated at registration
	q := u.Query()
	for k, vs := range v {
		if len(vs) > 0 && vs[0] != "" {
			q.Set(k, vs[0])
		}
	}
	q.Set("iss", iss)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func cookie(r *http.Request) string {
	if c, err := r.Cookie(flowCookie); err == nil {
		return c.Value
	}
	return ""
}

func (s *Server) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		page(w, 400, "Sign-in was not completed", "The identity provider said: "+e+" "+q.Get("error_description")+". Start again from the app.", "")
		return
	}
	if s.SSO == nil {
		http.NotFound(w, r)
		return
	}
	id, data, err := s.SSO.Finish(r.Context(), q.Get("state"), q.Get("code"), cookie(r))
	if err != nil {
		log.Printf("oauth: sign-in: %v", err)
		page(w, 400, "Sign-in failed", err.Error(), "")
		return
	}
	req, _ := data.(*authReq)
	if req == nil {
		page(w, 400, "Sign-in failed", "This sign-in was not started by an app. Start again from the app.", "")
		return
	}
	u, err := s.SSO.SignIn(s.S, id, s.BootstrapUser, "")
	if err != nil {
		if errors.Is(err, sso.ErrNotAllowed) || errors.Is(err, sso.ErrDisabled) {
			log.Printf("oauth: refused %s (%s): %v", id.Email, id.Subject, err)
			page(w, 403, "No access", err.Error()+". Ask the sparekey admin to let you in.", "")
			return
		}
		log.Printf("oauth: %v", err)
		page(w, 500, "Sign-in failed", "sparekey could not save your account; see the server log.", "")
		return
	}
	cid := rnd()
	svcs, err := s.S.Services(u.ID)
	if err != nil {
		log.Printf("oauth: %v", err)
		page(w, 500, "Sign-in failed", "sparekey could not read your services; see the server log.", "")
		return
	}
	c := &consent{req: req, user: u.ID, binding: cookie(r), exp: time.Now().Add(consentTTL)}
	for _, v := range svcs {
		c.svcs = append(c.svcs, v.ID)
	}
	s.mu.Lock()
	s.consents[cid] = c
	s.mu.Unlock()
	who := u.Email
	if who == "" {
		who = u.Name
	}
	consentPage(w, req, who, cid, svcs)
}

func (s *Server) consent(w http.ResponseWriter, r *http.Request) {
	if s.paused() {
		page(w, 503, "Sign-ins paused", pausedMsg, "")
		return
	}
	if o := r.Header.Get("Origin"); o != "" && o != "null" && o != s.Issuer {
		page(w, 403, "Refused", "This approval did not come from the sparekey page.", "")
		return
	}
	r.ParseForm()
	s.mu.Lock()
	c := s.consents[r.PostForm.Get("id")]
	delete(s.consents, r.PostForm.Get("id"))
	s.mu.Unlock()
	if c == nil || time.Now().After(c.exp) || subtle.ConstantTimeCompare([]byte(c.binding), []byte(cookie(r))) != 1 {
		page(w, 400, "This approval expired", "Start again from the app.", "")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: flowCookie, Value: "", Path: "/oauth/", MaxAge: -1, HttpOnly: true, Secure: s.secure(), SameSite: http.SameSiteLaxMode})
	if r.PostForm.Get("action") != "allow" {
		redirectBack(w, r, c.req.RedirectURI, s.Issuer, url.Values{"error": {"access_denied"}, "error_description": {"the user declined"}, "state": {c.req.State}})
		return
	}
	k := rnd()
	lim := chosenLimits(r.PostForm, c.svcs)
	s.mu.Lock()
	s.codes[hash(k)] = &code{req: c.req, user: c.user, lim: lim, exp: time.Now().Add(codeTTL)}
	s.mu.Unlock()
	redirectBack(w, r, c.req.RedirectURI, s.Issuer, url.Values{"code": {k}, "state": {c.req.State}})
}

// ---- tokens ----

// client authenticates the caller of the token and revoke endpoints.
func (s *Server) client(r *http.Request) (*store.OAuthClient, bool) {
	id, secret, basic := r.BasicAuth()
	if basic {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	} else {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	c, err := s.S.OAuthClient(id)
	if err != nil || c == nil {
		return nil, false
	}
	if c.SecretHash != "" && subtle.ConstantTimeCompare([]byte(hash(secret)), []byte(c.SecretHash)) != 1 {
		return nil, false
	}
	return c, true
}

// limited says whether key has had tokenLimit failed token requests in
// the last minute.
func (s *Server) limited(key string) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	ts := s.hits[key]
	keep := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	if len(keep) == 0 {
		delete(s.hits, key)
	} else {
		s.hits[key] = keep
	}
	return len(keep) >= tokenLimit
}

// hit counts a failed token request for key.
func (s *Server) hit(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hits[key] = append(s.hits[key], time.Now())
}

func pkceOK(verifier, challenge string) bool {
	if len(verifier) < 43 || len(verifier) > 128 {
		return false
	}
	for _, c := range verifier {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._~", c)) {
			return false
		}
	}
	return subtle.ConstantTimeCompare([]byte(pkceChallenge(verifier)), []byte(challenge)) == 1
}

func pkceChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (s *Server) issue() (access, refresh string, toks []store.Tok) {
	access, refresh = accessPrefix+rnd(), refreshPrefix+rnd()
	now := time.Now()
	return access, refresh, []store.Tok{{Hash: hash(access), Kind: "access", Exp: now.Add(s.AccessTTL)},
		{Hash: hash(refresh), Kind: "refresh", Exp: now.Add(s.RefreshTTL)}}
}

func (s *Server) tokenResponse(w http.ResponseWriter, access, refresh, scope string) {
	writeJSON(w, 200, map[string]any{"access_token": access, "token_type": "Bearer", "expires_in": int(s.AccessTTL.Seconds()),
		"refresh_token": refresh, "scope": scope})
}

// RecheckFresh: a refresh asks the identity provider again when its last
// answer for the user is older than this.
const RecheckFresh = 5 * time.Minute

func grantScope(offline bool) string {
	if offline {
		return "mcp offline_access"
	}
	return "mcp"
}

func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthErr(w, 400, "invalid_request", "send a form-encoded body")
		return
	}
	c, ok := s.client(r)
	if !ok {
		oauthErr(w, 401, "invalid_client", "unknown client or wrong secret; register again")
		return
	}
	// Only failed requests count, per client and address: a client id is
	// public (claude.ai's is the same for everyone), so a shared count
	// would let a stranger block everyone's sign-ins.
	lk := c.ID + " " + s.Proxies.Client(r)
	if s.limited(lk) {
		oauthErr(w, 429, "temporarily_unavailable", "too many failed token requests; wait a minute")
		return
	}
	oauthErr := func(w http.ResponseWriter, code int, kind, desc string) {
		s.hit(lk)
		oauthErr(w, code, kind, desc)
	}
	f := r.PostForm
	switch f.Get("grant_type") {
	case "authorization_code":
		s.mu.Lock()
		k := s.codes[hash(f.Get("code"))]
		replay := k != nil && k.used
		if k != nil {
			k.used = true
		}
		s.mu.Unlock()
		if replay {
			if k.grant != "" {
				s.S.RevokeGrant("", k.grant)
			}
			oauthErr(w, 400, "invalid_grant", "this code was already used")
			return
		}
		if k == nil || time.Now().After(k.exp) || k.req.ClientID != c.ID {
			oauthErr(w, 400, "invalid_grant", "unknown or expired code")
			return
		}
		if ru := f.Get("redirect_uri"); ru != "" && ru != k.req.RedirectURI {
			oauthErr(w, 400, "invalid_grant", "redirect_uri does not match the authorization request")
			return
		}
		if !pkceOK(f.Get("code_verifier"), k.req.Challenge) {
			oauthErr(w, 400, "invalid_grant", "PKCE code_verifier does not match")
			return
		}
		if res := f.Get("resource"); res != "" && !s.okResource(res) {
			oauthErr(w, 400, "invalid_target", "this server only issues tokens for "+s.Resource())
			return
		}
		if !s.S.ActiveUser(k.user) {
			oauthErr(w, 400, "invalid_grant", "the user is disabled")
			return
		}
		access, refresh, toks := s.issue()
		g := &store.OAuthGrant{UserID: k.user, ClientID: c.ID, Resource: s.Resource(), Scope: grantScope(k.req.Offline),
			Services: k.lim.services, ReadOnly: k.lim.readOnly}
		if err := s.S.NewGrant(g, toks...); err != nil {
			log.Printf("oauth: grant: %v", err)
			oauthErr(w, 500, "server_error", "could not save the grant")
			return
		}
		s.mu.Lock()
		k.grant = g.ID
		s.mu.Unlock()
		s.tokenResponse(w, access, refresh, g.Scope)
	case "refresh_token":
		h := hash(f.Get("refresh_token"))
		t, err := s.S.OAuthToken(h)
		if err != nil || t == nil || t.Kind != "refresh" || t.Grant.ClientID != c.ID || t.Grant.Revoked || !t.UserOK || time.Now().After(t.Expires) || store.Expired(t.Grant.Expires) {
			oauthErr(w, 400, "invalid_grant", "the refresh token is not valid; sign in again")
			return
		}
		if t.Used != 0 {
			// A rotated token came back. Right after rotation it's likely a
			// client retry; later it may be a stolen copy, so end the grant.
			if time.Since(time.UnixMilli(t.Used)) > reuseGrace {
				log.Printf("oauth: refresh token reused for grant %s; revoking it", t.Grant.ID)
				s.S.RevokeGrant("", t.Grant.ID)
			}
			oauthErr(w, 400, "invalid_grant", "this refresh token was already used")
			return
		}
		// Ask the identity provider again: someone taken out of the group
		// or deactivated there loses the app here too.
		if err := s.SSO.Recheck(r.Context(), s.S, t.Grant.UserID, RecheckFresh); err != nil {
			oauthErr(w, 400, "invalid_grant", "you no longer have access to sparekey; ask the admin")
			return
		}
		access, refresh, toks := s.issue()
		if ok, err := s.S.Rotate(h, t.Grant.ID, toks...); err != nil || !ok {
			oauthErr(w, 400, "invalid_grant", "this refresh token was already used")
			return
		}
		s.tokenResponse(w, access, refresh, t.Grant.Scope)
	default:
		oauthErr(w, 400, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

// revoke (RFC 7009) ends the grant the token belongs to. It answers 200
// whatever the token was.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	r.ParseForm()
	c, ok := s.client(r)
	if !ok {
		oauthErr(w, 401, "invalid_client", "unknown client or wrong secret")
		return
	}
	if t, err := s.S.OAuthToken(hash(r.PostForm.Get("token"))); err == nil && t != nil && t.Grant.ClientID == c.ID {
		s.S.RevokeGrant("", t.Grant.ID)
	}
	w.WriteHeader(200)
}

// Verify checks an OAuth access token on /mcp.
func (s *Server) Verify(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
	bad := func(why string) error { return fmt.Errorf("%w: %s", auth.ErrInvalidToken, why) }
	if !strings.HasPrefix(token, accessPrefix) {
		return nil, bad("not a sparekey agent key or access token")
	}
	t, err := s.S.OAuthToken(hash(token))
	switch {
	case err != nil || t == nil || t.Kind != "access" || t.Grant.Revoked || t.Grant.Resource != s.Resource():
		return nil, bad("unknown or disconnected access token; sign in again")
	case !t.UserOK:
		return nil, bad("the user this sign-in belongs to is disabled")
	case time.Now().After(t.Expires):
		return nil, bad("access token expired; refresh it or sign in again")
	case store.Expired(t.Grant.Expires):
		go s.S.AuditExpired(t.Grant.UserID, t.Grant.DisplayName(), store.GrantAgentID(t.Grant.ID), "connected app's access expired")
		return nil, bad("the user set this connection to expire, and it has; ask them to extend it in sparekey")
	}
	go s.S.TouchGrant(t.Grant.ID)
	return &auth.TokenInfo{UserID: t.Grant.DisplayName(), Expiration: t.Expires, Scopes: []string{"mcp"},
		Extra: map[string]any{"key_id": store.GrantAgentID(t.Grant.ID), "owner": t.Grant.UserID, "oauth": true,
			"services": t.Grant.Services, "read_only": t.Grant.ReadOnly}}, nil
}

// limits are what the user chose on the consent page.
type limits struct {
	services []string // nil: every service, including ones added later
	readOnly bool
}

// chosenLimits reads the consent form. Only services the user had when the
// page was shown count; unticking any of them, or "later", limits the grant.
func chosenLimits(f url.Values, had []string) limits {
	l := limits{readOnly: f.Get("read_only") == "on"}
	picked := []string{}
	for _, id := range f["svc"] {
		if slices.Contains(had, id) && !slices.Contains(picked, id) {
			picked = append(picked, id)
		}
	}
	if f.Get("later") == "on" && len(picked) == len(had) {
		return l
	}
	l.services = picked
	return l
}
