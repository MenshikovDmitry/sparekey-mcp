// Command sparekey is a self-hosted MCP server that calls REST APIs for AI
// agents with credentials the agents never see.
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"sparekey-mcp/internal/admin"
	"sparekey-mcp/internal/clientip"
	"sparekey-mcp/internal/clients"
	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/mcpsrv"
	"sparekey-mcp/internal/oauth"
	"sparekey-mcp/internal/push"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// secret reads NAME_FILE first (mounted k8s/sops secret), then NAME.
func secret(name string) (string, error) {
	if f := os.Getenv(name + "_FILE"); f != "" {
		b, err := os.ReadFile(f)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	}
	return os.Getenv(name), nil
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "genkey" {
		b := make([]byte, 32)
		rand.Read(b)
		fmt.Println(base64.StdEncoding.EncodeToString(b))
		return
	}
	log.SetFlags(log.LstdFlags | log.LUTC)
	if len(os.Args) > 1 && os.Args[1] == "reset-passkeys" {
		// Recovery when a user lost their passkeys: run in the container,
		// e.g. kubectl exec deploy/sparekey -- sparekey-mcp reset-passkeys dima
		if len(os.Args) != 3 {
			log.Fatal("usage: sparekey-mcp reset-passkeys <user name or id>")
		}
		st, err := store.Open(filepath.Join(env("SPAREKEY_DATA", "/data"), "sparekey.db"))
		if err != nil {
			log.Fatal(err)
		}
		n, err := st.ResetPasskeys(os.Args[2])
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("removed %d passkey(s) of %s\n", n, os.Args[2])
		return
	}
	mk, err := secret("SPAREKEY_MASTER_KEY")
	if err != nil || mk == "" {
		log.Fatalf("master key missing: set SPAREKEY_MASTER_KEY_FILE (preferred) or SPAREKEY_MASTER_KEY; generate one with `sparekey-mcp genkey` (%v)", err)
	}
	if os.Getenv("SPAREKEY_MASTER_KEY") != "" {
		log.Printf("warning: master key from environment; prefer SPAREKEY_MASTER_KEY_FILE")
	}
	kek, err := seal.ParseKEK([]byte(mk))
	if err != nil {
		log.Fatal(err)
	}
	dataDir := env("SPAREKEY_DATA", "/data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	os.Chmod(dataDir, 0o700) // the image's /data predates the umask
	st, err := store.Open(filepath.Join(dataDir, "sparekey.db"))
	if err != nil {
		log.Fatal(err)
	}
	for _, f := range []string{"sparekey.db", "sparekey.db-wal", "sparekey.db-shm"} {
		os.Chmod(filepath.Join(dataDir, f), 0o600) // files from older versions
	}
	auditDays := 90
	if v, err := strconv.Atoi(os.Getenv("SPAREKEY_AUDIT_DAYS")); err == nil && v > 0 {
		auditDays = v
	}
	go func() {
		for {
			if n, err := st.PruneAudit(time.Duration(auditDays) * 24 * time.Hour); err == nil && n > 0 {
				log.Printf("audit: removed %d entries older than %d days", n, auditDays)
			}
			time.Sleep(24 * time.Hour)
		}
	}()
	e, err := core.New(st, kek)
	if err != nil {
		log.Fatal(err)
	}
	if err := fileConfig(e); err != nil {
		log.Fatal(err)
	}
	pw, err := secret("SPAREKEY_ADMIN_PASSWORD")
	if err != nil {
		log.Fatal(err)
	}
	cfg, err := loadAuth()
	if err != nil {
		log.Fatal(err)
	}
	proxies, err := clientip.Parse(os.Getenv("SPAREKEY_TRUSTED_PROXIES"))
	if err != nil {
		log.Fatal(err)
	}
	tlsCfg, err := tlsConfig(os.Getenv("SPAREKEY_TLS_CERT_FILE"), os.Getenv("SPAREKEY_TLS_KEY_FILE"))
	if err != nil {
		log.Fatal(err)
	}
	adminUser := env("SPAREKEY_ADMIN_USER", "admin")
	pwFile := ""
	if cfg.local {
		pwFile = filepath.Join(dataDir, "admin_password")
	}
	if _, err := admin.BootstrapFile(e, adminUser, pw, pwFile); err != nil {
		log.Fatal(err)
	}
	adm := &admin.Server{E: e, RequireEncrypted: os.Getenv("SPAREKEY_REQUIRE_ENCRYPTED_SECRETS") == "1",
		CookieSecure: env("SPAREKEY_COOKIE_SECURE", "auto"), LocalLogin: cfg.local, SSOName: cfg.ssoName, SSOIcon: cfg.ssoIcon, BootstrapUser: adminUser, PublicURL: cfg.publicURL,
		Proxies: proxies}
	// SPAREKEY_SESSION_DAYS: days without use before a sign-in ends.
	if v, err := strconv.Atoi(os.Getenv("SPAREKEY_SESSION_DAYS")); err == nil && v > 0 && v <= 365 {
		adm.SessionTTL = time.Duration(v) * 24 * time.Hour
	}
	if os.Getenv("SPAREKEY_PUSH") != "off" {
		// Browser notifications (Web Push) for calls waiting for approval.
		pn, err := push.Load(st, e.Box, env("SPAREKEY_PUSH_SUBJECT", "https://github.com/MenshikovDmitry/sparekey-mcp"), e.P.PublicClient(15*time.Second))
		if err != nil {
			log.Printf("push: %v (browser notifications are off)", err)
		} else {
			e.Notify, adm.Push = pn.Notify, pn
		}
	}

	mcpMux := http.NewServeMux()
	if v, err := strconv.Atoi(os.Getenv("SPAREKEY_MAX_OUTPUT_CHARS")); err == nil && v >= 1000 {
		mcpsrv.MaxOutputChars = v
	}
	var mo mcpsrv.Options
	if cfg.sso != nil {
		cfg.sso.Box = e.Box // keeps the provider's refresh tokens for rechecks
		go func() {
			if err := cfg.sso.Check(context.Background()); err != nil {
				log.Printf("sso: %v (will retry at the next sign-in)", err)
			} else {
				log.Printf("sso: using %s (sign-up: %s)", cfg.sso.Cfg.Issuer, cfg.sso.Cfg.Mode())
			}
			// Ask the provider again about each user now and then, so
			// someone removed there loses agent keys and sign-ins too.
			for {
				time.Sleep(15 * time.Minute)
				cfg.sso.Sweep(context.Background(), st)
			}
		}()
		if cfg.publicURL != "" {
			adm.SSO = cfg.sso
		}
		if cfg.mcpURL != "" && os.Getenv("SPAREKEY_OAUTH") == "off" {
			adm.OAuthReason = "turned off with SPAREKEY_OAUTH=off"
		}
		if cfg.mcpURL != "" && os.Getenv("SPAREKEY_OAUTH") != "off" {
			as := &oauth.Server{S: st, SSO: cfg.sso, Issuer: cfg.mcpURL, AccessTTL: cfg.accessTTL, RefreshTTL: cfg.refreshTTL, BootstrapUser: adminUser, Proxies: proxies}
			if os.Getenv("SPAREKEY_OAUTH_CLIENT_METADATA") != "off" {
				as.Fetch = e.P.PublicClient(10 * time.Second) // CIMD: claude.ai, ChatGPT
			}
			as.Routes(mcpMux)
			mo = mcpsrv.Options{OAuth: as.Verify, ResourceMetadataURL: as.MetadataURL()}
			adm.OAuthEnabled, adm.MCPURL, adm.OAuthIssuer, adm.OAuthCIMD = true, as.Resource(), as.Issuer, as.Fetch != nil
			go func() {
				for {
					as.Prune()
					time.Sleep(10 * time.Minute)
				}
			}()
			log.Printf("oauth: MCP clients can sign in at %s (access tokens %s, refresh tokens %s)", as.Resource(), cfg.accessTTL, cfg.refreshTTL)
		}
	}
	if cfg.mcpURL != "" && adm.MCPURL == "" {
		adm.MCPURL = strings.TrimRight(cfg.mcpURL, "/") + "/mcp"
	}
	if w := sameHost(cfg.publicURL, cfg.mcpURL); w != "" {
		log.Printf("WARNING: %s", w)
	}
	mo.AdminURL, e.AdminURL = cfg.publicURL, cfg.publicURL
	mo.UploadBase = uploadBase(cmp.Or(strings.TrimSpace(os.Getenv("SPAREKEY_UPLOAD_URL")), cfg.mcpURL), os.Getenv("SPAREKEY_UPLOAD_ALLOW_HTTP") == "true")
	e.P.Mem = mcpsrv.FileMemory()
	setupOn := os.Getenv("SPAREKEY_SETUP_PAGE") != "off"
	if setupOn {
		mo.SetupURL = "/setup"
		if adm.MCPURL != "" {
			mo.SetupURL = strings.TrimSuffix(adm.MCPURL, "/mcp") + "/setup"
		}
	}
	mcpMux.Handle("/mcp", mcpsrv.Handler(e, mo))
	if setupOn {
		setup := clients.Setup(adm.MCPURL, mo.ResourceMetadataURL)
		mcpMux.Handle("GET /setup", setup)
		mcpMux.Handle("GET /setup.json", setup)
		mcpMux.Handle("GET /{$}", http.RedirectHandler("/setup", http.StatusFound)) // someone opened the bare MCP address
		// The admin listener can only point at a known MCP URL.
		if adm.MCPURL != "" {
			adm.Setup = setup
		}
	}
	mcpMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	servers := []*http.Server{
		// WriteTimeout leaves room for a search that waits for review (60 s)
		// plus the slowest upstream timeout.
		{Addr: env("SPAREKEY_MCP_ADDR", ":8080"), Handler: mcpListener(e, mcpMux), ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 200 * time.Second, IdleTimeout: 120 * time.Second},
		{Addr: env("SPAREKEY_ADMIN_ADDR", ":8081"), Handler: adm.Handler(), ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second},
	}
	for i, s := range servers {
		name := []string{"mcp", "admin"}[i]
		go func() {
			log.Printf("%s listening on %s (%s)", name, s.Addr, map[bool]string{true: "https", false: "http"}[tlsCfg != nil])
			if n := transportNote(name, s.Addr, tlsCfg != nil, proxies); n != "" {
				log.Print(n)
			}
			var err error
			if tlsCfg != nil {
				s.TLSConfig = tlsCfg
				err = s.ListenAndServeTLS("", "")
			} else {
				err = s.ListenAndServe()
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatal(err)
			}
		}()
	}
	log.Printf("sparekey %s ready (master key id %s)", mcpsrv.Version, kek.ID)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		s.Shutdown(ctx)
	}
	st.DB.Close()
}

// uploadBase checks the address agents send files to. The upload URL is
// its own credential, so over plain http anyone on the path could take it:
// http is accepted only for loopback, or when explicitly allowed.
func uploadBase(v string, allowHTTP bool) string {
	v = strings.TrimRight(v, "/")
	if v == "" {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.RawQuery != "" || u.Fragment != "" {
		log.Printf("WARNING: upload_url is off: SPAREKEY_UPLOAD_URL must be a base URL like https://sparekey-mcp.example.com")
		return ""
	}
	if u.Scheme == "http" {
		ip := net.ParseIP(u.Hostname())
		switch {
		case u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback()):
		case allowHTTP:
			log.Printf("WARNING: upload URLs go out over plain http (%s); anyone who can see that traffic can take an upload URL. SPAREKEY_UPLOAD_ALLOW_HTTP=true allows it.", u.Host)
		default:
			log.Printf("WARNING: upload_url is off: %s is plain http, and an upload URL is a credential. Put the MCP port behind https, or set SPAREKEY_UPLOAD_ALLOW_HTTP=true on a trusted network.", u.Host)
			return ""
		}
	}
	return v
}

// mcpListener caps request bodies at 2 MB, except uploads, which carry
// their own cap (the file limit).
func mcpListener(e *core.Engine, mcpMux http.Handler) http.Handler {
	capped := http.MaxBytesHandler(mcpMux, 2<<20)
	up := mcpsrv.UploadHandler(e)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/upload/") {
			up.ServeHTTP(w, r)
			return
		}
		capped.ServeHTTP(w, r)
	})
}

// fileConfig reads the limits for binary bodies.
func fileConfig(e *core.Engine) error {
	num := func(name string, def, lo int) (int, error) {
		v := strings.TrimSpace(os.Getenv(name))
		if v == "" {
			return def, nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < lo {
			return 0, fmt.Errorf("%s must be a whole number of at least %d", name, lo)
		}
		return n, nil
	}
	fileMB, err := num("SPAREKEY_MAX_FILE_MB", 50, 1)
	if err != nil {
		return err
	}
	storeMB, err := num("SPAREKEY_FILE_STORE_MB", 128, 1)
	if err != nil {
		return err
	}
	imgKB, err := num("SPAREKEY_MAX_IMAGE_KB", 1024, 0)
	if err != nil {
		return err
	}
	e.P.MaxFileBytes = int64(fileMB) << 20
	mcpsrv.FileStoreBytes = int64(storeMB) << 20
	mcpsrv.MaxImageBytes = imgKB << 10
	if mcpsrv.MaxTransfers, err = num("SPAREKEY_MAX_TRANSFERS", 4, 1); err != nil {
		return err
	}
	switch m := env("SPAREKEY_FILE_URLS", "public"); m {
	case "public", "private", "off":
		e.P.FetchMode = m
	default:
		return fmt.Errorf("SPAREKEY_FILE_URLS must be public, private or off")
	}
	return nil
}

// sameHost spots SPAREKEY_PUBLIC_URL and SPAREKEY_MCP_PUBLIC_URL pointing
// at one address: the admin UI and MCP are separate listeners, so a reverse
// proxy can only serve both there by path, and then the URLs need paths.
func sameHost(admin, mcp string) string {
	a, err1 := url.Parse(admin)
	m, err2 := url.Parse(mcp)
	if admin == "" || mcp == "" || err1 != nil || err2 != nil || a.Host != m.Host || a.Scheme != m.Scheme {
		return ""
	}
	if strings.Trim(a.Path, "/") == strings.Trim(m.Path, "/") {
		return fmt.Sprintf("SPAREKEY_PUBLIC_URL and SPAREKEY_MCP_PUBLIC_URL are both %s://%s with no path to tell them apart; the admin UI (:8081) and MCP (:8080) are separate listeners. Use two hostnames, or route by path and put the paths in the URLs.", a.Scheme, a.Host)
	}
	return ""
}
