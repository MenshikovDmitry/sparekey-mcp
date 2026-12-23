package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"sparekey-mcp/internal/admin"
	"sparekey-mcp/internal/sso"
)

type authCfg struct {
	sso                   *sso.Provider
	publicURL, mcpURL     string
	local                 bool
	ssoName, ssoIcon      string
	accessTTL, refreshTTL time.Duration
}

func list(k string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(os.Getenv(k), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }) {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

func baseURL(k string) (string, error) {
	v := strings.TrimRight(strings.TrimSpace(os.Getenv(k)), "/")
	if v == "" {
		return "", nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%s must be a base URL like https://sparekey.example.com", k)
	}
	if u.Scheme == "http" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" {
		fmt.Fprintf(os.Stderr, "warning: %s is plain http; OAuth clients such as claude.ai need https\n", k)
	}
	return v, nil
}

func duration(k string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(k)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Second {
		return 0, fmt.Errorf("%s: want a duration such as 24h or 30m", k)
	}
	return d, nil
}

// loadAuth reads the sign-in settings. Without SPAREKEY_OIDC_ISSUER,
// sparekey runs as before: one local admin and agent keys.
func loadAuth() (*authCfg, error) {
	c := &authCfg{local: os.Getenv("SPAREKEY_LOCAL_LOGIN") != "0"}
	var err error
	if c.publicURL, err = baseURL("SPAREKEY_PUBLIC_URL"); err != nil {
		return nil, err
	}
	if c.mcpURL, err = baseURL("SPAREKEY_MCP_PUBLIC_URL"); err != nil {
		return nil, err
	}
	if err := oauthURLSafe(c.mcpURL); err != nil && os.Getenv("SPAREKEY_OAUTH") != "off" {
		return nil, err
	}
	if c.accessTTL, err = duration("SPAREKEY_OAUTH_ACCESS_TTL", 24*time.Hour); err != nil {
		return nil, err
	}
	if c.refreshTTL, err = duration("SPAREKEY_OAUTH_REFRESH_TTL", 30*24*time.Hour); err != nil {
		return nil, err
	}
	iss := strings.TrimSpace(os.Getenv("SPAREKEY_OIDC_ISSUER"))
	if iss == "" {
		if c.mcpURL != "" && os.Getenv("SPAREKEY_OAUTH") != "off" {
			return nil, errors.New("SPAREKEY_MCP_PUBLIC_URL turns on OAuth for MCP clients, which needs SPAREKEY_OIDC_ISSUER and the other OIDC settings")
		}
		if !c.local {
			return nil, errors.New("SPAREKEY_LOCAL_LOGIN=0 needs single sign-on: set SPAREKEY_OIDC_ISSUER")
		}
		return c, nil
	}
	secretV, err := secret("SPAREKEY_OIDC_CLIENT_SECRET")
	if err != nil {
		return nil, err
	}
	cfg := sso.Config{
		Issuer: iss, ClientID: os.Getenv("SPAREKEY_OIDC_CLIENT_ID"), ClientSecret: secretV,
		Scopes: list("SPAREKEY_OIDC_SCOPES"), GroupsClaim: os.Getenv("SPAREKEY_OIDC_GROUPS_CLAIM"),
		AllowedGroups: list("SPAREKEY_OIDC_ALLOWED_GROUPS"), AllowedDomains: list("SPAREKEY_OIDC_ALLOWED_DOMAINS"),
		AdminGroups: list("SPAREKEY_OIDC_ADMIN_GROUPS"), AdminEmails: list("SPAREKEY_ADMIN_EMAIL"),
		TrustEmail: os.Getenv("SPAREKEY_OIDC_TRUST_EMAIL") == "1",
		Signup:     strings.ToLower(strings.TrimSpace(os.Getenv("SPAREKEY_SIGNUP"))),
	}
	switch cfg.Signup {
	case "", sso.SignupGroups, sso.SignupInvite, sso.SignupOpen:
	default:
		return nil, errors.New("SPAREKEY_SIGNUP must be groups (default), invite or open")
	}
	if cfg.Mode() != sso.SignupGroups && (len(cfg.AllowedGroups) > 0 || len(cfg.AllowedDomains) > 0) {
		log.Printf("SPAREKEY_SIGNUP=%s: SPAREKEY_OIDC_ALLOWED_GROUPS and _DOMAINS are ignored (they apply in groups mode)", cfg.Mode())
	}
	if cfg.ClientID == "" {
		return nil, errors.New("SPAREKEY_OIDC_CLIENT_ID is required with SPAREKEY_OIDC_ISSUER")
	}
	if len(cfg.AdminEmails) == 0 && len(cfg.AdminGroups) == 0 {
		return nil, errors.New("set SPAREKEY_ADMIN_EMAIL or SPAREKEY_OIDC_ADMIN_GROUPS so someone can sign in as an admin")
	}
	if c.publicURL == "" && c.mcpURL == "" {
		return nil, errors.New("single sign-on needs SPAREKEY_PUBLIC_URL (admin UI) and/or SPAREKEY_MCP_PUBLIC_URL (MCP clients), for the sign-in return addresses")
	}
	if c.publicURL == "" && !c.local {
		return nil, errors.New("SPAREKEY_LOCAL_LOGIN=0 with no SPAREKEY_PUBLIC_URL would leave no way into the admin UI")
	}
	var ok bool
	c.ssoName, c.ssoIcon, ok = admin.ResolveProvider(os.Getenv("SPAREKEY_OIDC_PROVIDER_NAME"), os.Getenv("SPAREKEY_OIDC_PROVIDER_ICON"), iss)
	if !ok {
		log.Printf("SPAREKEY_OIDC_PROVIDER_ICON: no logo named %q, using the generic one; known: %s", os.Getenv("SPAREKEY_OIDC_PROVIDER_ICON"), strings.Join(admin.ProviderIcons(), ", "))
	}
	c.sso = sso.New(cfg)
	return c, nil
}

// oauthURLSafe refuses plain http for the OAuth issuer except on this
// machine: sign-in codes, tokens and the sign-in cookie would cross the
// network in clear. A private host with https is fine (desktop clients on a
// LAN); cloud apps need it reachable from the internet, which sparekey
// can't check from inside.
func oauthURLSafe(v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil {
		return err
	}
	if u.Scheme == "http" && !loopback(u.Hostname()) {
		return errors.New("SPAREKEY_MCP_PUBLIC_URL is plain http on " + u.Hostname() + ": OAuth needs https (http only on localhost). Put sparekey behind an https reverse proxy, or set SPAREKEY_OAUTH=off to use agent keys only")
	}
	return nil
}

func loopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
