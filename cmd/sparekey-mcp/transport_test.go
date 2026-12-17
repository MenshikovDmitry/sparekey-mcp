package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sparekey-mcp/internal/clientip"
)

func TestTransportNote(t *testing.T) {
	px, _ := clientip.Parse("10.0.0.0/8")
	for _, c := range []struct {
		addr    string
		tls     bool
		proxies clientip.Trusted
		want    string // "" none, else a prefix
	}{
		{":8080", false, nil, "WARNING"},
		{"0.0.0.0:8081", false, nil, "WARNING"},
		{"10.1.2.3:8080", false, px, "note"},
		{":8080", true, nil, ""},
		{"127.0.0.1:8081", false, nil, ""},
		{"[::1]:8081", false, nil, ""},
		{"localhost:8081", false, nil, ""},
	} {
		got := transportNote("admin", c.addr, c.tls, c.proxies)
		if (c.want == "") != (got == "") || !strings.HasPrefix(got, c.want) {
			t.Errorf("%s tls=%v proxies=%d: %q", c.addr, c.tls, len(c.proxies), got)
		}
		if got != "" && !strings.Contains(got, "unencrypted") {
			t.Errorf("note doesn't say what crosses in clear: %q", got)
		}
	}
}

func writeCert(t *testing.T, dir, cn string) (string, string) {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{cn}}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(k)
	cf, kf := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	os.WriteFile(cf, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	os.WriteFile(kf, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb}), 0o600)
	return cf, kf
}

func TestTLSConfig(t *testing.T) {
	if c, err := tlsConfig("", ""); c != nil || err != nil {
		t.Fatal("TLS on without files")
	}
	if _, err := tlsConfig("a", ""); err == nil {
		t.Fatal("half a pair accepted")
	}
	dir := t.TempDir()
	cf, kf := writeCert(t, dir, "one.example")
	c, err := tlsConfig(cf, kf)
	if err != nil || c.GetCertificate == nil {
		t.Fatal(err)
	}
	r := &certReloader{cert: cf, key: kf}
	if err := r.load(); err != nil {
		t.Fatal(err)
	}
	name := func() string {
		crt, _ := r.get(&tls.ClientHelloInfo{})
		x, _ := x509.ParseCertificate(crt.Certificate[0])
		return x.Subject.CommonName
	}
	if name() != "one.example" {
		t.Fatal(name())
	}
	// A renewed certificate is picked up without a restart, after the
	// check interval.
	writeCert(t, dir, "two.example")
	later := time.Now().Add(time.Minute)
	os.Chtimes(cf, later, later)
	if name() != "one.example" {
		t.Fatal("reloaded before the check interval")
	}
	r.checked = time.Time{}
	if name() != "two.example" {
		t.Fatalf("not reloaded: %s", name())
	}
	// A half-written pair keeps the old certificate serving.
	os.WriteFile(kf, []byte("garbage"), 0o600)
	os.Chtimes(cf, later.Add(time.Minute), later.Add(time.Minute))
	r.checked = time.Time{}
	if name() != "two.example" {
		t.Fatal("lost the certificate on a bad reload")
	}
}
