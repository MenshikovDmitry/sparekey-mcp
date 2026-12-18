package proxy

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"sparekey-mcp/internal/store"
)

// GitHub App installation tokens: sparekey signs a short JWT with the
// app's private key, swaps it at the base URL for an installation token
// (about an hour), keeps that in memory only and renews it like an OAuth2
// token. The JWT and private key only ever go to the base URL's origin.

// PublicFields are credential fields that identify rather than unlock:
// they are stored with the secrets but not redacted from answers.
var PublicFields = map[string]bool{"app_id": true, "installation_id": true}

var (
	appIDRe   = regexp.MustCompile(`^[A-Za-z0-9.]{1,64}$`) // numeric app ID or client ID (Iv1...)
	installRe = regexp.MustCompile(`^[0-9]{1,20}$`)
)

// ParseRSAKey reads a PEM private key (PKCS#1, as GitHub hands it out, or
// PKCS#8). A key pasted with its line breaks turned into spaces is mended.
func ParseRSAKey(s string) (*rsa.PrivateKey, error) {
	b, _ := pem.Decode([]byte(strings.TrimSpace(s)))
	if b == nil {
		b, _ = pem.Decode([]byte(mendPEM(s)))
	}
	if b == nil {
		return nil, errors.New("the private key is not a PEM key (-----BEGIN RSA PRIVATE KEY-----)")
	}
	if k, err := x509.ParsePKCS1PrivateKey(b.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
	if err != nil {
		return nil, errors.New("the private key could not be read")
	}
	rk, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the private key is not an RSA key")
	}
	return rk, nil
}

var pemRe = regexp.MustCompile(`-----BEGIN ([A-Z ]+)-----(.*?)-----END ([A-Z ]+)-----`)

func mendPEM(s string) string {
	m := pemRe.FindStringSubmatch(strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " "))
	if m == nil {
		return ""
	}
	body := strings.Join(strings.Fields(m[2]), "")
	var sb strings.Builder
	sb.WriteString("-----BEGIN " + m[1] + "-----\n")
	for i := 0; i < len(body); i += 64 {
		sb.WriteString(body[i:min(i+64, len(body))] + "\n")
	}
	sb.WriteString("-----END " + m[3] + "-----\n")
	return sb.String()
}

// appJWT signs the RS256 JWT GitHub wants: issued a minute ago for clock
// drift, valid for 9 minutes (the limit is 10).
func appJWT(appID string, key *rsa.PrivateKey, now time.Time) (string, error) {
	enc := base64.RawURLEncoding
	hdr := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"iat": now.Add(-time.Minute).Unix(), "exp": now.Add(9 * time.Minute).Unix(), "iss": appID})
	in := hdr + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return in + "." + enc.EncodeToString(sig), nil
}

func appErr(hint string, retry bool, detail string) *UpstreamError {
	return &UpstreamError{Kind: "token", Hint: "sparekey could not get a GitHub App installation token for this service: " + hint, Retryable: retry, Detail: detail}
}

// githubAppToken gets an installation token. Errors carry no secret and
// nothing GitHub wrote.
func (p *Proxy) githubAppToken(ctx context.Context, svc *store.Service, sec Secrets) (string, time.Duration, error) {
	appID, inst := strings.TrimSpace(sec["app_id"]), strings.TrimSpace(sec["installation_id"])
	if !appIDRe.MatchString(appID) || !installRe.MatchString(inst) {
		return "", 0, appErr("the app ID or installation ID is not valid. The user can fix them in the service's credential settings.", false, "")
	}
	key, err := ParseRSAKey(sec["private_key"])
	if err != nil {
		return "", 0, appErr(err.Error()+". The user can paste the .pem file GitHub gave them again.", false, "")
	}
	base, err := ValidateBaseURL(svc)
	if err != nil {
		return "", 0, appErr("the base URL is not valid.", false, err.Error())
	}
	jwt, err := appJWT(appID, key, time.Now())
	if err != nil {
		return "", 0, appErr("signing failed.", false, "")
	}
	u := strings.TrimRight(base.String(), "/") + "/app/installations/" + inst + "/access_tokens"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return "", 0, appErr("the token request could not be built.", false, "")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+jwt)
	req.Header.Set("User-Agent", "sparekey-mcp/0.1")
	c, err := p.client(svc)
	if err != nil {
		return "", 0, appErr("the service's TLS settings are not valid.", false, err.Error())
	}
	red := NewRedactor(svc, sec)
	resp, err := c.Do(req)
	if err != nil {
		ue := classify(err, c.Timeout, red)
		return "", 0, appErr("GitHub did not answer. "+ue.Hint, ue.Retryable, ue.Detail)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenBody+1))
	if err != nil || len(data) > maxTokenBody {
		return "", 0, appErr("GitHub's answer could not be read.", true, "")
	}
	detail := fmt.Sprintf("installation token endpoint HTTP %d", resp.StatusCode)
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return "", 0, appErr("GitHub refused the app's signed request (401). The user can check the app ID and the private key.", false, detail)
	case resp.StatusCode == http.StatusNotFound:
		return "", 0, appErr("GitHub found no such installation (404). The user can check the installation ID and that the app is installed. On GitHub Enterprise the base URL ends in /api/v3.", false, detail)
	case resp.StatusCode == http.StatusForbidden:
		return "", 0, appErr("GitHub refused (403): the installation may be suspended. The user can check the app's installation on GitHub.", false, detail)
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return "", 0, appErr(fmt.Sprintf("GitHub answered HTTP %d. Retry later.", resp.StatusCode), true, detail)
	case resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK:
		return "", 0, appErr(fmt.Sprintf("GitHub answered HTTP %d. The user can check the base URL and app settings.", resp.StatusCode), false, detail)
	}
	var out struct {
		Token     string `json:"token"`
		ExpiresAt string `json:"expires_at"`
	}
	if json.Unmarshal(data, &out) != nil || out.Token == "" || strings.ContainsAny(out.Token, "\r\n") || len(out.Token) > 16<<10 {
		return "", 0, appErr("GitHub's answer held no token.", false, "")
	}
	life := defaultTokenLife
	if t, err := time.Parse(time.RFC3339, out.ExpiresAt); err == nil {
		life = time.Until(t)
	}
	return out.Token, max(life, minTokenLife), nil
}

// ValidateAppID checks a GitHub App ID or client ID.
func ValidateAppID(s string) error {
	if !appIDRe.MatchString(strings.TrimSpace(s)) {
		return errors.New("app_id: the numeric App ID (or its client ID) from the app's settings page")
	}
	return nil
}

// ValidateInstallationID checks a GitHub App installation ID.
func ValidateInstallationID(s string) error {
	if _, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64); err != nil {
		return errors.New("installation_id: the number at the end of the installation's settings URL")
	}
	return nil
}
