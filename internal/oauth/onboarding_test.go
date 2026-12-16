package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// cimdHost serves a client metadata document over https and turns CIMD on.
func (v *env) cimdHost(t *testing.T, doc func(id string) map[string]any) (id string, hits *atomic.Int32) {
	hits = &atomic.Int32{}
	var self string
	ts := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/client.json" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(doc(self))
	}))
	t.Cleanup(ts.Close)
	self = ts.URL + "/client.json"
	v.as.Fetch = ts.Client() // trusts the test certificate; tests reach loopback on purpose
	return self, hits
}

func cimdDoc(id string) map[string]any {
	return map[string]any{"client_id": id, "client_name": "Metadata client", "redirect_uris": []string{redirectURL},
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"}}
}

// The SDK's own client signs in with a client metadata URL (no registration)
// when the server says it supports them.
func TestCIMDSignIn(t *testing.T) {
	v := setup(t, 3600e9)
	id, hits := v.cimdHost(t, cimdDoc)
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		ClientIDMetadataDocumentConfig: &auth.ClientIDMetadataDocumentConfig{URL: id},
		RedirectURL:                    redirectURL, RequestRefreshToken: true,
		AuthorizationCodeFetcher: func(ctx context.Context, a *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			q, code, body := v.browser(a.URL, "allow")
			if q == nil {
				return nil, errors.New("sign-in stopped: " + http.StatusText(code) + " " + body)
			}
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := v.connect(h)
	if out := listServices(t, cs); !strings.Contains(out, "demo") {
		t.Fatalf("CIMD client should see the service: %q", out)
	}
	if !strings.Contains(v.lastConsent, "Its details come from <b>127.0.0.1") {
		t.Errorf("consent page should name the metadata host:\n%s", v.lastConsent)
	}
	g, _ := v.st.Grants(v.admin.ID)
	if len(g) != 1 || g[0].ClientID != id || g[0].ClientName != "Metadata client" {
		t.Fatalf("grants: %+v", g)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("metadata fetched %d times, want 1 (cached)", n)
	}
	// Nothing registered under the URL can carry a secret.
	if c, _ := v.st.OAuthClient(id); c == nil || c.SecretHash != "" {
		t.Fatalf("stored client: %+v", c)
	}
}

func TestCIMDRefusals(t *testing.T) {
	cases := []struct {
		name string
		doc  func(id string) map[string]any
		want string
	}{
		{"other client_id", func(id string) map[string]any {
			d := cimdDoc(id)
			d["client_id"] = "https://evil.example/client.json"
			return d
		}, "different client_id"},
		{"secret auth", func(id string) map[string]any {
			d := cimdDoc(id)
			d["token_endpoint_auth_method"] = "client_secret_basic"
			return d
		}, "not supported"},
		{"redirect not listed", func(id string) map[string]any {
			d := cimdDoc(id)
			d["redirect_uris"] = []string{"https://elsewhere.example/cb"}
			return d
		}, "Wrong return address"},
		{"bad redirect", func(id string) map[string]any {
			d := cimdDoc(id)
			d["redirect_uris"] = []string{"javascript:alert(1)"}
			return d
		}, "does not accept"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := setup(t, 3600e9)
			id, _ := v.cimdHost(t, c.doc)
			v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
			q, code, body := v.browser(v.authURL(id, challenge(verifier)), "allow")
			if q != nil || code != 400 || !strings.Contains(body, c.want) {
				t.Fatalf("want 400 %q, got %d %v %q", c.want, code, q, body)
			}
		})
	}
	// A URL that isn't https, or has a query, is not a metadata URL.
	for _, bad := range []string{"http://example.com/c.json", "https://example.com/", "https://example.com/c.json?x=1",
		"https://example.com/a/../c.json", "https://u:p@example.com/c.json", "https://example.com/%2e%2e/c.json"} {
		if _, err := cimdURL(bad); err == nil {
			t.Errorf("cimdURL(%q) accepted", bad)
		}
	}
	// With no fetcher, CIMD is off and said so.
	v := setup(t, 3600e9)
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	if _, code, body := v.browser(v.authURL("https://example.com/c.json", challenge(verifier)), "allow"); code != 400 || !strings.Contains(body, "does not accept client metadata") {
		t.Fatalf("CIMD off: %d %q", code, body)
	}
}

func TestMetadataAdvertisesCIMDAndScopes(t *testing.T) {
	v := setup(t, 3600e9)
	get := func(p string) map[string]any {
		resp, err := http.Get(v.issuer + p)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		out := map[string]any{}
		json.NewDecoder(resp.Body).Decode(&out)
		return out
	}
	if m := get("/.well-known/oauth-authorization-server"); m["client_id_metadata_document_supported"] != false {
		t.Errorf("CIMD advertised with no fetcher: %v", m)
	}
	v.cimdHost(t, cimdDoc)
	m := get("/.well-known/oauth-authorization-server")
	if m["client_id_metadata_document_supported"] != true || !strings.Contains(strings.Join(anyStrings(m["scopes_supported"]), " "), "offline_access") {
		t.Errorf("AS metadata: %v", m)
	}
	if pm := get("/.well-known/oauth-protected-resource/mcp"); pm["resource"] != v.issuer+"/mcp" || len(anyStrings(pm["scopes_supported"])) != 2 {
		t.Errorf("PRM: %v", pm)
	}
}

func anyStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// offline_access is accepted and echoed; refresh tokens come either way.
func TestOfflineAccessScope(t *testing.T) {
	v := setup(t, 3600e9)
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	client := v.register(t)
	q, _, body := v.browser(v.authURL(client, challenge(verifier))+"&scope=mcp+offline_access", "allow")
	if q == nil {
		t.Fatal(body)
	}
	st, tok := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"redirect_uri": {redirectURL}, "code_verifier": {verifier}, "resource": {v.issuer + "/mcp"}})
	if st != 200 || tok["scope"] != "mcp offline_access" || tok["refresh_token"] == nil {
		t.Fatalf("token: %d %v", st, tok)
	}
	st, tok = v.post(t, "/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": {client}})
	if st != 200 || tok["scope"] != "mcp offline_access" {
		t.Fatalf("refresh: %d %v", st, tok)
	}
	// A token for another resource is refused.
	q, _, _ = v.browser(v.authURL(client, challenge(verifier)), "allow")
	if st, out := v.post(t, "/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")}, "client_id": {client},
		"code_verifier": {verifier}, "resource": {"https://other.example/mcp"}}); st != 400 || out["error"] != "invalid_target" {
		t.Fatalf("other resource: %d %v", st, out)
	}
}

// The limits chosen on the consent page hold for the whole sign-in.
func TestConsentLimits(t *testing.T) {
	v := setup(t, 3600e9)
	other := &store.Service{OwnerID: v.admin.ID, Name: "other", BaseURL: "https://other.example.com", AuthType: "none", MaxRespKB: 64, TimeoutS: 5}
	if err := v.st.SaveService(other); err != nil {
		t.Fatal(err)
	}
	v.idp.SignIn(ssotest.User{Sub: "u-owner", Email: "owner@example.com", Verified: true})
	h, err := auth.NewAuthorizationCodeHandler(&auth.AuthorizationCodeHandlerConfig{
		DynamicClientRegistrationConfig: &auth.DynamicClientRegistrationConfig{Metadata: &oauthex.ClientRegistrationMetadata{
			RedirectURIs: []string{redirectURL}, ClientName: "Limited client"}},
		RedirectURL: redirectURL,
		AuthorizationCodeFetcher: func(ctx context.Context, a *auth.AuthorizationArgs) (*auth.AuthorizationResult, error) {
			q, _, body := v.browser(a.URL, "allow", func(f url.Values) {
				f["svc"] = []string{other.ID, "not-mine"} // untick demo; a forged id is ignored
				f.Set("read_only", "on")
			})
			if q == nil {
				return nil, errors.New(body)
			}
			return &auth.AuthorizationResult{Code: q.Get("code"), State: q.Get("state"), Iss: q.Get("iss")}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	cs := v.connect(h)
	out := listServices(t, cs)
	if strings.Contains(out, "demo") || !strings.Contains(out, "other") {
		t.Fatalf("limited sign-in should see only other: %q", out)
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tl := range tools.Tools {
		if tl.Name == "http_write" || tl.Name == "http_request" || tl.Name == "upload_url" {
			t.Errorf("read-only sign-in offered %s", tl.Name)
		}
	}
	g, _ := v.st.Grants(v.admin.ID)
	if len(g) != 1 || !g[0].ReadOnly || len(g[0].Services) != 1 || g[0].Services[0] != other.ID {
		t.Fatalf("grant: %+v", g[0])
	}
	r, _ := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "http_get", Arguments: map[string]any{"service": "demo", "path": "/x"}})
	if !r.IsError {
		t.Fatalf("limited sign-in reached demo: %+v", r.Content[0])
	}
}

func TestConsentNamesClients(t *testing.T) {
	cases := []struct{ redirect, name, want, warn string }{
		{"https://claude.ai/api/mcp/auth_callback", "claudeai", "(Claude)", ""},
		{"https://chatgpt.com/connector_platform_oauth_redirect", "ChatGPT", "(ChatGPT)", ""},
		{"http://127.0.0.1:33418/", "VS Code", "an app on this computer", ""},
		{"cursor://anysphere.cursor-mcp/oauth/callback", "Cursor", "cursor:// (Cursor)", ""},
		{"https://evil.example/cb", "Claude", "evil.example", "does not know evil.example"},
		{"myapp://cb", "x", "the app that opens myapp:// links", ""},
	}
	for _, c := range cases {
		cv := describe(&authReq{ClientID: "skc_x", ClientName: c.name, RedirectURI: c.redirect})
		got := cv.Return
		if cv.Known != "" {
			got += " (" + cv.Known + ")"
		}
		if !strings.Contains(got, c.want) || (c.warn == "") != (cv.Warn == "") || !strings.Contains(cv.Warn, c.warn) {
			t.Errorf("%s: got %q warn %q", c.redirect, got, cv.Warn)
		}
	}
}

// chosenLimits: everything ticked means no limit; a forged id never counts.
func TestChosenLimits(t *testing.T) {
	had := []string{"a", "b"}
	if l := chosenLimits(url.Values{"svc": {"a", "b"}, "later": {"on"}}, had); l.services != nil || l.readOnly {
		t.Errorf("all ticked: %+v", l)
	}
	if l := chosenLimits(url.Values{"svc": {"a", "b"}}, had); len(l.services) != 2 {
		t.Errorf("later unticked: %+v", l)
	}
	if l := chosenLimits(url.Values{"svc": {"a", "zz", "a"}, "later": {"on"}, "read_only": {"on"}}, had); len(l.services) != 1 || !l.readOnly {
		t.Errorf("subset: %+v", l)
	}
	if l := chosenLimits(url.Values{}, had); l.services == nil || len(l.services) != 0 {
		t.Errorf("nothing ticked must mean no services: %+v", l)
	}
}
