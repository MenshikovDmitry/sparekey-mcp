package main

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"time"

	"sparekey-mcp/internal/clientip"
)

// transportNote is the startup line about how a listener's traffic travels.
// Plain HTTP is normal on the hop from a reverse proxy inside one Docker
// network or cluster, so it is allowed, but the log says plainly what
// crosses that hop and who could read it.
func transportNote(name, addr string, tlsOn bool, proxies clientip.Trusted) string {
	if tlsOn {
		return ""
	}
	h, _, err := net.SplitHostPort(addr)
	if err == nil && loopback(h) {
		return ""
	}
	what := map[string]string{"mcp": "agent keys and OAuth tokens", "admin": "the admin password and session cookies"}[name]
	if len(proxies) == 0 {
		return fmt.Sprintf("WARNING: %s listens on %s over plain HTTP, and %s cross it unencrypted. "+
			"That is fine only for internal traffic in a trusted network: a reverse proxy with HTTPS in front, in the same Docker network or cluster. "+
			"Anything that can capture traffic there (a privileged or host-network container, a compromised node) could read them. "+
			"Set SPAREKEY_TRUSTED_PROXIES to the proxy's address so sparekey sees real client addresses, "+
			"or SPAREKEY_TLS_CERT_FILE and SPAREKEY_TLS_KEY_FILE to encrypt this hop too.", name, addr, what)
	}
	return fmt.Sprintf("note: %s listens on %s over plain HTTP for the proxy hop; %s cross it unencrypted. "+
		"Keep that hop on a private Docker network or cluster, or set SPAREKEY_TLS_CERT_FILE and SPAREKEY_TLS_KEY_FILE to encrypt it.", name, addr, what)
}

// tlsConfig serves the certificate in certFile and keyFile, reloading it
// when the files change (cert-manager and acme clients replace them in place).
func tlsConfig(certFile, keyFile string) (*tls.Config, error) {
	if certFile == "" && keyFile == "" {
		return nil, nil
	}
	if certFile == "" || keyFile == "" {
		return nil, errors.New("set both SPAREKEY_TLS_CERT_FILE and SPAREKEY_TLS_KEY_FILE, or neither")
	}
	r := &certReloader{cert: certFile, key: keyFile}
	if err := r.load(); err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: r.get}, nil
}

type certReloader struct {
	cert, key string
	mu        sync.Mutex
	cur       *tls.Certificate
	mod       time.Time
	checked   time.Time
}

func (r *certReloader) load() error {
	st, err := os.Stat(r.cert)
	if err != nil {
		return fmt.Errorf("TLS certificate: %w", err)
	}
	c, err := tls.LoadX509KeyPair(r.cert, r.key)
	if err != nil {
		return fmt.Errorf("TLS certificate: %w", err)
	}
	r.cur, r.mod = &c, st.ModTime()
	return nil
}

func (r *certReloader) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.checked) > 10*time.Second {
		r.checked = time.Now()
		if st, err := os.Stat(r.cert); err == nil && !st.ModTime().Equal(r.mod) {
			r.load() // on failure (pair half written) the old one keeps serving
		}
	}
	return r.cur, nil
}
