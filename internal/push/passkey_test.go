package push

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/seal"
	"sparekey-mcp/internal/store"
)

// With a passkey, an approval notification offers Open, not Allow.
func TestNotifyWholeOnlyWithoutPasskey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	kek, _ := seal.ParseKEK([]byte(strings.Repeat("ab", 32)))
	e, err := core.New(st, kek)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan []byte, 4)
	client := &http.Client{Transport: rt(func(r *http.Request) (*http.Response, error) {
		b, _ := io.ReadAll(r.Body)
		got <- b
		return &http.Response{StatusCode: 201, Body: io.NopCloser(strings.NewReader("")), Header: http.Header{}}, nil
	})}
	ep := "https://fcm.googleapis.com/fcm/send/test"
	n, err := Load(st, e.Box, "https://example.com", client)
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.UpsertUser("dima", "x", "admin")
	if err != nil {
		t.Fatal(err)
	}
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	sub := &store.PushSub{OwnerID: u.ID, Endpoint: ep, P256dh: b64.EncodeToString(ua.PublicKey().Bytes()),
		AuthCT: n.Box.Seal(authCtx(u.ID, ep), auth), Approvals: true}
	if err := st.PutPushSub(sub); err != nil {
		t.Fatal(err)
	}
	whole := func() bool {
		n.Notify(u.ID, core.Note{Kind: "approval", Title: "t", Approval: "ap_1", Whole: true})
		var m message
		select {
		case b := <-got:
			json.Unmarshal(decrypt(t, ua, auth, b), &m)
		case <-time.After(5 * time.Second):
			t.Fatal("nothing sent")
		}
		return m.Whole
	}
	if !whole() {
		t.Fatal("no Allow without a passkey")
	}
	st.AddPasskey(&store.Passkey{OwnerID: u.ID, CredID: "c", PublicKey: []byte{1}, Alg: -7})
	if whole() {
		t.Fatal("Allow offered with a passkey")
	}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
