package admin

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/push"
	"sparekey-mcp/internal/sso/ssotest"
)

func TestExpiryApprovalsPushAPI(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Groups: []string{"users"}})

	_, svc := r.do(boss, "POST", "/api/services", `{"name":"api","base_url":"https://api.example.com","auth_type":"none"}`)
	sid := svc["id"].(string)
	if st, out := r.do(boss, "PUT", "/api/services/"+sid+"/rules", `[{"method":"DELETE","pattern":"/items/*","effect":"ask"}]`); st != 200 {
		t.Fatalf("ask rule: %d %v", st, out)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/rules", `[{"method":"DELETE","pattern":"/items/*","effect":"maybe"}]`); st != 400 {
		t.Fatalf("bad effect: %d", st)
	}

	// Expiry: set at creation, changed later, only by the owner.
	exp := time.Now().Add(48 * time.Hour).UnixMilli()
	_, k := r.do(boss, "POST", "/api/keys", fmt.Sprintf(`{"name":"k","expires":%d}`, exp))
	kid := k["id"].(string)
	if got, _ := r.s.E.S.AgentKey(kid); got.Expires != exp {
		t.Fatalf("key expires %d", got.Expires)
	}
	if st, _ := r.do(boss, "POST", "/api/keys", `{"name":"k","expires":-5}`); st != 400 {
		t.Fatalf("negative expiry: %d", st)
	}
	if st, _ := r.do(friend, "PUT", "/api/keys/"+kid+"/expiry", `{"expires":0}`); st != 404 {
		t.Fatalf("friend changed expiry: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/keys/"+kid+"/expiry", `{"expires":0}`); st != 200 {
		t.Fatalf("clear expiry: %d", st)
	}
	if st, _ := r.do(friend, "PUT", "/api/services/"+sid+"/expiry", `{"expires":1}`); st != 404 {
		t.Fatalf("friend set credential expiry: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/expiry", fmt.Sprintf(`{"expires":%d}`, exp)); st != 200 {
		t.Fatalf("credential expiry: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/grants/nope/expiry", `{"expires":1}`); st != 404 {
		t.Fatalf("unknown grant: %d", st)
	}

	// Approvals: a held call shows for its owner only.
	kk, _ := r.s.E.S.AgentKey(kid)
	bossID := kk.OwnerID
	ctx := core.WithKey(core.WithOwner(context.Background(), bossID), kid)
	r.s.E.Call(ctx, "agent", core.CallInput{Service: "api", Method: "DELETE", Path: "/items/1"})
	_, list := r.do(boss, "GET", "/api/approvals", "")
	if list["pending"].(float64) != 1 {
		t.Fatalf("approvals %v", list)
	}
	id := list["approvals"].([]any)[0].(map[string]any)["id"].(string)
	if _, fl := r.do(friend, "GET", "/api/approvals", ""); fl["pending"].(float64) != 0 {
		t.Fatalf("friend sees approvals: %v", fl)
	}
	if st, _ := r.do(friend, "POST", "/api/approvals/"+id+"/approve", `{}`); st != 409 {
		t.Fatalf("friend approved: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/approvals/"+id+"/deny", `{}`); st != 200 {
		t.Fatalf("deny: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/approvals/"+id+"/approve", `{}`); st != 409 {
		t.Fatalf("decided twice: %d", st)
	}
	// Always allow: approves and adds an exact allow rule, owner only.
	r.s.E.Call(ctx, "agent", core.CallInput{Service: "api", Method: "DELETE", Path: "/items/2"})
	_, list = r.do(boss, "GET", "/api/approvals", "")
	var id2 string
	for _, x := range list["approvals"].([]any) {
		if m := x.(map[string]any); m["state"] == "pending" {
			id2 = m["id"].(string)
		}
	}
	if st, _ := r.do(friend, "POST", "/api/approvals/"+id2+"/always", `{}`); st != 409 {
		t.Fatalf("friend always-allowed: %d", st)
	}
	if st, out := r.do(boss, "POST", "/api/approvals/"+id2+"/always", `{}`); st != 200 || out["state"] != "approved" {
		t.Fatalf("always: %d %v", st, out)
	}
	if rs, _ := r.s.E.S.Rules(sid); len(rs) != 2 || rs[1].Pattern != "/items/2" || rs[1].Effect != "allow" {
		t.Fatalf("rules after always allow: %+v", rs)
	}

	// Allow for a while: minutes in the path, owner only, end now.
	r.s.E.Call(ctx, "agent", core.CallInput{Service: "api", Method: "DELETE", Path: "/items/3"})
	_, list = r.do(boss, "GET", "/api/approvals", "")
	var id3 string
	for _, x := range list["approvals"].([]any) {
		if m := x.(map[string]any); m["state"] == "pending" {
			id3 = m["id"].(string)
		}
	}
	if st, _ := r.do(boss, "POST", "/api/approvals/"+id3+"/for/7", `{}`); st != 409 {
		t.Fatalf("odd minutes: %d", st)
	}
	if st, _ := r.do(friend, "POST", "/api/approvals/"+id3+"/for/10", `{}`); st != 409 {
		t.Fatalf("friend allowed for a while: %d", st)
	}
	st, out := r.do(boss, "POST", "/api/approvals/"+id3+"/for/10", `{}`)
	tm, _ := out["timed"].(map[string]any)
	if st != 200 || tm == nil || tm["rule"] != "DELETE /items/*" {
		t.Fatalf("allow for: %d %v", st, out)
	}
	if _, err := r.s.E.Call(ctx, "agent", core.CallInput{Service: "api", Method: "DELETE", Path: "/items/4"}); err != nil && !isUpstream(err) {
		t.Fatalf("covered call asked: %v", err)
	}
	if _, fl := r.do(friend, "GET", "/api/approvals", ""); len(fl["timed"].([]any)) != 0 {
		t.Fatalf("friend sees timed allows: %v", fl)
	}
	if st, _ := r.do(friend, "POST", "/api/timed/"+tm["id"].(string)+"/end", `{}`); st != 404 {
		t.Fatalf("friend ended it: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/timed/"+tm["id"].(string)+"/end", `{}`); st != 200 {
		t.Fatalf("end: %d", st)
	}
	if _, list = r.do(boss, "GET", "/api/approvals", ""); list["timed"].([]any)[0].(map[string]any)["ended"] == nil {
		t.Fatalf("not ended: %v", list["timed"])
	}

	// Push: off by default, then subscribe per user.
	if _, ps := r.do(boss, "GET", "/api/push", ""); ps["enabled"] != false {
		t.Fatalf("push state %v", ps)
	}
	n, err := push.Load(r.s.E.S, r.s.E.Box, "mailto:test@example.com", http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	r.s.Push = n
	ua, _ := ecdh.P256().GenerateKey(rand.Reader)
	auth := make([]byte, 16)
	rand.Read(auth)
	b := base64.RawURLEncoding
	sub := fmt.Sprintf(`{"endpoint":"https://fcm.googleapis.com/fcm/send/abc","keys":{"p256dh":"%s","auth":"%s"},"label":"phone","approvals":true}`,
		b.EncodeToString(ua.PublicKey().Bytes()), b.EncodeToString(auth))
	if st, out := r.do(boss, "POST", "/api/push/subscribe", sub); st != 200 {
		t.Fatalf("subscribe: %d %v", st, out)
	}
	if st, _ := r.do(friend, "POST", "/api/push/subscribe", sub); st != 400 {
		t.Fatalf("friend took the subscription: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/push/subscribe", `{"endpoint":"https://evil.example/x","keys":{"p256dh":"x","auth":"y"}}`); st != 400 {
		t.Fatalf("unknown push host accepted: %d", st)
	}
	_, ps := r.do(boss, "GET", "/api/push", "")
	if subs := ps["subs"].([]any); len(subs) != 1 || subs[0].(map[string]any)["host"] != "fcm.googleapis.com" || ps["public_key"] == "" {
		t.Fatalf("push state %v", ps)
	}
	if _, fs := r.do(friend, "GET", "/api/push", ""); len(fs["subs"].([]any)) != 0 {
		t.Fatalf("friend sees subs: %v", fs)
	}
	// The VAPID key survives a restart.
	n2, _ := push.Load(r.s.E.S, r.s.E.Box, "mailto:test@example.com", http.DefaultClient)
	if n2.V.PublicKey() != n.V.PublicKey() {
		t.Fatal("VAPID key changed")
	}
	if st, _ := r.do(boss, "POST", "/api/push/unsubscribe", `{"endpoint":"https://fcm.googleapis.com/fcm/send/abc"}`); st != 200 {
		t.Fatal(st)
	}
	if _, ps := r.do(boss, "GET", "/api/push", ""); len(ps["subs"].([]any)) != 0 {
		t.Fatalf("still subscribed: %v", ps)
	}
}

// isUpstream reports an error from the (unreachable) upstream API, not from
// sparekey's rules: the call was let through.
func isUpstream(err error) bool {
	var pa *core.PendingApproval
	var d *core.Denied
	return !errors.As(err, &pa) && !errors.As(err, &d)
}
