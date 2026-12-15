package seal

import (
	"bytes"
	"strings"
	"testing"
)

func kek(t *testing.T, s string) *KEK {
	k, err := ParseKEK([]byte(strings.Repeat(s, 64)))
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestEnvelope(t *testing.T) {
	k := kek(t, "a")
	w, dek := k.NewDEK("d1")
	got, err := k.UnwrapDEK("d1", w)
	if err != nil || !bytes.Equal(got, dek) {
		t.Fatal("unwrap failed")
	}
	if _, err := kek(t, "b").UnwrapDEK("d1", w); err == nil {
		t.Fatal("wrong KEK must fail")
	}
	if _, err := k.UnwrapDEK("d2", w); err == nil {
		t.Fatal("dek id is bound")
	}
	b := NewBox("d1", dek)
	c := Ctx{"u1", "credentials", "row1", "token"}
	v := b.Seal(c, []byte("s3cret"))
	if p, err := b.Open(c, v); err != nil || string(p) != "s3cret" {
		t.Fatal("open failed")
	}
	moved := c
	moved.Row = "row2"
	if _, err := b.Open(moved, v); err == nil {
		t.Fatal("ciphertext copied to another row must not open")
	}
	if strings.Contains(v, "s3cret") {
		t.Fatal("plaintext leaked")
	}
}

func TestTransport(t *testing.T) {
	k := kek(t, "c")
	priv := k.TransportKey()
	if !bytes.Equal(priv.Bytes(), k.TransportKey().Bytes()) {
		t.Fatal("transport key must be deterministic")
	}
	env := SealTransport(priv.PublicKey(), []byte("tok"), "credential:token")
	p, err := OpenTransport(priv, env, "credential:token")
	if err != nil || string(p) != "tok" {
		t.Fatal(err)
	}
	if _, err := OpenTransport(priv, env, "credential:username"); err == nil {
		t.Fatal("purpose is bound")
	}
}
