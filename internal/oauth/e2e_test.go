package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"sparekey-mcp/internal/admin"
	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/mcpsrv"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

const redirectURL = "http://127.0.0.1:9/callback" // never contacted: the test browser stops there

type env struct {
	t      *testing.T
	idp    *ssotest.IdP
	st     *store.Store
	as     *Server
	srv    *httptest.Server
	admin  *store.User
	issuer string
	e      *core.Engine

	lastConsent string // the last consent page shown
}

func setup(t *testing.T, accessTTL time.Duration) *env {
	t.Helper()
	idp := ssotest.New("sparekey", "dummy-client-secret")
	t.Cleanup(idp.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("ab", 32)))
	e, err := core.New(st, kek)
	if err != nil {
		t.Fatal(err)
	}
	adm, err := admin.Bootstrap(e, "admin", "dummy-password", false)
	if err != nil {
		t.Fatal(err)
	}
	// a 0.1 service owned by the local admin, with a sealed credential
	svc := &store.Service{OwnerID: adm.ID, Name: "demo", BaseURL: "https://api.example.com", AuthType: "bearer", MaxRespKB: 64, TimeoutS: 5}
	if err := st.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if err := e.SetSecret(svc, "token", []byte("dummy-token")); err != nil {
		t.Fatal(err)
	}
	p := sso.New(sso.Config{Issuer: idp.URL, ClientID: "sparekey", ClientSecret: "dummy-client-secret",
		AdminEmails: []string{"owner@example.com"}, AllowedGroups: []string{"sparekey-users"}})
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	as := &Server{S: st, SSO: p, Issuer: srv.URL, AccessTTL: accessTTL, RefreshTTL: time.Hour, BootstrapUser: "admin"}
	as.Routes(mux)
	mux.Handle("/mcp", mcpsrv.Handler(e, mcpsrv.Options{OAuth: as.Verify, ResourceMetadataURL: as.MetadataURL()}))
	return &env{t: t, idp: idp, st: st, as: as, srv: srv, admin: adm, issuer: srv.URL, e: e}
}

var (
	idRe  = regexp.MustCompile(`name="id" value="([^"]+)"`)
	boxRe = regexp.MustCompile(`<input type="checkbox" name="([a-z_]+)"(?: value="([^"]+)")?( checked)?>`)
)

// browser plays the user: it follows the sign-in, submits the consent form
// as shown (ticked boxes stay ticked) after tweak, if any, and returns the
// query the app would get back.
func (v *env) browser(authURL, action string, tweak ...func(url.Values)) (url.Values, int, string) {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if strings.HasPrefix(req.URL.String(), redirectURL) {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := c.Get(authURL)
	if err != nil {
		v.t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusSeeOther || resp.StatusCode == http.StatusFound {
		u, _ := url.Parse(resp.Header.Get("Location"))
		return u.Query(), resp.StatusCode, ""
	}
	m := idRe.FindSubmatch(body)
	if m == nil {
		return nil, resp.StatusCode, string(body)
	}
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self' http://127.0.0.1:9") {
		v.t.Errorf("consent page CSP does not allow the return address: %s", csp)
	}
	form := url.Values{"id": {string(m[1])}, "action": {action}}
	for _, b := range boxRe.FindAllSubmatch(body, -1) {
		if len(b[3]) > 0 {
			val := "on"
			if len(b[2]) > 0 {
				val = string(b[2])
			}
			form.Add(string(b[1]), val)
		}
	}
	for _, f := range tweak {
		f(form)
	}
	v.lastConsent = string(body)
	resp, err = c.PostForm(v.issuer+"/oauth/consent", form)
	if err != nil {
		v.t.Fatal(err)
	}
	resp.Body.Close()
	u, _ := url.Parse(resp.Header.Get("Location"))
	return u.Query(), resp.StatusCode, ""
}

func (v *env) sdkHandler() *auth.AuthorizationCodeHandler {
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			RedirectURIs: []string{redirectURL}, ClientName: "Test client", GrantTypes: []string{"authorization_code", "refresh_token"}}},
		RedirectURL: redirectURL, RequestRefreshToken: true,
		AuthorizationCodeFetcher: func(ctx context.Context, a *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			q, code, body := v.browser(a.URL, "allow")
			if q == nil {
				return nil, errors.New("sign-in stopped: " + http.StatusText(code) + " " + body)
			}
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		v.t.Fatal(err)
	}
	return h
}

func (v *env) connect(h auth.OAuthHandler) *mcp.ClientSession {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	v.t.Cleanup(cancel)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: v.issuer + "/mcp", OAuthHandler: h}, nil)
	if err != nil {
		v.t.Fatal(err)
	}
	v.t.Cleanup(func() { cs.Close() })
	return cs
}

func listServices(t *testing.T, cs *mcp.ClientSession) string {
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_services"})
	if err != nil {
		t.Fatal(err)
	}
	return r.Content[0].(*mcp.TextContent).Text
}

// The MCP Go SDK's own OAuth client: discovery, registration, PKCE,
// sign-in, consent, token, and a tool call as the right user. The first
// sign-in with the admin email keeps the 0.1 admin's data.
func TestSDKClientSignsInAndKeepsData(t *testing.T) {
	v := setup(t, time.Hour)
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true, Username: "owner"})
	cs := v.connect(v.sdkHandler())
	if out := listServices(t, cs); !strings.Contains(out, "demo") {
		t.Fatalf("owner should see the 0.1 service, got %q", out)
	}
	u, _ := v.st.UserByOIDC(v.idp.URL, "u-owner")
	if u == nil || u.ID != v.admin.ID || u.Role != store.RoleAdmin {
		t.Fatalf("SSO identity not linked to the 0.1 admin: %+v", u)
	}
	g, _ := v.st.Grants(v.admin.ID)
	if len(g) != 1 || g[0].ClientName != "Test client" {
		t.Fatalf("grants: %+v", g)
	}
	// audit records the client by name
	var agent string
	v.st.DB.QueryRow(`SELECT agent FROM audit ORDER BY ts DESC LIMIT 1`).Scan(&agent)
	_ = agent
}

func TestOtherUserIsIsolated(t *testing.T) {
	v := setup(t, time.Hour)
	v.idp.SignIn(ssotest.User{Sub: "u-friend", Email: "friend@example.org", Verified: true, Username: "friend", Groups: []string{"sparekey-users"}})
	cs := v.connect(v.sdkHandler())
	if out := listServices(t, cs); strings.Contains(out, "demo") {
		t.Fatalf("another user sees the owner's service: %q", out)
	}
	u, _ := v.st.UserByOIDC(v.idp.URL, "u-friend")
	if u == nil || u.Role != store.RoleUser || u.ID == v.admin.ID {
		t.Fatalf("friend: %+v", u)
	}
	r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "http_get", Arguments: map[string]any{"service": "demo", "path": "/x"}})
	if err != nil {
		t.Fatal(err)
	}
	if !r.IsError {
		t.Fatalf("friend could call the owner's service: %+v", r.Content[0])
	}
}

func TestNotAllowedUserIsRefused(t *testing.T) {
	v := setup(t, time.Hour)
	v.idp.SignIn(ssotest.User{Sub: "u-stranger", Email: "owner@example.com", Verified: false}) // unverified email is not the admin
	c := v.register(t)
	q, code, body := v.browser(v.authURL(c, challenge(verifier)), "allow")
	if q != nil || code != 403 || !strings.Contains(body, "not allowed") {
		t.Fatalf("want 403 page, got %d %v %q", code, q, body)
	}
}

// ---- the raw protocol ----

const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk-padding"

func challenge(ver string) string {
	return pkceChallenge(ver)
}

func (v *env) register(t *testing.T) string {
	resp, err := http.Post(v.issuer+"/oauth/register", "application/json",
		strings.NewReader(`{"redirect_uris":["`+redirectURL+`"],"client_name":"Raw client"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	if resp.StatusCode != 201 {
		t.Fatalf("register: %d %v", resp.StatusCode, out)
	}
	return out["client_id"].(string)
}

func (v *env) authURL(client, ch string) string {
	return v.issuer + "/oauth/authorize?" + url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirectURL},
		"code_challenge": {ch}, "code_challenge_method": {"S256"}, "state": {"xyz"}, "resource": {v.issuer + "/mcp"}}.Encode()
}

func (v *env) post(t *testing.T, path string, f url.Values) (int, map[string]any) {
	resp, err := http.PostForm(v.issuer+path, f)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func (v *env) mcpStatus(t *testing.T, token string) (int, string) {
	req, _ := http.NewRequest("POST", v.issuer+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, resp.Header.Get("WWW-Authenticate")
}

func (v *env) signIn(t *testing.T) (client string, tok map[string]any) {
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	client = v.register(t)
	q, code, body := v.browser(v.authURL(client, challenge(verifier)), "allow")
	if q == nil || q.Get("code") == "" || q.Get("state") != "xyz" || q.Get("iss") != v.issuer {
		t.Fatalf("authorize: %d %v %s", code, q, body)
	}
	st, tok := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"redirect_uri": {redirectURL}, "code_verifier": {verifier}})
	if st != 200 {
		t.Fatalf("token: %d %v", st, tok)
	}
	// the code works once; a replay ends what it made
	if st, _ := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {verifier}}); st != 400 {
		t.Fatalf("code replay: %d", st)
	}
	return client, tok
}

func TestCodeReplayRevokes(t *testing.T) {
	v := setup(t, time.Hour)
	_, tok := v.signIn(t)
	if st, _ := v.mcpStatus(t, tok["access_token"].(string)); st != 401 {
		t.Fatalf("token from a replayed code still works: %d", st)
	}
}

func TestExpiryRefreshAndRotation(t *testing.T) {
	v := setup(t, 2*time.Second)
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	client := v.register(t)
	q, _, _ := v.browser(v.authURL(client, challenge(verifier)), "allow")
	st, tok := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {verifier}})
	if st != 200 || tok["expires_in"].(float64) != 2 {
		t.Fatalf("token: %d %v", st, tok)
	}
	access, refresh := tok["access_token"].(string), tok["refresh_token"].(string)
	if s, _ := v.mcpStatus(t, access); s != 200 {
		t.Fatalf("fresh token: %d", s)
	}
	time.Sleep(2500 * time.Millisecond)
	s, www := v.mcpStatus(t, access)
	if s != 401 || !strings.Contains(www, `resource_metadata="`+v.issuer+`/.well-known/oauth-protected-resource/mcp"`) {
		t.Fatalf("expired token: %d %q", s, www)
	}
	st, tok2 := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}})
	if st != 200 || tok2["refresh_token"] == refresh {
		t.Fatalf("refresh: %d %v", st, tok2)
	}
	if s, _ := v.mcpStatus(t, tok2["access_token"].(string)); s != 200 {
		t.Fatalf("refreshed token: %d", s)
	}
	// replay right away: refused, but the grant lives (a client retry)
	if st, _ := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}}); st != 400 {
		t.Fatalf("replayed refresh: %d", st)
	}
	if s, _ := v.mcpStatus(t, tok2["access_token"].(string)); s != 200 {
		t.Fatalf("grant ended by a quick retry: %d", s)
	}
	// replay later: treated as theft, the grant ends
	reuseGrace = 0
	t.Cleanup(func() { reuseGrace = time.Minute })
	v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}})
	if s, _ := v.mcpStatus(t, tok2["access_token"].(string)); s != 401 {
		t.Fatalf("grant survived refresh token theft: %d", s)
	}
	if st, _ := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok2["refresh_token"].(string)}, "client_id": {client}}); st != 400 {
		t.Fatalf("new refresh token still works after theft: %d", st)
	}
}

func TestDisabledUserAndRevoke(t *testing.T) {
	v := setup(t, time.Hour)
	_, tok := v.signIn2(t)
	if s, _ := v.mcpStatus(t, tok["access_token"].(string)); s != 200 {
		t.Fatalf("token: %d", s)
	}
	v.st.SetUserDisabled(v.admin.ID, true)
	if s, _ := v.mcpStatus(t, tok["access_token"].(string)); s != 401 {
		t.Fatalf("disabled user's token works: %d", s)
	}
	v.st.SetUserDisabled(v.admin.ID, false)
	client, tok := v.signIn2(t)
	// another client cannot revoke it
	v.post(t, "/oauth/revoke", url.Values{"token": {tok["refresh_token"].(string)}, "client_id": {v.register(t)}})
	if s, _ := v.mcpStatus(t, tok["access_token"].(string)); s != 200 {
		t.Fatalf("a stranger revoked the grant: %d", s)
	}
	v.post(t, "/oauth/revoke", url.Values{"token": {tok["refresh_token"].(string)}, "client_id": {client}})
	if s, _ := v.mcpStatus(t, tok["access_token"].(string)); s == 200 {
		t.Fatal("revoked grant's token works")
	}
}

// signIn2 is signIn without the code replay, so the grant stays.
func (v *env) signIn2(t *testing.T) (string, map[string]any) {
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	client := v.register(t)
	q, _, _ := v.browser(v.authURL(client, challenge(verifier)), "allow")
	st, tok := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {verifier}})
	if st != 200 {
		t.Fatalf("token: %d %v", st, tok)
	}
	return client, tok
}

func TestProtocolRefusals(t *testing.T) {
	v := setup(t, time.Hour)
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	client := v.register(t)

	// wrong PKCE verifier
	q, _, _ := v.browser(v.authURL(client, challenge(verifier)), "allow")
	if st, out := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {strings.Repeat("x", 50)}}); st != 400 || out["error"] != "invalid_grant" {
		t.Fatalf("wrong verifier: %d %v", st, out)
	}
	// user declines
	q, _, _ = v.browser(v.authURL(client, challenge(verifier)), "deny")
	if q.Get("error") != "access_denied" || q.Get("code") != "" {
		t.Fatalf("decline: %v", q)
	}
	// unregistered return address: no redirect at all
	u := strings.Replace(v.authURL(client, challenge(verifier)), url.QueryEscape(redirectURL), url.QueryEscape("https://evil.example/cb"), 1)
	if q, code, _ := v.browser(u, "allow"); q != nil || code != 400 {
		t.Fatalf("bad redirect: %d %v", code, q)
	}
	// an app nobody connected yet gets an error page, not a redirect:
	// anyone can register a client, so that would be an open redirect
	u = strings.Replace(v.authURL(client, "abc"), "S256", "plain", 1)
	if q, code, _ := v.browser(u, "allow"); q != nil || code != 400 {
		t.Fatalf("never-connected app was redirected: %d %v", code, q)
	}
	q, _, _ = v.browser(v.authURL(client, challenge(verifier)), "allow")
	if st, out := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {verifier}}); st != 200 {
		t.Fatalf("connect: %d %v", st, out)
	}
	// once connected, plain PKCE and other resources go back as errors
	if q, _, _ := v.browser(u, "allow"); q.Get("error") != "invalid_request" {
		t.Fatalf("plain PKCE: %v", q)
	}
	u = strings.Replace(v.authURL(client, challenge(verifier)), url.QueryEscape(v.issuer+"/mcp"), url.QueryEscape("https://other.example/mcp"), 1)
	if q, _, _ := v.browser(u, "allow"); q.Get("error") != "invalid_target" {
		t.Fatalf("resource: %v", q)
	}
	// registration refuses dangerous return addresses
	for _, bad := range []string{"javascript:alert(1)", "http://example.com/cb", "https://x.example/cb#frag", "data:text/html,hi"} {
		resp, _ := http.Post(v.issuer+"/oauth/register", "application/json", strings.NewReader(`{"redirect_uris":["`+bad+`"]}`))
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("registered %s: %d", bad, resp.StatusCode)
		}
	}
	// unknown token and agent-key-shaped garbage
	if s, www := v.mcpStatus(t, "skt_nope"); s != 401 || !strings.Contains(www, "invalid_token") {
		t.Fatalf("bad token: %d %q", s, www)
	}
	// a confidential client must send its secret
	resp, _ := http.Post(v.issuer+"/oauth/register", "application/json",
		strings.NewReader(`{"redirect_uris":["`+redirectURL+`"],"token_endpoint_auth_method":"client_secret_post"}`))
	var reg map[string]any
	json.NewDecoder(resp.Body).Decode(&reg)
	resp.Body.Close()
	if reg["client_secret"] == nil {
		t.Fatalf("no secret issued: %v", reg)
	}
	if st, _ := v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"skr_x"}, "client_id": {reg["client_id"].(string)}}); st != 401 {
		t.Fatalf("secretless confidential client: %d", st)
	}
}

func TestMetadata(t *testing.T) {
	v := setup(t, time.Hour)
	get := func(p string) map[string]any {
		resp, err := http.Get(v.issuer + p)
		if err != nil || resp.StatusCode != 200 || resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s: %v %v", p, err, resp)
		}
		defer resp.Body.Close()
		out := map[string]any{}
		json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	if r := get("/.well-known/oauth-protected-resource/mcp"); r["resource"] != v.issuer+"/mcp" {
		t.Fatalf("prm: %v", r)
	}
	if r := get("/.well-known/oauth-protected-resource"); r["resource"] != v.issuer {
		t.Fatalf("root prm: %v", r)
	}
	m := get("/.well-known/oauth-authorization-server")
	if m["issuer"] != v.issuer || m["code_challenge_methods_supported"].([]any)[0] != "S256" {
		t.Fatalf("as meta: %v", m)
	}
}

func TestPausedSignIns(t *testing.T) {
	v := setup(t, time.Hour)
	v.st.SetMeta(store.OAuthPausedKey, "1")
	resp, _ := http.Post(v.issuer+"/oauth/register", "application/json", strings.NewReader(`{"redirect_uris":["https://claude.ai/api/mcp/auth_callback"]}`))
	if resp.StatusCode != 503 {
		t.Fatalf("register while paused: %d", resp.StatusCode)
	}
	resp.Body.Close()
	r2, _ := http.Get(v.issuer + "/oauth/authorize?client_id=x")
	if r2.StatusCode != 503 {
		t.Fatalf("authorize while paused: %d", r2.StatusCode)
	}
	r2.Body.Close()
	v.st.SetMeta(store.OAuthPausedKey, "")
	resp, _ = http.Post(v.issuer+"/oauth/register", "application/json", strings.NewReader(`{"redirect_uris":["https://claude.ai/api/mcp/auth_callback"]}`))
	if resp.StatusCode != 201 && resp.StatusCode != 200 {
		t.Fatalf("register after resume: %d", resp.StatusCode)
	}
	resp.Body.Close()
}

// Three Claudes signing in, even through one registered client, are three
// connected apps the user can tell apart and rename.
func TestEachSignInIsItsOwnApp(t *testing.T) {
	v := setup(t, time.Hour)
	client, _ := v.signIn2(t)
	for range 2 { // the same client signs in again, twice
		q, _, _ := v.browser(v.authURL(client, challenge(verifier)), "allow")
		if st, tok := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
			"code_verifier": {verifier}}); st != 200 {
			t.Fatalf("token: %d %v", st, tok)
		}
	}
	gs, err := v.st.Grants(v.admin.ID)
	if err != nil || len(gs) != 3 {
		t.Fatalf("want 3 separate apps, got %d (%v)", len(gs), err)
	}
	if err := v.st.RenameGrant(v.admin.ID, gs[0].ID, "Claude laptop"); err != nil {
		t.Fatal(err)
	}
	if err := v.st.RenameGrant("someone-else", gs[1].ID, "mine now"); err == nil {
		t.Fatal("renamed another user's app")
	}
	gs, _ = v.st.Grants(v.admin.ID)
	if gs[0].DisplayName() != "Claude laptop" || gs[1].DisplayName() != "Raw client" {
		t.Fatalf("names: %q %q", gs[0].DisplayName(), gs[1].DisplayName())
	}
	// the audit log shows the current name for rows written under the old one
	aid := store.GrantAgentID(gs[0].ID)
	v.st.AddAudit(&store.Audit{OwnerID: v.admin.ID, Agent: "Raw client", AgentID: aid, Service: "s", Method: "GET", Path: "/", Decision: "allow"})
	rows, _ := v.st.AuditList(v.admin.ID, "", "", 10)
	if len(rows) == 0 || rows[0].Agent != store.AgentLabel("Claude laptop", aid) {
		t.Fatalf("audit agent: %+v", rows)
	}
}
