// Command uiserver runs the admin UI with a fake identity provider, for
// the browser tests in testenv/ui (users-test.py) and CI. Dummy data only.
// POST /__test/as?sub=&email=&name=&groups=a,b sets who the next sign-in is.
// Never run it anywhere real: anyone who can reach it can sign in.
package main

import (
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
	mux.Handle("/", s.Handler())
	log.Printf("ui test server on http://%s (sign-up: %s)", ln.Addr(), *signup)
	log.Fatal(http.Serve(ln, mux))
}
