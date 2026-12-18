package admin

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/sso/ssotest"
)

// authn is a software authenticator, standing in for the user's device.
type authn struct {
	key    *ecdsa.PrivateKey
	id     []byte
	count  uint32
	origin string
	rpID   string
}

func newAuthn(t *testing.T, origin, rpID string) *authn {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, 16)
	rand.Read(id)
	return &authn{key: k, id: id, origin: origin, rpID: rpID}
}

func (a *authn) authData(flags byte, attested bool) []byte {
	h := sha256.Sum256([]byte(a.rpID))
	ad := append(h[:], flags)
	ad = binary.BigEndian.AppendUint32(ad, a.count)
	if attested {
		ad = append(ad, make([]byte, 16)...) // aaguid
		ad = binary.BigEndian.AppendUint16(ad, uint16(len(a.id)))
		ad = append(ad, a.id...)
		ad = append(ad, 0xa0) // stands in for the COSE key, which sparekey doesn't read
	}
	return ad
}

func (a *authn) clientData(typ, challenge string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": a.origin})
	return b
}

// register answers a registration challenge.
func (a *authn) register(challenge, name string) string {
	spki, _ := x509.MarshalPKIXPublicKey(&a.key.PublicKey)
	b, _ := json.Marshal(map[string]any{
		"id": b64u.EncodeToString(a.id), "client_data": b64u.EncodeToString(a.clientData("webauthn.create", challenge)),
		"auth_data": b64u.EncodeToString(a.authData(flagUP|flagUV|flagAT, true)), "public_key": b64u.EncodeToString(spki),
		"alg": algES256, "name": name,
	})
	return string(b)
}

// assert signs a challenge and returns the header value.
func (a *authn) assert(challenge string, flags byte) string {
	a.count++
	cd := a.clientData("webauthn.get", challenge)
	ad := a.authData(flags, false)
	h := sha256.Sum256(cd)
	d := sha256.Sum256(append(append([]byte{}, ad...), h[:]...))
	sig, _ := ecdsa.SignASN1(rand.Reader, a.key, d[:])
	b, _ := json.Marshal(assertion{ID: b64u.EncodeToString(a.id), ClientData: b64u.EncodeToString(cd), AuthData: b64u.EncodeToString(ad), Sig: b64u.EncodeToString(sig)})
	return b64u.EncodeToString(b)
}

func (r *rig) doH(c *http.Client, method, path, body string, hdr map[string]string) (int, map[string]any) {
	req, _ := http.NewRequest(method, r.srv.URL+path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// confirmedDo asks for a challenge for method+path, signs it and sends the request.
func (r *rig) confirmedDo(c *http.Client, a *authn, method, path, body string) (int, map[string]any) {
	st, ch := r.do(c, "POST", "/api/passkeys/challenge", `{"action":"`+method+` `+path+`"}`)
	if st != 200 {
		r.t.Fatalf("challenge: %d %v", st, ch)
	}
	return r.doH(c, method, path, body, map[string]string{PasskeyHeader: a.assert(ch["challenge"].(string), flagUP|flagUV)})
}

func TestPasskeys(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Groups: []string{"users"}})
	origin, rpID := r.srv.URL, "127.0.0.1"

	_, svc := r.do(boss, "POST", "/api/services", `{"name":"api","base_url":"https://api.example.com","auth_type":"none"}`)
	sid := svc["id"].(string)
	rules := `[{"method":"DELETE","pattern":"/items/*","effect":"ask"}]`
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/rules", rules); st != 200 {
		t.Fatalf("rules without a passkey: %d", st)
	}

	// Add a passkey.
	st, begin := r.do(boss, "POST", "/api/passkeys/register/begin", `{}`)
	if st != 200 || begin["rp_id"] != rpID {
		t.Fatalf("begin: %d %v", st, begin)
	}
	dev := newAuthn(t, origin, rpID)
	ch := begin["challenge"].(string)
	// The wrong site, a reused challenge and a missing user check are refused.
	evil := newAuthn(t, "https://evil.example", rpID)
	if st, out := r.do(boss, "POST", "/api/passkeys/register", evil.register(ch, "x")); st != 400 {
		t.Fatalf("other origin registered: %d %v", st, out)
	}
	if st, _ := r.do(boss, "POST", "/api/passkeys/register", dev.register(ch, "x")); st != 400 {
		t.Fatalf("challenge reused after a failed try: %d", st)
	}
	_, begin = r.do(boss, "POST", "/api/passkeys/register/begin", `{}`)
	if st, out := r.do(boss, "POST", "/api/passkeys/register", dev.register(begin["challenge"].(string), "Phone")); st != 200 || out["name"] != "Phone" {
		t.Fatalf("register: %d %v", st, out)
	}
	if st, _ := r.do(boss, "POST", "/api/passkeys/register", dev.register(begin["challenge"].(string), "again")); st != 400 {
		t.Fatalf("challenge reused: %d", st)
	}

	// Now widening access needs the passkey; narrowing doesn't.
	if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/rules", rules); st != 403 || out["passkey"] != true {
		t.Fatalf("rules without assertion: %d %v", st, out)
	}
	if st, out := r.confirmedDo(boss, dev, "PUT", "/api/services/"+sid+"/rules", rules); st != 200 {
		t.Fatalf("confirmed rules: %d %v", st, out)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/off", `{"off":true}`); st != 200 {
		t.Fatalf("switch off: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/off", `{"off":false}`); st != 403 {
		t.Fatalf("switched on without passkey: %d", st)
	}
	if st, _ := r.confirmedDo(boss, dev, "PUT", "/api/services/"+sid+"/off", `{"off":false}`); st != 200 {
		t.Fatalf("confirmed switch on: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/keys", `{"name":"k"}`); st != 403 {
		t.Fatalf("key without passkey: %d", st)
	}
	_, k := r.confirmedDo(boss, dev, "POST", "/api/keys", `{"name":"k"}`)
	kid := k["id"].(string)

	// A challenge is bound to its request, single use, and to its user.
	_, c1 := r.do(boss, "POST", "/api/passkeys/challenge", `{"action":"POST /api/keys"}`)
	hv := dev.assert(c1["challenge"].(string), flagUP|flagUV)
	if st, _ := r.doH(boss, "PUT", "/api/services/"+sid+"/rules", rules, map[string]string{PasskeyHeader: hv}); st != 403 {
		t.Fatalf("assertion for another request accepted: %d", st)
	}
	_, c2 := r.do(boss, "POST", "/api/passkeys/challenge", `{"action":"PUT /api/services/`+sid+`/rules"}`)
	hv = dev.assert(c2["challenge"].(string), flagUP|flagUV)
	if st, _ := r.doH(boss, "PUT", "/api/services/"+sid+"/rules", rules, map[string]string{PasskeyHeader: hv}); st != 200 {
		t.Fatal("good assertion refused")
	}
	if st, _ := r.doH(boss, "PUT", "/api/services/"+sid+"/rules", rules, map[string]string{PasskeyHeader: hv}); st != 403 {
		t.Fatal("assertion replayed")
	}
	_, c3 := r.do(boss, "POST", "/api/passkeys/challenge", `{"action":"PUT /api/services/`+sid+`/rules"}`)
	if st, _ := r.doH(boss, "PUT", "/api/services/"+sid+"/rules", rules, map[string]string{PasskeyHeader: dev.assert(c3["challenge"].(string), flagUP)}); st != 403 {
		t.Fatal("assertion without user verification accepted")
	}
	// The counter must move forward.
	_, c4 := r.do(boss, "POST", "/api/passkeys/challenge", `{"action":"PUT /api/services/`+sid+`/rules"}`)
	dev.count = 0
	if st, _ := r.doH(boss, "PUT", "/api/services/"+sid+"/rules", rules, map[string]string{PasskeyHeader: dev.assert(c4["challenge"].(string), flagUP|flagUV)}); st != 403 {
		t.Fatal("counter going backwards accepted")
	}
	dev.count = 100
	// A forged signature fails.
	_, c5 := r.do(boss, "POST", "/api/passkeys/challenge", `{"action":"PUT /api/services/`+sid+`/rules"}`)
	other := newAuthn(t, origin, rpID)
	other.id = dev.id
	if st, _ := r.doH(boss, "PUT", "/api/services/"+sid+"/rules", rules, map[string]string{PasskeyHeader: other.assert(c5["challenge"].(string), flagUP|flagUV)}); st != 403 {
		t.Fatal("wrong key accepted")
	}

	// Approving a held call needs the passkey; denying doesn't.
	kk, _ := r.s.E.S.AgentKey(kid)
	ctx := core.WithKey(core.WithOwner(context.Background(), kk.OwnerID), kid)
	if st, _ := r.confirmedDo(boss, dev, "PUT", "/api/keys/"+kid+"/services", `{"all":false,"services":["`+sid+`"]}`); st != 200 {
		t.Fatalf("grant key: %d", st)
	}
	seen := map[string]bool{}
	hold := func() string {
		r.s.E.Call(ctx, "agent", core.CallInput{Service: "api", Method: "DELETE", Path: "/items/" + string(rune('1'+len(seen)))})
		_, l := r.do(boss, "GET", "/api/approvals", "")
		for _, x := range l["approvals"].([]any) {
			if id := x.(map[string]any)["id"].(string); !seen[id] {
				seen[id] = true
				return id
			}
		}
		t.Fatal("no new approval")
		return ""
	}
	id := hold()
	if st, _ := r.do(boss, "POST", "/api/approvals/"+id+"/approve", `{}`); st != 403 {
		t.Fatalf("approved without passkey: %d", st)
	}
	if st, _ := r.confirmedDo(boss, dev, "POST", "/api/approvals/"+id+"/approve", `{}`); st != 200 {
		t.Fatalf("confirmed approve: %d", st)
	}
	id = hold()
	if st, _ := r.do(boss, "POST", "/api/approvals/"+id+"/deny", `{}`); st != 200 {
		t.Fatalf("deny: %d", st)
	}

	// Another passkey can only be added with one already there.
	if st, _ := r.do(boss, "POST", "/api/passkeys/register/begin", `{}`); st != 403 {
		t.Fatalf("second passkey without the first: %d", st)
	}
	// Another user's passkey doesn't count, and isn't theirs to use.
	if st, _ := r.do(friend, "POST", "/api/keys", `{"name":"f"}`); st != 200 {
		t.Fatalf("friend without passkeys blocked: %d", st)
	}
	list := r.doList(boss, "/api/passkeys")
	if len(list) != 1 {
		t.Fatalf("passkeys %v", list)
	}
	pid := list[0]["id"].(string)
	if st, _ := r.do(friend, "DELETE", "/api/passkeys/"+pid, ""); st != 404 {
		t.Fatalf("friend deleted boss's passkey: %d", st)
	}
	if st, _ := r.do(boss, "DELETE", "/api/passkeys/"+pid, ""); st != 403 {
		t.Fatalf("deleted without passkey: %d", st)
	}
	if st, _ := r.confirmedDo(boss, dev, "DELETE", "/api/passkeys/"+pid, ""); st != 200 {
		t.Fatalf("confirmed delete: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/rules", rules); st != 200 {
		t.Fatalf("rules after removing the passkey: %d", st)
	}

	// Recovery from the command line.
	_, begin = r.do(boss, "POST", "/api/passkeys/register/begin", `{}`)
	dev2 := newAuthn(t, origin, rpID)
	r.do(boss, "POST", "/api/passkeys/register", dev2.register(begin["challenge"].(string), "Laptop"))
	if n, err := r.s.E.S.ResetPasskeys(kk.OwnerID); err != nil || n != 1 {
		t.Fatalf("reset: %d %v", n, err)
	}
}

func TestPasskeyChallengeAction(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	for _, a := range []string{"", "GET /api/keys", "POST /etc/passwd", "POST /api/x y", "POST /api/" + strings.Repeat("a", 300)} {
		if st, _ := r.do(boss, "POST", "/api/passkeys/challenge", `{"action":"`+a+`"}`); st != 400 {
			t.Fatalf("action %q accepted: %d", a, st)
		}
	}
}

func (r *rig) doList(c *http.Client, path string) []map[string]any {
	resp, err := c.Get(r.srv.URL + path)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out []map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return out
}
