// Command uiserver runs the admin UI with a fake identity provider, for
// the browser tests in testenv/ui (users-test.py) and CI. Dummy data only.
// POST /__test/as?sub=&email=&name=&groups=a,b sets who the next sign-in is.
// POST /__test/suggest adds agent suggestions for the signed-in user, as if
// an agent had called suggest_paths or suggest_service (body: service +
// paths, or proposal). With -oauth the UI sees app sign-in on, and
// POST /__test/grant?name= adds a connected app for the signed-in user, as if
// that app had just signed in. Never run it anywhere real: anyone who can reach it
// can sign in.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sparekey-mcp/internal/admin"
	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/push"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/sso"
	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:18081", "listen address (keep it on loopback)")
	signup := flag.String("signup", "invite", "sign-up mode: groups, invite or open")
	pushOn := flag.Bool("push", false, "turn browser notifications on (nothing is ever sent from tests)")
	oauthOn := flag.Bool("oauth", false, "show app sign-in as on, with a public https MCP URL (no real OAuth server runs)")
	flag.Parse()
	dir, err := os.MkdirTemp("", "sparekey-ui")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	st, err := store.Open(filepath.Join(dir, "s.db"))
	if err != nil {
		log.Fatal(err)
	}
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("ab", 32))) // dummy master key
	e, err := core.New(st, kek)
	if err != nil {
		log.Fatal(err)
	}
	if _, err := admin.Bootstrap(e, "admin", "dummy-ui-password-1", false); err != nil {
		log.Fatal(err)
	}
	idp := ssotest.New("sk", "dummy-secret")
	defer idp.Close()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatal(err)
	}
	s := &admin.Server{E: e, CookieSecure: "false", BootstrapUser: "admin", PublicURL: "http://" + ln.Addr().String(),
		SSO: sso.New(sso.Config{Issuer: idp.URL, ClientID: "sk", ClientSecret: "dummy-secret", Signup: *signup,
			AdminEmails: []string{"boss@example.com"}, AllowedGroups: []string{"users"}})}
	if *oauthOn {
		s.OAuthEnabled, s.MCPURL, s.OAuthIssuer, s.OAuthCIMD = true, "https://sparekey.example.test/mcp", "https://sparekey.example.test", true
	}
	if *pushOn {
		if s.Push, err = push.Load(st, e.Box, "https://example.com/sparekey-ui-test", e.P.PublicClient(5*time.Second)); err != nil {
			log.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /__test/as", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		u := ssotest.User{Sub: q.Get("sub"), Email: q.Get("email"), Username: q.Get("name"), Verified: true}
		if g := q.Get("groups"); g != "" {
			u.Groups = strings.Split(g, ",")
		}
		idp.SignIn(u)
		w.Write([]byte("ok"))
	})
	signedIn := func(w http.ResponseWriter, r *http.Request) *store.UISession {
		c, err := r.Cookie("kh_session")
		if err != nil {
			http.Error(w, "sign in first", 401)
			return nil
		}
		h := sha256.Sum256([]byte(c.Value))
		ss, _ := st.UISession(hex.EncodeToString(h[:]))
		if ss == nil {
			http.Error(w, "sign in first", 401)
		}
		return ss
	}
	mux.HandleFunc("POST /__test/grant", func(w http.ResponseWriter, r *http.Request) {
		ss := signedIn(w, r)
		if ss == nil {
			return
		}
		c := &store.OAuthClient{ID: store.NewID(), Name: r.URL.Query().Get("name"), RedirectURIs: []string{"https://app.example.test/callback"}}
		if err := st.AddOAuthClient(c); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		g := &store.OAuthGrant{UserID: ss.UserID, ClientID: c.ID, Resource: s.MCPURL, Scope: "mcp"}
		if err := st.NewGrant(g); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Write([]byte(g.ID))
	})
	mux.HandleFunc("POST /__test/suggest", func(w http.ResponseWriter, r *http.Request) {
		ss := signedIn(w, r)
		if ss == nil {
			return
		}
		var in struct {
			Agent    string                  `json:"agent"`
			KeyID    string                  `json:"key_id"`
			Service  string                  `json:"service"`
			Paths    []store.Suggested       `json:"paths"`
			Proposal *store.SuggestedService `json:"proposal"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if in.Agent == "" {
			in.Agent = "claude-code"
		}
		if in.Proposal != nil {
			x := in.Proposal
			x.OwnerID, x.Agent = ss.UserID, in.Agent
			for i := range x.Paths {
				x.Paths[i].Agent = in.Agent
			}
			if _, err := st.AddSuggestedService(x); err != nil {
				http.Error(w, err.Error(), 500)
				return
			}
			w.Write([]byte(x.ID))
			return
		}
		svc, _ := st.Service(ss.UserID, in.Service)
		if svc == nil {
			http.Error(w, "no such service", 404)
			return
		}
		if _, _, err := st.AddSuggested(svc.ID, in.Agent, in.KeyID, in.Paths); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Write([]byte("ok"))
	})
	mux.Handle("/", s.Handler())
	log.Printf("ui test server on http://%s (sign-up: %s)", ln.Addr(), *signup)
	log.Fatal(http.Serve(ln, mux))
}
