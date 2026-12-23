// Package ssotest is a minimal OpenID Connect provider for tests: it signs
// in whoever the test says is at the keyboard, without a login form.
package ssotest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// User is the identity the provider hands out.
type User struct {
	Sub, Email, Name, Username string
	Verified                   bool
	Groups                     []string
}

type IdP struct {
	*httptest.Server
	ClientID, ClientSecret string

	mu      sync.Mutex
	user    User
	key     *rsa.PrivateKey
	codes   map[string]pending
	users   map[string]User   // sub -> what a refresh returns now
	refresh map[string]string // refresh token -> sub
}

type pending struct {
	user                       User
	nonce, challenge, redirect string
}

func New(clientID, secret string) *IdP {
	k, _ := rsa.GenerateKey(rand.Reader, 2048)
	p := &IdP{ClientID: clientID, ClientSecret: secret, key: k, codes: map[string]pending{}, users: map[string]User{}, refresh: map[string]string{}}
	mux := http.NewServeMux()
	p.Server = httptest.NewServer(mux)
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/jwks", "userinfo_endpoint": p.URL + "/userinfo",
			"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &k.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /authorize", p.authorize)
	mux.HandleFunc("POST /token", p.token)
	return p
}

// SignIn sets who the next sign-in is.
func (p *IdP) SignIn(u User) {
	p.mu.Lock()
	p.user = u
	p.mu.Unlock()
}

// Update changes what the provider says about u.Sub at the next refresh
// (for example, taken out of a group).
func (p *IdP) Update(u User) {
	p.mu.Lock()
	p.users[u.Sub] = u
	p.mu.Unlock()
}

// Remove deletes the account: its refresh tokens stop working.
func (p *IdP) Remove(sub string) {
	p.mu.Lock()
	delete(p.users, sub)
	for t, s := range p.refresh {
		if s == sub {
			delete(p.refresh, t)
		}
	}
	p.mu.Unlock()
}

func (p *IdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("client_id") != p.ClientID || q.Get("code_challenge_method") != "S256" {
		http.Error(w, "bad request", 400)
		return
	}
	b := make([]byte, 16)
	rand.Read(b)
	code := base64.RawURLEncoding.EncodeToString(b)
	p.mu.Lock()
	p.codes[code] = pending{user: p.user, nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
	p.mu.Unlock()
	u, _ := url.Parse(q.Get("redirect_uri"))
	v := u.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	u.RawQuery = v.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

func (p *IdP) token(w http.ResponseWriter, r *http.Request) {
	r.ParseForm()
	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	bad := func() {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
	}
	if id != p.ClientID || secret != p.ClientSecret {
		bad()
		return
	}
	if r.PostForm.Get("grant_type") == "refresh_token" {
		// Refresh tokens rotate, as with Authentik.
		p.mu.Lock()
		sub, ok := p.refresh[r.PostForm.Get("refresh_token")]
		delete(p.refresh, r.PostForm.Get("refresh_token"))
		u, live := p.users[sub]
		p.mu.Unlock()
		if !ok || !live {
			bad()
			return
		}
		p.respond(w, pending{user: u})
		return
	}
	p.mu.Lock()
	c, found := p.codes[r.PostForm.Get("code")]
	delete(p.codes, r.PostForm.Get("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	if !found || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge || r.PostForm.Get("redirect_uri") != c.redirect {
		bad()
		return
	}
	p.mu.Lock()
	p.users[c.user.Sub] = c.user
	p.mu.Unlock()
	p.respond(w, c)
}

func (p *IdP) respond(w http.ResponseWriter, c pending) {
	now := time.Now()
	claims := map[string]any{"iss": p.URL, "aud": p.ClientID, "sub": c.user.Sub, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
		"nonce": c.nonce, "email": c.user.Email, "email_verified": c.user.Verified, "name": c.user.Name,
		"preferred_username": c.user.Username, "groups": c.user.Groups}
	payload, _ := json.Marshal(claims)
	sig, _ := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: p.key, KeyID: "k1"}}, (&jose.SignerOptions{}).WithType("JWT"))
	obj, _ := sig.Sign(payload)
	raw, _ := obj.CompactSerialize()
	w.Header().Set("Content-Type", "application/json")
	b := make([]byte, 16)
	rand.Read(b)
	rt := base64.RawURLEncoding.EncodeToString(b)
	p.mu.Lock()
	p.refresh[rt] = c.user.Sub
	p.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{"access_token": "idp-access", "token_type": "Bearer", "expires_in": 300, "id_token": raw, "refresh_token": rt})
}
