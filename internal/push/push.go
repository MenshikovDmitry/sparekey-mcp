// Package push sends Web Push notifications (RFC 8030) to the admin UI's
// service worker, with the payload encrypted for the browser (RFC 8291) and
// the sender identified by a VAPID key (RFC 8292). Standard library only.
//
// The browser's own push service (Google's for Chrome, Mozilla's for
// Firefox, Apple's for Safari) carries the message. It sees where the
// message goes and its size, not what it says.
package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var b64 = base64.RawURLEncoding

// Decode reads base64url, with or without padding (browsers send either).
func Decode(s string) ([]byte, error) {
	return b64.DecodeString(strings.TrimRight(s, "="))
}

// VAPID is the server's identity toward push services.
type VAPID struct {
	Key     *ecdsa.PrivateKey
	Subject string // mailto: or https: contact, sent to the push service
}

// NewKey makes a VAPID key.
func NewKey() (*ecdsa.PrivateKey, error) {
	return ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
}

// MarshalKey and ParseKey store a VAPID key as PKCS#8 DER.
func MarshalKey(k *ecdsa.PrivateKey) ([]byte, error) { return x509.MarshalPKCS8PrivateKey(k) }

func ParseKey(der []byte) (*ecdsa.PrivateKey, error) {
	k, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	ek, ok := k.(*ecdsa.PrivateKey)
	if !ok || ek.Curve != elliptic.P256() {
		return nil, errors.New("not a P-256 key")
	}
	return ek, nil
}

// PublicKey is the application server key the browser subscribes with:
// the uncompressed P-256 point, base64url.
func (v *VAPID) PublicKey() string {
	pk, _ := v.Key.PublicKey.ECDH()
	return b64.EncodeToString(pk.Bytes())
}

// authHeader is the VAPID Authorization header for an endpoint.
func (v *VAPID) authHeader(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": now.Add(12 * time.Hour).Unix(), "sub": v.Subject})
	signing := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	h := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, v.Key, h[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + v.PublicKey(), nil
}

// verifyJWT checks an ES256 JWT against a public key (tests use it).
func verifyJWT(tok string, pub *ecdsa.PublicKey) bool {
	i := strings.LastIndexByte(tok, '.')
	if i < 0 {
		return false
	}
	sig, err := b64.DecodeString(tok[i+1:])
	if err != nil || len(sig) != 64 {
		return false
	}
	h := sha256.Sum256([]byte(tok[:i]))
	return ecdsa.Verify(pub, h[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:]))
}

func hmacSHA(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

const recordSize = 4096

// Encrypt encrypts plain for a browser's subscription keys (aes128gcm).
func Encrypt(p256dh, authSecret, plain []byte) ([]byte, error) {
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return encrypt(p256dh, authSecret, plain, as, salt)
}

func encrypt(p256dh, authSecret, plain []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(authSecret) != 16 {
		return nil, errors.New("auth secret must be 16 bytes")
	}
	if len(plain) > recordSize-16-1-86 {
		return nil, errors.New("message too long")
	}
	ua, err := ecdh.P256().NewPublicKey(p256dh)
	if err != nil {
		return nil, fmt.Errorf("browser key: %w", err)
	}
	secret, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	// RFC 8291 section 3.4: HKDF with the auth secret, then RFC 8188 keys.
	prkKey := hmacSHA(authSecret, secret)
	ikm := hmacSHA(prkKey, []byte("WebPush: info\x00"), p256dh, asPub, []byte{1})
	prk := hmacSHA(salt, ikm)
	cek := hmacSHA(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := hmacSHA(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]
	blk, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	var hdr bytes.Buffer
	hdr.Write(salt)
	binary.Write(&hdr, binary.BigEndian, uint32(recordSize))
	hdr.WriteByte(byte(len(asPub)))
	hdr.Write(asPub)
	padded := append(append([]byte{}, plain...), 2) // last record
	return gcm.Seal(hdr.Bytes(), nonce, padded, nil), nil
}

// Sub is a browser's subscription.
type Sub struct {
	Endpoint string
	P256dh   []byte
	Auth     []byte
}

// ErrGone means the browser unsubscribed: forget the subscription.
var ErrGone = errors.New("subscription is gone")

// Send delivers one message. topic (optional) lets a newer message replace
// an older undelivered one; ttl is how long the push service keeps it.
func (v *VAPID) Send(ctx context.Context, c *http.Client, s Sub, msg []byte, topic string, ttl time.Duration) error {
	if err := CheckEndpoint(s.Endpoint); err != nil {
		return err
	}
	body, err := Encrypt(s.P256dh, s.Auth, msg)
	if err != nil {
		return err
	}
	auth, err := v.authHeader(s.Endpoint, time.Now())
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(int(ttl.Seconds())))
	req.Header.Set("Urgency", "high")
	if topic != "" {
		t := sha256.Sum256([]byte(topic))
		req.Header.Set("Topic", b64.EncodeToString(t[:])[:32])
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	switch {
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		return ErrGone
	case resp.StatusCode >= 300:
		return fmt.Errorf("push service answered %d", resp.StatusCode)
	}
	return nil
}

// pushHosts are the push services of the major browsers. sparekey sends
// only to these, so a subscription can't point it at any other server.
var pushHosts = []string{"fcm.googleapis.com", "android.googleapis.com", "push.services.mozilla.com", "notify.windows.com", "push.apple.com"}

// CheckEndpoint accepts only https URLs on a known push service.
func CheckEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || len(endpoint) > 1000 {
		return errors.New("not a push service address")
	}
	h := strings.ToLower(u.Hostname())
	for _, p := range pushHosts {
		if h == p || strings.HasSuffix(h, "."+p) {
			return nil
		}
	}
	return fmt.Errorf("%s is not a known browser push service", h)
}
