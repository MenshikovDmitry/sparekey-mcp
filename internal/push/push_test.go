package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

func dec(t *testing.T, s string) []byte {
	b, err := Decode(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// RFC 8291 Appendix A.
func TestEncryptRFCVector(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(dec(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := encrypt(dec(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		dec(t, "BTBZMqHH6r4Tts7J_aSIgg"), []byte("When I grow up, I want to be a watermelon"), as, dec(t, "DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	want := "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if b64.EncodeToString(got) != want {
		t.Fatalf("got %s", b64.EncodeToString(got))
	}
}

// decrypt is the browser's side, to check a round trip.
func decrypt(t *testing.T, ua *ecdh.PrivateKey, authSecret, body []byte) []byte {
	salt, idlen := body[:16], int(body[20])
	asPub := body[21 : 21+idlen]
	pk, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := ua.ECDH(pk)
	prkKey := hmacSHA(authSecret, secret)
	ikm := hmacSHA(prkKey, []byte("WebPush: info\x00"), ua.PublicKey().Bytes(), asPub, []byte{1})
	prk := hmacSHA(salt, ikm)
	blk, _ := aes.NewCipher(hmacSHA(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16])
	gcm, _ := cipher.NewGCM(blk)
	plain, err := gcm.Open(nil, hmacSHA(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12], body[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatal("no last-record delimiter")
	}
	return plain[:len(plain)-1]
}

func TestEncryptRoundTrip(t *testing.T) {
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	authSecret := make([]byte, 16)
	rand.Read(authSecret)
	msg := []byte(`{"title":"Approve DELETE on api?"}`)
	body, err := Encrypt(ua.PublicKey().Bytes(), authSecret, msg)
	if err != nil {
		t.Fatal(err)
	}
	if got := decrypt(t, ua, authSecret, body); string(got) != string(msg) {
		t.Fatalf("got %q", got)
	}
	if _, err := Encrypt(ua.PublicKey().Bytes(), authSecret[:8], msg); err == nil {
		t.Fatal("short auth secret accepted")
	}
	if _, err := Encrypt([]byte("nope"), authSecret, msg); err == nil {
		t.Fatal("bad browser key accepted")
	}
}

func TestVAPID(t *testing.T) {
	k, _ := NewKey()
	der, _ := MarshalKey(k)
	k2, err := ParseKey(der)
	if err != nil || !k2.Equal(k) {
		t.Fatal("key round trip", err)
	}
	v := &VAPID{Key: k, Subject: "mailto:x@example.com"}
	h, err := v.authHeader("https://fcm.googleapis.com/fcm/send/abc", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	tok, pub, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || pub != v.PublicKey() || len(dec(t, pub)) != 65 {
		t.Fatalf("header %s", h)
	}
	if !verifyJWT(tok, &k.PublicKey) {
		t.Fatal("signature does not verify")
	}
	claims := string(dec(t, strings.Split(tok, ".")[1]))
	if !strings.Contains(claims, `"aud":"https://fcm.googleapis.com"`) || !strings.Contains(claims, `"sub":"mailto:x@example.com"`) {
		t.Fatalf("claims %s", claims)
	}
}

func TestCheckEndpoint(t *testing.T) {
	for _, ok := range []string{"https://fcm.googleapis.com/fcm/send/x", "https://updates.push.services.mozilla.com/wpush/v2/x", "https://web.push.apple.com/x", "https://wns2-par02p.notify.windows.com/w/?token=x"} {
		if err := CheckEndpoint(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"http://fcm.googleapis.com/x", "https://evil.example/x", "https://fcm.googleapis.com.evil.example/x", "https://notfcm.googleapis.com/x", "https://u@fcm.googleapis.com/x", "https://fcm.googleapis.com:8443/x", "https://169.254.169.254/x"} {
		if err := CheckEndpoint(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
