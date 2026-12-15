// Package seal implements envelope encryption for stored secrets.
//
// KEK (key-encryption key): 32 random bytes supplied from outside the data
// volume (a mounted secret file, or env as a fallback). Never stored.
// DEK (data-encryption key): 32 random bytes, stored in the DB wrapped by the KEK.
// Values: "v1.<dekID>.<b64url(nonce||ciphertext||tag)>", AES-256-GCM, with AAD
// that binds the value to its owner, table, row and column, so a ciphertext
// copied to another row fails to open.
package seal

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

var b64 = base64.RawURLEncoding

// KEK is the key-encryption key.
type KEK struct {
	key []byte
	ID  string // first 8 hex chars of sha256(key)
}

func ParseKEK(raw []byte) (*KEK, error) {
	s := strings.TrimSpace(string(raw))
	var k []byte
	var err error
	switch {
	case len(s) == 64:
		k, err = hex.DecodeString(s)
	default:
		k, err = base64.StdEncoding.DecodeString(s)
		if err != nil {
			k, err = base64.RawURLEncoding.DecodeString(s)
		}
	}
	if err != nil || len(k) != 32 {
		return nil, errors.New("master key must be 32 bytes, hex or base64 encoded")
	}
	sum := sha256.Sum256(k)
	return &KEK{key: k, ID: hex.EncodeToString(sum[:4])}, nil
}

func gcm(key []byte) cipher.AEAD {
	b, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	a, err := cipher.NewGCM(b)
	if err != nil {
		panic(err)
	}
	return a
}

func sealRaw(key, plain, aad []byte) []byte {
	a := gcm(key)
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	return a.Seal(nonce, nonce, plain, aad)
}

func openRaw(key, blob, aad []byte) ([]byte, error) {
	a := gcm(key)
	if len(blob) < a.NonceSize()+a.Overhead() {
		return nil, errors.New("ciphertext too short")
	}
	return a.Open(nil, blob[:a.NonceSize()], blob[a.NonceSize():], aad)
}

func dekWrapAAD(kekID, dekID string) []byte {
	return []byte("sparekey:dekwrap:v1|kek=" + kekID + "|dek=" + dekID)
}

// NewDEK creates a random DEK and returns it wrapped by the KEK.
func (k *KEK) NewDEK(dekID string) (wrapped string, dek []byte) {
	dek = make([]byte, 32)
	rand.Read(dek)
	return b64.EncodeToString(sealRaw(k.key, dek, dekWrapAAD(k.ID, dekID))), dek
}

// UnwrapDEK opens a wrapped DEK. Fails if the KEK is wrong.
func (k *KEK) UnwrapDEK(dekID, wrapped string) ([]byte, error) {
	blob, err := b64.DecodeString(wrapped)
	if err != nil {
		return nil, err
	}
	dek, err := openRaw(k.key, blob, dekWrapAAD(k.ID, dekID))
	if err != nil {
		return nil, errors.New("cannot unwrap data key: wrong master key?")
	}
	return dek, nil
}

// Ctx identifies where a value lives; it becomes the AAD.
type Ctx struct{ Owner, Table, Row, Col string }

func (c Ctx) aad(dekID string) []byte {
	return []byte(fmt.Sprintf("sparekey:v1|dek=%s|owner=%s|table=%s|row=%s|col=%s", dekID, c.Owner, c.Table, c.Row, c.Col))
}

// Box seals and opens values with one DEK.
type Box struct {
	dekID string
	dek   []byte
}

func NewBox(dekID string, dek []byte) *Box { return &Box{dekID: dekID, dek: dek} }

func (b *Box) Seal(c Ctx, plain []byte) string {
	return "v1." + b.dekID + "." + b64.EncodeToString(sealRaw(b.dek, plain, c.aad(b.dekID)))
}

func (b *Box) Open(c Ctx, v string) ([]byte, error) {
	parts := strings.SplitN(v, ".", 3)
	if len(parts) != 3 || parts[0] != "v1" {
		return nil, errors.New("unknown ciphertext format")
	}
	if parts[1] != b.dekID {
		return nil, fmt.Errorf("ciphertext uses unknown data key %q", parts[1])
	}
	blob, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, err
	}
	p, err := openRaw(b.dek, blob, c.aad(b.dekID))
	if err != nil {
		return nil, errors.New("cannot decrypt value (tampered or moved?)")
	}
	return p, nil
}

// ---- Browser transport encryption (ECDH P-256 + HKDF-SHA256 + AES-256-GCM) ----
//
// The server key pair is derived from the KEK, so it survives restarts and is
// never stored. The browser makes a one-time key pair per submission, derives
// the same AES key and seals the secret, so the plaintext is never in the HTTP
// request body. This stops passive capture (ingress/proxy body logs, HAR
// files). It does not stop anyone who can change the JS served to the browser,
// XSS, extensions, or a compromised server.

// TransportKey returns the server ECDH private key derived from the KEK.
func (k *KEK) TransportKey() *ecdh.PrivateKey {
	for i := byte(0); ; i++ {
		seed, _ := hkdf.Key(sha256.New, k.key, []byte{i}, "sparekey:transport:p256:v1", 32)
		if pk, err := ecdh.P256().NewPrivateKey(seed); err == nil {
			return pk
		}
	}
}

// TransportEnvelope is what the browser posts instead of a plaintext secret.
type TransportEnvelope struct {
	EPK   string `json:"epk"`   // b64url uncompressed client public key
	Nonce string `json:"nonce"` // b64url 12 bytes
	CT    string `json:"ct"`    // b64url ciphertext||tag
}

// OpenTransport decrypts a browser envelope. purpose binds it to e.g. "credential:<field>".
func OpenTransport(priv *ecdh.PrivateKey, env TransportEnvelope, purpose string) ([]byte, error) {
	epk, err := b64.DecodeString(env.EPK)
	if err != nil {
		return nil, err
	}
	pub, err := ecdh.P256().NewPublicKey(epk)
	if err != nil {
		return nil, err
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, err
	}
	info := "sparekey:transport:v1|" + purpose
	key, err := hkdf.Key(sha256.New, shared, epk, info, 32)
	if err != nil {
		return nil, err
	}
	nonce, err := b64.DecodeString(env.Nonce)
	if err != nil || len(nonce) != 12 {
		return nil, errors.New("bad nonce")
	}
	ct, err := b64.DecodeString(env.CT)
	if err != nil {
		return nil, err
	}
	a := gcm(key)
	p, err := a.Open(nil, nonce, ct, []byte(info))
	if err != nil {
		return nil, errors.New("cannot decrypt submitted secret")
	}
	return p, nil
}

// SealTransport is the client side, used by tests and the CLI.
func SealTransport(serverPub *ecdh.PublicKey, plain []byte, purpose string) TransportEnvelope {
	eph, _ := ecdh.P256().GenerateKey(rand.Reader)
	shared, _ := eph.ECDH(serverPub)
	epk := eph.PublicKey().Bytes()
	info := "sparekey:transport:v1|" + purpose
	key, _ := hkdf.Key(sha256.New, shared, epk, info, 32)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	ct := gcm(key).Seal(nil, nonce, plain, []byte(info))
	return TransportEnvelope{EPK: b64.EncodeToString(epk), Nonce: b64.EncodeToString(nonce), CT: b64.EncodeToString(ct)}
}
