package proxy

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"sparekey-mcp/internal/store"
)

// OAuth2 client credentials (RFC 6749 4.4): sparekey swaps the service's
// client ID and secret for an access token at the token URL, keeps it in
// memory only, and renews it before it expires or once after a 401. The
// token is sent as a bearer token and redacted like any other secret.

// ValidateTokenURL checks the token endpoint the same way as the base URL,
// except that a query is allowed (some identity providers need one).
func ValidateTokenURL(svc *store.Service) (*url.URL, error) {
	u, err := url.Parse(svc.TokenURL)
	if err != nil || u.Host == "" || !u.IsAbs() {
		return nil, errors.New("token_url must be an absolute URL")
	}
	if u.User != nil || u.Fragment != "" {
		return nil, errors.New("token_url must not contain credentials or a fragment")
	}
	if !asciiHost(u) {
		return nil, errors.New("token_url host must be ASCII; write an international domain in its xn-- form")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !svc.AllowHTTP {
			return nil, errors.New("plain http token_url needs allow_http (only for in-cluster targets)")
		}
	default:
		return nil, errors.New("token_url scheme must be https")
	}
	return u, nil
}

// ValidateTokenSettings checks the non-secret OAuth2 settings of a service.
func ValidateTokenSettings(svc *store.Service) error {
	if _, err := ValidateTokenURL(svc); err != nil {
		return err
	}
	if len(svc.TokenScope) > 1000 {
		return errors.New("token_scope is too long")
	}
	for _, r := range svc.TokenScope {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' { // RFC 6749 3.3 scope-token characters, plus space
			return errors.New("token_scope may hold only printable ASCII scopes separated by spaces")
		}
	}
	switch svc.TokenAuth {
	case "", "basic", "body":
	default:
		return errors.New("token_auth must be basic or body")
	}
	return nil
}

type tokenEntry struct {
	mu  sync.Mutex // one fetch per service at a time
	fp  [32]byte   // settings and credentials the token was made with
	tok string
	got time.Time
	exp time.Time
}

// renewBefore is how early a token is renewed: a minute, or a quarter of
// its life when that is shorter.
func renewBefore(life time.Duration) time.Duration {
	return min(time.Minute, life/4)
}

func tokenFingerprint(svc *store.Service, sec Secrets) [32]byte {
	parts := []string{svc.AuthType, svc.TokenURL, svc.TokenScope, svc.TokenAuth, sec["client_id"], sec["client_secret"], sec["username"], sec["password"],
		sec["app_id"], sec["installation_id"], sec["private_key"]}
	if svc.AuthType == "session" || svc.AuthType == "github_app" {
		lj, _ := json.Marshal(svc.Login)
		parts = append(parts, svc.BaseURL, string(lj))
	}
	return sha256.Sum256([]byte(strings.Join(parts, "\x00")))
}

func (p *Proxy) tokenEntry(id string) *tokenEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.tokens == nil {
		p.tokens = map[string]*tokenEntry{}
	}
	e := p.tokens[id]
	if e == nil {
		e = &tokenEntry{}
		p.tokens[id] = e
	}
	return e
}

// heldToken is a token in use: fresh means this call fetched it.
type heldToken struct {
	tok   string
	fresh bool
	got   time.Time
}

// accessToken returns an OAuth2 access token or a session token for the
// service, from the cache while it is still good. stale names a token the
// API just refused: it is never handed out again.
func (p *Proxy) accessToken(ctx context.Context, svc *store.Service, sec Secrets, stale string) (heldToken, error) {
	e := p.tokenEntry(svc.ID)
	e.mu.Lock()
	defer e.mu.Unlock()
	fp := tokenFingerprint(svc, sec)
	now := time.Now()
	// A token other than the stale one may be one another call just renewed.
	if e.fp == fp && e.tok != "" && e.tok != stale && now.Before(e.exp) {
		return heldToken{e.tok, false, e.got}, nil
	}
	var tok string
	var life time.Duration
	var err error
	switch svc.AuthType {
	case "session":
		tok, life, err = p.login(ctx, svc, sec)
	case "github_app":
		tok, life, err = p.githubAppToken(ctx, svc, sec)
	default:
		tok, life, err = p.fetchToken(ctx, svc, sec)
	}
	if err != nil {
		e.tok = ""
		return heldToken{}, err
	}
	e.fp, e.tok, e.got, e.exp = fp, tok, now, now.Add(life-renewBefore(life))
	return heldToken{tok, true, now}, nil
}

const (
	defaultTokenLife = time.Hour // when the endpoint gives no expires_in
	minTokenLife     = 10 * time.Second
	maxTokenBody     = 64 << 10
)

func tokenErr(hint string, retry bool, detail string) *UpstreamError {
	return &UpstreamError{Kind: "token", Hint: "sparekey could not get an access token for this service: " + hint, Retryable: retry, Detail: detail}
}

// fetchToken runs one client credentials grant. Errors carry no secret and,
// for agents, nothing the token endpoint wrote except a standard error code.
func (p *Proxy) fetchToken(ctx context.Context, svc *store.Service, sec Secrets) (string, time.Duration, error) {
	u, err := ValidateTokenURL(svc)
	if err != nil {
		return "", 0, tokenErr("the token URL is not valid. The user can fix it in the service settings.", false, err.Error())
	}
	id, secret := sec["client_id"], sec["client_secret"]
	form := url.Values{"grant_type": {"client_credentials"}}
	if svc.TokenScope != "" {
		form.Set("scope", svc.TokenScope)
	}
	if svc.TokenAuth == "body" {
		form.Set("client_id", id)
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
	if err != nil {
		return "", 0, tokenErr("the token request could not be built.", false, "")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "sparekey-mcp/0.1")
	if svc.TokenAuth != "body" {
		// RFC 6749 2.3.1: form-encode each part before Basic.
		req.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(secret))
	}
	c, err := p.client(svc)
	if err != nil {
		return "", 0, tokenErr("the service's TLS settings are not valid.", false, err.Error())
	}
	red := NewRedactor(svc, sec)
	resp, err := c.Do(req)
	if err != nil {
		ue := classify(err, c.Timeout, red)
		return "", 0, tokenErr("the token URL did not answer. "+ue.Hint, ue.Retryable, ue.Detail)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody+1))
	if err != nil {
		ue := classify(err, c.Timeout, red)
		return "", 0, tokenErr("the token URL did not answer. "+ue.Hint, ue.Retryable, ue.Detail)
	}
	if len(data) > maxTokenBody {
		return "", 0, tokenErr("the token URL sent an answer that is too large.", false, "")
	}
	var out struct {
		AccessToken string          `json:"access_token"`
		TokenType   string          `json:"token_type"`
		ExpiresIn   json.RawMessage `json:"expires_in"`
		Error       string          `json:"error"`
		Desc        string          `json:"error_description"`
	}
	jerr := json.Unmarshal(data, &out)
	if resp.StatusCode != http.StatusOK {
		code := oauthErrorCode(out.Error)
		desc, _ := red.Apply(out.Desc)
		detail := fmt.Sprintf("token endpoint HTTP %d %s %s", resp.StatusCode, code, desc)
		switch {
		case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
			return "", 0, tokenErr(fmt.Sprintf("the token URL answered HTTP %d. Retry later.", resp.StatusCode), true, detail)
		case code == "invalid_client" || resp.StatusCode == http.StatusUnauthorized:
			return "", 0, tokenErr("the identity provider refused the client ID or secret (invalid_client). The user can check them in the service settings, and whether the client sends them as basic or body.", false, detail)
		case code == "invalid_scope":
			return "", 0, tokenErr("the identity provider refused the scope (invalid_scope). The user can fix the scope in the service settings.", false, detail)
		case code == "unauthorized_client" || code == "unsupported_grant_type":
			return "", 0, tokenErr("the identity provider does not allow the client credentials grant for this client ("+code+"). The user can enable it there.", false, detail)
		case resp.StatusCode >= 300 && resp.StatusCode < 400:
			return "", 0, tokenErr("the token URL redirected; sparekey doesn't follow redirects with credentials. The user can set the final token URL.", false, detail)
		}
		return "", 0, tokenErr(fmt.Sprintf("the token URL answered HTTP %d %s. The user can check the token URL and client settings.", resp.StatusCode, code), false, detail)
	}
	if jerr != nil || out.AccessToken == "" {
		return "", 0, tokenErr("the token URL's answer held no access token. The user can check the token URL.", false, "token endpoint answer is not a token response")
	}
	if strings.ContainsAny(out.AccessToken, "\r\n") || len(out.AccessToken) > 16<<10 {
		return "", 0, tokenErr("the token URL sent a malformed access token.", false, "")
	}
	if t := out.TokenType; t != "" && !strings.EqualFold(t, "bearer") {
		return "", 0, tokenErr(fmt.Sprintf("the identity provider issued a %q token; sparekey sends bearer tokens only.", oauthErrorCode(t)), false, "")
	}
	life := defaultTokenLife
	if s := strings.Trim(string(out.ExpiresIn), `"`); s != "" && s != "null" {
		if n, err := strconv.ParseFloat(s, 64); err == nil && n > 0 {
			life = time.Duration(n * float64(time.Second))
		}
	}
	life = max(life, minTokenLife)
	return out.AccessToken, life, nil
}

// oauthErrorCode keeps an error code only if it looks like one (RFC 6749
// 5.2: a short token of printable characters), so free text from the
// endpoint never reaches an agent.
func oauthErrorCode(s string) string {
	if len(s) == 0 || len(s) > 40 {
		return ""
	}
	for _, r := range s {
		if !(r == '_' || r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return ""
		}
	}
	return s
}

// withToken returns a copy of the secrets with the access token added, so
// the token is sent and redacted like a stored one.
func withToken(sec Secrets, tok string) Secrets {
	out := make(Secrets, len(sec)+1)
	for k, v := range sec {
		out[k] = v
	}
	out["token"] = tok
	return out
}
