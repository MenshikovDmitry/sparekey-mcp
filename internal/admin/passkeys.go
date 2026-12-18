package admin

// Passkeys confirm the steps that let an agent do more: approving a call,
// allowing a path, changing rules or access, switching a service on. Once a
// user has added one, a signed-in browser alone is not enough for those; the
// request must carry a fresh WebAuthn assertion bound to that very request.
// This stops a browser agent (or anyone else driving the signed-in page)
// from approving its own calls, since it can't touch the user's device.
//
// No CBOR library: registration uses the browser's getPublicKey() (SPKI),
// getPublicKeyAlgorithm() and getAuthenticatorData(), and attestation is
// "none", so nothing else needs decoding.

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/store"
)

// PasskeyHeader carries the assertion on a confirmed request.
const PasskeyHeader = "X-Sparekey-Passkey"

const (
	challengeTTL  = 2 * time.Minute
	maxChallenges = 1000

	algES256 = -7
	algEdDSA = -8
	algRS256 = -257

	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
)

var b64u = base64.RawURLEncoding

type pkChallenge struct {
	owner  string
	action string // "METHOD /api/path", or "register"
	exp    time.Time
}

// newChallenge stores a single-use challenge for owner and action.
func (s *Server) newChallenge(owner, action string) string {
	c := rnd()
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pkChal == nil {
		s.pkChal = map[string]pkChallenge{}
	}
	for k, x := range s.pkChal {
		if now.After(x.exp) {
			delete(s.pkChal, k)
		}
	}
	if len(s.pkChal) >= maxChallenges { // drop one: challenges are cheap to ask again
		for k := range s.pkChal {
			delete(s.pkChal, k)
			break
		}
	}
	s.pkChal[c] = pkChallenge{owner: owner, action: action, exp: now.Add(challengeTTL)}
	return c
}

// takeChallenge removes c and says whether it was owner's for action and fresh.
func (s *Server) takeChallenge(c, owner, action string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	x, ok := s.pkChal[c]
	if !ok {
		return false
	}
	delete(s.pkChal, c)
	return x.owner == owner && x.action == action && time.Now().Before(x.exp)
}

// origin is where the admin UI is served, which is what the browser puts in
// clientData; the relying party id is its host name.
func (s *Server) origin(r *http.Request) (origin, rpID string) {
	if u, err := url.Parse(s.PublicURL); err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") {
		return u.Scheme + "://" + u.Host, u.Hostname()
	}
	scheme := "http"
	if s.secure(r) {
		scheme = "https"
	}
	host := r.Host
	h := host
	if i := strings.LastIndex(h, ":"); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	return scheme + "://" + host, strings.Trim(h, "[]")
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// checkClient parses clientDataJSON and checks its type, origin and
// challenge (via take, which also consumes it).
func (s *Server) checkClient(r *http.Request, raw []byte, typ string, take func(string) bool) error {
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return errors.New("the passkey response is malformed")
	}
	// Take the challenge first, so a failed try uses it up.
	if !take(cd.Challenge) {
		return errors.New("the passkey challenge is unknown or expired; try again")
	}
	want, _ := s.origin(r)
	if cd.Type != typ || cd.CrossOrigin || cd.Origin != want {
		return errors.New("the passkey response is for another site or step")
	}
	return nil
}

// checkAuthData checks the relying party hash and flags, and returns the
// signature counter.
func (s *Server) checkAuthData(r *http.Request, ad []byte, need byte) (uint32, error) {
	if len(ad) < 37 {
		return 0, errors.New("the passkey response is malformed")
	}
	_, rpID := s.origin(r)
	h := sha256.Sum256([]byte(rpID))
	if subtle.ConstantTimeCompare(ad[:32], h[:]) != 1 {
		return 0, errors.New("the passkey is for another site")
	}
	if ad[32]&need != need {
		return 0, errors.New("the passkey didn't verify you (touch or unlock your device)")
	}
	return binary.BigEndian.Uint32(ad[33:37]), nil
}

func parseKey(spki []byte, alg int) (crypto.PublicKey, error) {
	pub, err := x509.ParsePKIXPublicKey(spki)
	if err != nil {
		return nil, errors.New("the browser sent a public key sparekey can't read")
	}
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		if alg == algES256 && k.Curve == elliptic.P256() {
			return k, nil
		}
	case ed25519.PublicKey:
		if alg == algEdDSA {
			return k, nil
		}
	case *rsa.PublicKey:
		if alg == algRS256 && k.N.BitLen() >= 2048 {
			return k, nil
		}
	}
	return nil, errors.New("this passkey's algorithm isn't supported (use ES256, EdDSA or RS256)")
}

func verifySig(pub crypto.PublicKey, data, sig []byte) bool {
	d := sha256.Sum256(data)
	switch k := pub.(type) {
	case *ecdsa.PublicKey:
		return ecdsa.VerifyASN1(k, d[:], sig)
	case ed25519.PublicKey:
		return ed25519.Verify(k, data, sig)
	case *rsa.PublicKey:
		return rsa.VerifyPKCS1v15(k, crypto.SHA256, d[:], sig) == nil
	}
	return false
}

type assertion struct {
	ID         string `json:"id"`
	ClientData string `json:"client_data"`
	AuthData   string `json:"auth_data"`
	Sig        string `json:"sig"`
}

// errPasskey is answered with "passkey": true, so the UI asks for one and
// sends the request again.
type errPasskey struct{ msg string }

func (e errPasskey) Error() string { return e.msg }

// confirm checks that r carries a valid assertion for this exact request,
// when its user has passkeys. Users without passkeys pass.
func (s *Server) confirm(r *http.Request) error {
	owner := s.owner(r)
	if !s.E.S.HasPasskeys(owner) {
		return nil
	}
	hv := r.Header.Get(PasskeyHeader)
	if hv == "" {
		return errPasskey{"confirm with your passkey"}
	}
	raw, err := b64u.DecodeString(hv)
	var a assertion
	if err != nil || len(raw) > 16<<10 || json.Unmarshal(raw, &a) != nil {
		return errPasskey{"the passkey response is malformed"}
	}
	cdj, err1 := b64u.DecodeString(a.ClientData)
	ad, err2 := b64u.DecodeString(a.AuthData)
	sig, err3 := b64u.DecodeString(a.Sig)
	if err1 != nil || err2 != nil || err3 != nil {
		return errPasskey{"the passkey response is malformed"}
	}
	pk, err := s.E.S.PasskeyByCred(owner, a.ID)
	if err != nil || pk == nil {
		return errPasskey{"that passkey isn't one of yours here"}
	}
	action := r.Method + " " + r.URL.Path
	if err := s.checkClient(r, cdj, "webauthn.get", func(c string) bool { return s.takeChallenge(c, owner, action) }); err != nil {
		return errPasskey{err.Error()}
	}
	count, err := s.checkAuthData(r, ad, flagUP|flagUV)
	if err != nil {
		return errPasskey{err.Error()}
	}
	pub, err := parseKey(pk.PublicKey, pk.Alg)
	if err != nil {
		return errPasskey{err.Error()}
	}
	h := sha256.Sum256(cdj)
	if !verifySig(pub, append(append([]byte{}, ad...), h[:]...), sig) {
		return errPasskey{"the passkey signature doesn't match"}
	}
	// A counter that doesn't move forward means a cloned authenticator.
	// Synced passkeys always send 0.
	if (count != 0 || pk.SignCount != 0) && count <= pk.SignCount {
		return errPasskey{"this passkey's counter went backwards; remove it and add it again"}
	}
	s.E.S.UsePasskey(pk.ID, count)
	return nil
}

// confirmed wraps a handler that needs a passkey when the user has one.
func (s *Server) confirmed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.passOrFail(w, r) {
			return
		}
		h(w, r)
	}
}

// passOrFail runs confirm and answers the failure; it says whether to go on.
func (s *Server) passOrFail(w http.ResponseWriter, r *http.Request) bool {
	if err := s.confirm(r); err != nil {
		writeJSON(w, 403, map[string]any{"error": err.Error(), "passkey": true})
		return false
	}
	return true
}

var actionRe = regexp.MustCompile(`^(POST|PUT|DELETE) /api/[A-Za-z0-9_./-]{1,200}$`)

// passkeyChallenge hands out a challenge for one request the UI is about to send.
func (s *Server) passkeyChallenge(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Action string `json:"action"`
	}
	if err := readJSON(r, &in); err != nil || !actionRe.MatchString(in.Action) {
		fail(w, 400, errors.New(`send {"action": "METHOD /api/path"}`))
		return
	}
	pks, err := s.E.S.Passkeys(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	allow := make([]string, 0, len(pks))
	for _, p := range pks {
		allow = append(allow, p.CredID)
	}
	_, rpID := s.origin(r)
	writeJSON(w, 200, map[string]any{"challenge": s.newChallenge(s.owner(r), in.Action), "rp_id": rpID, "allow": allow})
}

func (s *Server) listPasskeys(w http.ResponseWriter, r *http.Request) {
	pks, err := s.E.S.Passkeys(s.owner(r))
	if err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, pks)
}

// registerBegin starts adding a passkey. With passkeys already there, the
// request itself must be confirmed with one, so an agent can't add its own.
func (s *Server) registerBegin(w http.ResponseWriter, r *http.Request) {
	u := s.me(r)
	pks, err := s.E.S.Passkeys(u.ID)
	if err != nil {
		fail(w, 500, err)
		return
	}
	if len(pks) >= store.MaxPasskeys {
		fail(w, 400, store.ErrTooManyPasskeys)
		return
	}
	exclude := make([]string, 0, len(pks))
	for _, p := range pks {
		exclude = append(exclude, p.CredID)
	}
	_, rpID := s.origin(r)
	writeJSON(w, 200, map[string]any{
		"challenge": s.newChallenge(u.ID, "register"), "rp_id": rpID, "rp_name": "sparekey",
		"user_id": b64u.EncodeToString([]byte(u.ID)), "user_name": u.Name, "exclude": exclude,
	})
}

func (s *Server) registerPasskey(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID         string `json:"id"`
		ClientData string `json:"client_data"`
		AuthData   string `json:"auth_data"`
		PublicKey  string `json:"public_key"`
		Alg        int    `json:"alg"`
		Name       string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	owner := s.owner(r)
	cid, err0 := b64u.DecodeString(in.ID)
	cdj, err1 := b64u.DecodeString(in.ClientData)
	ad, err2 := b64u.DecodeString(in.AuthData)
	spki, err3 := b64u.DecodeString(in.PublicKey)
	if err0 != nil || err1 != nil || err2 != nil || err3 != nil || len(cid) == 0 || len(cid) > 1023 {
		fail(w, 400, errors.New("the browser's passkey response is malformed (does it support passkeys?)"))
		return
	}
	if err := s.checkClient(r, cdj, "webauthn.create", func(c string) bool { return s.takeChallenge(c, owner, "register") }); err != nil {
		fail(w, 400, err)
		return
	}
	count, err := s.checkAuthData(r, ad, flagUP|flagUV|flagAT)
	if err != nil {
		fail(w, 400, err)
		return
	}
	// attested credential data: aaguid(16) | len(2) | credential id
	if len(ad) < 55 {
		fail(w, 400, errors.New("the passkey response is malformed"))
		return
	}
	n := int(binary.BigEndian.Uint16(ad[53:55]))
	if len(ad) < 55+n || !bytes.Equal(ad[55:55+n], cid) {
		fail(w, 400, errors.New("the passkey response doesn't match its credential"))
		return
	}
	if _, err := parseKey(spki, in.Alg); err != nil {
		fail(w, 400, err)
		return
	}
	name := strings.TrimSpace(in.Name)
	if rs := []rune(name); len(rs) > 60 {
		name = string(rs[:60])
	}
	if name == "" {
		name = "Passkey"
	}
	p := &store.Passkey{OwnerID: owner, CredID: in.ID, PublicKey: spki, Alg: in.Alg, SignCount: count, Name: name}
	if err := s.E.S.AddPasskey(p); err != nil {
		if errors.Is(err, store.ErrTooManyPasskeys) {
			fail(w, 400, err)
			return
		}
		fail(w, 400, errors.New("this passkey is already added"))
		return
	}
	log.Printf("admin: user %s added passkey %q", owner, name)
	if s.Push != nil {
		s.Push.Notify(owner, core.Note{Kind: "security", Title: "A passkey was added to sparekey", Body: name + ". If this wasn't you, check sparekey now.", Tag: "passkey", URL: "/#/approvals"})
	}
	writeJSON(w, 200, p)
}

func (s *Server) deletePasskey(w http.ResponseWriter, r *http.Request) {
	if err := s.E.S.DeletePasskey(s.owner(r), r.PathValue("id")); err != nil {
		fail(w, 404, err)
		return
	}
	log.Printf("admin: user %s removed passkey %s", s.owner(r), r.PathValue("id"))
	writeJSON(w, 200, map[string]bool{"ok": true})
}
