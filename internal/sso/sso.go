// Package sso signs users in with an OpenID Connect provider (code flow with
// PKCE) and decides who gets in and who is an admin. It is used by the admin
// UI and by the OAuth server that MCP clients sign in through.
package sso

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"sparekey-mcp/internal/seal"
)

// Config comes from the environment (see the README).
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	Scopes       []string // default: openid email profile
	GroupsClaim  string   // default: groups

	// Signup says who may become a sparekey user at their first sign-in:
	// SignupGroups (default) members of AllowedGroups, rechecked at every
	// sign-in and refresh; SignupInvite only with an admin's invite link;
	// SignupOpen anyone the provider signs in.
	Signup string

	AllowedGroups  []string // groups mode: members may sign in
	AllowedDomains []string // groups mode: users with a verified email at these domains may sign in
	AdminGroups    []string // members are admins
	AdminEmails    []string // these verified emails are admins; the first one to sign in takes over the 0.1 admin's data
	TrustEmail     bool     // treat emails as verified even without email_verified
}

const (
	SignupGroups = "groups"
	SignupInvite = "invite"
	SignupOpen   = "open"
)

// Mode is the sign-up mode, groups when unset.
func (c *Config) Mode() string {
	if c.Signup == "" {
		return SignupGroups
	}
	return c.Signup
}

// Identity is what the provider says about the user.
type Identity struct {
	Issuer, Subject string
	Email           string
	EmailVerified   bool
	Name, Username  string
	Groups          []string
	RefreshToken    string // the provider's, for rechecks; never shown or logged
}

var ErrNotAllowed = errors.New("this account is not allowed to use sparekey")

func (c *Config) verified(id *Identity) bool {
	return id.Email != "" && (id.EmailVerified || c.TrustEmail)
}

func overlap(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return true
			}
		}
	}
	return false
}

// adminEmail says whether the identity has a verified admin email.
func (c *Config) adminEmail(id *Identity) bool {
	if !c.verified(id) {
		return false
	}
	for _, e := range c.AdminEmails {
		if e != "" && strings.EqualFold(strings.TrimSpace(e), id.Email) {
			return true
		}
	}
	return false
}

// Decide says whether the identity may sign in and whether it is an admin.
// allowed is the groups rule: with no allow rules only admins get in. In
// invite and open modes the caller decides who may join.
func (c *Config) Decide(id *Identity) (allowed, admin bool) {
	email := strings.ToLower(id.Email)
	admin = overlap(id.Groups, c.AdminGroups) || c.adminEmail(id)
	allowed = admin || overlap(id.Groups, c.AllowedGroups)
	if !allowed && c.verified(id) {
		if at := strings.LastIndexByte(email, '@'); at > 0 {
			for _, d := range c.AllowedDomains {
				if strings.EqualFold(strings.TrimPrefix(d, "@"), email[at+1:]) {
					allowed = true
				}
			}
		}
	}
	return allowed, admin
}

// Provider runs logins against one identity provider. Discovery is lazy and
// retried, so sparekey starts even while the provider is down.
type Provider struct {
	Cfg    Config
	Client *http.Client // for calls to the provider; nil means a default with a timeout
	Box    *seal.Box    // seals the provider's refresh tokens; nil turns rechecks off

	warned atomic.Bool

	mu    sync.Mutex
	prov  *oidc.Provider
	ver   *oidc.IDTokenVerifier
	flows map[string]*flow
}

type flow struct {
	verifier, nonce, binding, redirect string
	data                               any
	exp                                time.Time
}

const (
	flowTTL  = 10 * time.Minute
	maxFlows = 2000
)

func New(cfg Config) *Provider {
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{oidc.ScopeOpenID, "email", "profile"}
		if cfg.Mode() == SignupGroups {
			// A provider refresh token lets sparekey recheck the groups
			// later, so someone taken out of a group loses access.
			cfg.Scopes = append(cfg.Scopes, oidc.ScopeOfflineAccess)
		}
	}
	if cfg.GroupsClaim == "" {
		cfg.GroupsClaim = "groups"
	}
	return &Provider{Cfg: cfg, flows: map[string]*flow{}}
}

func (p *Provider) ctx(ctx context.Context) context.Context {
	c := p.Client
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	return oidc.ClientContext(ctx, c)
}

func (p *Provider) discover(ctx context.Context) (*oidc.Provider, *oidc.IDTokenVerifier, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.prov != nil {
		return p.prov, p.ver, nil
	}
	pr, err := oidc.NewProvider(p.ctx(ctx), p.Cfg.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("identity provider not reachable: %w", err)
	}
	p.prov, p.ver = pr, pr.Verifier(&oidc.Config{ClientID: p.Cfg.ClientID})
	return p.prov, p.ver, nil
}

// Check discovers the provider now, to report problems at startup.
func (p *Provider) Check(ctx context.Context) error {
	_, _, err := p.discover(ctx)
	return err
}

func (p *Provider) oauth(pr *oidc.Provider, redirect string) *oauth2.Config {
	return &oauth2.Config{ClientID: p.Cfg.ClientID, ClientSecret: p.Cfg.ClientSecret, Endpoint: pr.Endpoint(),
		RedirectURL: redirect, Scopes: p.Cfg.Scopes}
}

func rnd() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Start begins a login that returns to redirect. It gives the provider URL
// to send the browser to, and a binding value the caller must put in a
// cookie: Finish only completes a login in the browser that started it.
// data comes back from Finish.
func (p *Provider) Start(ctx context.Context, redirect string, data any) (authURL, binding string, err error) {
	pr, _, err := p.discover(ctx)
	if err != nil {
		return "", "", err
	}
	f := &flow{verifier: oauth2.GenerateVerifier(), nonce: rnd(), binding: rnd(), redirect: redirect, data: data, exp: time.Now().Add(flowTTL)}
	state := rnd()
	p.mu.Lock()
	now := time.Now()
	for k, x := range p.flows {
		if now.After(x.exp) {
			delete(p.flows, k)
		}
	}
	if len(p.flows) >= maxFlows {
		p.mu.Unlock()
		return "", "", errors.New("too many sign-ins in progress, try again in a few minutes")
	}
	p.flows[state] = f
	p.mu.Unlock()
	u := p.oauth(pr, redirect).AuthCodeURL(state, oidc.Nonce(f.nonce), oauth2.S256ChallengeOption(f.verifier))
	return u, f.binding, nil
}

// Finish completes a login from the provider's callback: state and code
// come from the query, binding from the cookie Start asked for.
func (p *Provider) Finish(ctx context.Context, state, code, binding string) (*Identity, any, error) {
	p.mu.Lock()
	f := p.flows[state]
	delete(p.flows, state) // one use, even if it fails
	p.mu.Unlock()
	if f == nil || time.Now().After(f.exp) {
		return nil, nil, errors.New("this sign-in expired or was already used; start again")
	}
	if subtle.ConstantTimeCompare([]byte(f.binding), []byte(binding)) != 1 {
		return nil, nil, errors.New("this sign-in was started in another browser; start again")
	}
	pr, ver, err := p.discover(ctx)
	if err != nil {
		return nil, nil, err
	}
	conf := p.oauth(pr, f.redirect)
	tok, err := conf.Exchange(p.ctx(ctx), code, oauth2.VerifierOption(f.verifier))
	if err != nil {
		return nil, nil, fmt.Errorf("the identity provider refused the sign-in code: %w", err)
	}
	raw, _ := tok.Extra("id_token").(string)
	if raw == "" {
		return nil, nil, errors.New("the identity provider sent no ID token (is the openid scope allowed?)")
	}
	idt, err := ver.Verify(p.ctx(ctx), raw)
	if err != nil {
		return nil, nil, fmt.Errorf("ID token rejected: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(f.nonce)) != 1 {
		return nil, nil, errors.New("ID token rejected: nonce mismatch")
	}
	claims := map[string]any{}
	if err := idt.Claims(&claims); err != nil {
		return nil, nil, err
	}
	id := p.identity(ctx, pr, tok, idt.Issuer, idt.Subject, claims)
	id.RefreshToken = tok.RefreshToken
	return id, f.data, nil
}

// identity builds what the provider says from ID token claims, adding
// userinfo when email or groups are missing (some providers put them only
// there).
func (p *Provider) identity(ctx context.Context, pr *oidc.Provider, tok *oauth2.Token, iss, sub string, claims map[string]any) *Identity {
	if _, ok := claims[p.Cfg.GroupsClaim]; !ok || claims["email"] == nil {
		if ui, err := pr.UserInfo(p.ctx(ctx), oauth2.StaticTokenSource(tok)); err == nil && ui.Subject == sub {
			extra := map[string]any{}
			if ui.Claims(&extra) == nil {
				for k, v := range extra {
					if _, ok := claims[k]; !ok {
						claims[k] = v
					}
				}
			}
		}
	}
	id := &Identity{Issuer: iss, Subject: sub}
	id.Email, _ = claims["email"].(string)
	id.EmailVerified = verifiedClaim(claims["email_verified"])
	id.Name, _ = claims["name"].(string)
	id.Username, _ = claims["preferred_username"].(string)
	id.Groups = strList(claims[p.Cfg.GroupsClaim])
	return id
}

// errGone: the provider refused the refresh token (the account was
// removed or deactivated, or the token expired or was revoked).
var errGone = errors.New("the identity provider no longer accepts this sign-in")

// refresh asks the provider again who sub is, with its refresh token. It
// returns the new refresh token when the provider rotated it.
func (p *Provider) refresh(ctx context.Context, rt, sub string) (*Identity, string, error) {
	pr, ver, err := p.discover(ctx)
	if err != nil {
		return nil, "", err
	}
	tok, err := p.oauth(pr, "").TokenSource(p.ctx(ctx), &oauth2.Token{RefreshToken: rt}).Token()
	if err != nil {
		var re *oauth2.RetrieveError
		if errors.As(err, &re) && (re.ErrorCode == "invalid_grant" || re.ErrorCode == "unauthorized_client") {
			return nil, "", errGone
		}
		return nil, "", err
	}
	claims := map[string]any{}
	iss := p.Cfg.Issuer
	if raw, _ := tok.Extra("id_token").(string); raw != "" {
		idt, err := ver.Verify(p.ctx(ctx), raw)
		if err != nil {
			return nil, "", fmt.Errorf("ID token rejected: %w", err)
		}
		if idt.Subject != sub {
			return nil, "", errGone
		}
		if err := idt.Claims(&claims); err != nil {
			return nil, "", err
		}
		iss = idt.Issuer
	} else {
		ui, err := pr.UserInfo(p.ctx(ctx), oauth2.StaticTokenSource(tok))
		if err != nil {
			return nil, "", err
		}
		if ui.Subject != sub {
			return nil, "", errGone
		}
		if err := ui.Claims(&claims); err != nil {
			return nil, "", err
		}
	}
	id := p.identity(ctx, pr, tok, iss, sub, claims)
	next := ""
	if tok.RefreshToken != "" && tok.RefreshToken != rt {
		next = tok.RefreshToken
	}
	return id, next, nil
}

func verifiedClaim(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x == "true"
	}
	return false
}

func strList(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := []string{}
		for _, e := range x {
			if s, ok := e.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
