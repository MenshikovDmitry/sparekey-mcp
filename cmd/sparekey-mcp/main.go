// Command sparekey is a self-hosted MCP server that calls REST APIs for AI
// agents with credentials the agents never see.
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"sparekey-mcp/internal/admin"
	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/mcpsrv"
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
	pw, err := secret("SPAREKEY_ADMIN_PASSWORD")
	if err != nil {
		log.Fatal(err)
	}
	if err := admin.Bootstrap(e, env("SPAREKEY_ADMIN_USER", "admin"), pw); err != nil {
		log.Fatal(err)
	}
	adm := &admin.Server{E: e, RequireEncrypted: os.Getenv("SPAREKEY_REQUIRE_ENCRYPTED_SECRETS") == "1",
		CookieSecure: env("SPAREKEY_COOKIE_SECURE", "auto")}

	mcpMux := http.NewServeMux()
	if v, err := strconv.Atoi(os.Getenv("SPAREKEY_MAX_OUTPUT_CHARS")); err == nil && v >= 1000 {
		mcpsrv.MaxOutputChars = v
	}
	mcpMux.Handle("/mcp", mcpsrv.Handler(e))
	mcpMux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	servers := []*http.Server{
		// WriteTimeout leaves room for a search that waits for review (60 s)
		// plus the slowest upstream timeout.
		{Addr: env("SPAREKEY_MCP_ADDR", ":8080"), Handler: http.MaxBytesHandler(mcpMux, 2<<20), ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 200 * time.Second, IdleTimeout: 120 * time.Second},
		{Addr: env("SPAREKEY_ADMIN_ADDR", ":8081"), Handler: adm.Handler(), ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout: 30 * time.Second, WriteTimeout: 120 * time.Second, IdleTimeout: 120 * time.Second},
	}
	for i, s := range servers {
		name := []string{"mcp", "admin"}[i]
		go func() {
			log.Printf("%s listening on %s", name, s.Addr)
			if name == "admin" {
				if h, _, _ := net.SplitHostPort(s.Addr); h == "" || h == "0.0.0.0" || h == "::" {
					log.Printf("note: the admin UI speaks plain HTTP on every interface; reach it through HTTPS (a reverse proxy) or bind it to localhost with SPAREKEY_ADMIN_ADDR=127.0.0.1:8081")
				}
			}
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Fatal(err)
			}
		}()
	}
	log.Printf("sparekey ready (master key id %s)", kek.ID)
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
