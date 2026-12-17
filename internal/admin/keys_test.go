package admin

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

func TestKeyLimitsAPI(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	friend, _, _ := r.browser(ssotest.User{Sub: "f", Email: "f@example.org", Verified: true, Groups: []string{"users"}})

	st, svc := r.do(boss, "POST", "/api/services", `{"name":"api","base_url":"https://api.example.com","auth_type":"none"}`)
	if st != 200 {
		t.Fatalf("service: %d %v", st, svc)
	}
	sid := svc["id"].(string)
	_, k1 := r.do(boss, "POST", "/api/keys", `{"name":"k1"}`)
	_, k2 := r.do(boss, "POST", "/api/keys", `{"name":"k2"}`)
	key1, key2 := k1["id"].(string), k2["id"].(string)
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/rules", `[{"method":"GET","pattern":"/items/*","effect":"allow"}]`); st != 200 {
		t.Fatalf("rules: %d", st)
	}

	// another user can't touch the boss's keys or services
	if st, _ := r.do(friend, "PUT", "/api/keys/"+key1+"/services", `{"all":false,"services":[]}`); st != 404 {
		t.Fatalf("friend limited boss's key: %d", st)
	}
	if st, _ := r.do(friend, "PUT", "/api/services/"+sid+"/keys/"+key1+"/rules", `[]`); st != 404 {
		t.Fatalf("friend set key rules: %d", st)
	}
	// the boss can't hang a key rule on someone else's key either
	_, fk := r.do(friend, "POST", "/api/keys", `{"name":"fk"}`)
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/keys/"+fk["id"].(string)+"/rules", `[]`); st != 404 {
		t.Fatalf("boss set rules on friend's key: %d", st)
	}

	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/keys/"+key1+"/rules", `[{"method":"GET","pattern":"/items/1","effect":"allow"}]`); st != 200 {
		t.Fatalf("key rules: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/keys/"+key1+"/rules", `[{"method":"GET","pattern":"no-slash","effect":"allow"}]`); st != 400 {
		t.Fatalf("bad key rule accepted: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/keys/"+key2+"/services", `{"all":false,"services":[]}`); st != 200 {
		t.Fatalf("limit k2: %d", st)
	}
	// read-only is set with the same call, and left alone when not sent
	if st, _ := r.do(boss, "PUT", "/api/keys/"+key1+"/services", `{"all":true,"read_only":true}`); st != 200 {
		t.Fatalf("read-only k1: %d", st)
	}
	if st, _ := r.do(boss, "PUT", "/api/keys/"+key1+"/services", `{"all":true}`); st != 200 {
		t.Fatal(st)
	}
	if k, err := r.s.E.S.AgentKey(key1); err != nil || !k.ReadOnly {
		t.Fatalf("k1 read_only lost: %+v %v", k, err)
	}
	resp, _ := boss.Get(r.srv.URL + "/api/services/" + sid + "/keys")
	var access []map[string]any
	decode(t, resp, &access)
	got := toJSON(access)
	if len(access) != 2 || !strings.Contains(got, `"/items/1"`) {
		t.Fatalf("key access: %s", got)
	}
	for _, a := range access {
		if a["id"] == key2 && a["sees"] != false {
			t.Fatalf("k2 still sees the service: %s", got)
		}
	}

	// suggestions: one from k1 the service already allows, one it doesn't
	if _, _, err := r.s.E.S.AddSuggested(sid, "agent", key1, []store.Suggested{{Method: "GET", Path: "/items/2"}, {Method: "POST", Path: "/items"}}); err != nil {
		t.Fatal(err)
	}
	_, tree := r.do(boss, "GET", "/api/services/"+sid+"/tree", "")
	tj := toJSON(tree["suggested"])
	if !strings.Contains(tj, `"key_name":"k1"`) || strings.Count(tj, `"key_only":true`) != 1 {
		t.Fatalf("tree suggestions: %s", tj)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"POST","path":"/items"}],"key_only":true}`); st != 400 {
		t.Fatalf("key-only approval past the service rules: %d", st)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"GET","path":"/items/2"}],"key_only":true}`); st != 200 {
		t.Fatalf("key-only approval: %d", st)
	}
	// service-wide approval also adds the path to k1's own allow list; a
	// write is added as ask unless the user picks allow
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"POST","path":"/items"}]}`); st != 200 {
		t.Fatalf("approval: %d", st)
	}
	krs, _ := r.s.E.S.KeyRules(sid, key1)
	srs, _ := r.s.E.S.Rules(sid)
	if kj, sj := toJSON(krs), toJSON(srs); !strings.Contains(kj, `"/items/2"`) || !strings.Contains(kj, `"pattern":"/items","effect":"allow"`) ||
		strings.Contains(sj, `"/items/2"`) || !strings.Contains(sj, `"pattern":"/items","effect":"ask"`) {
		t.Fatalf("key rules %s, service rules %s", kj, sj)
	}
	if _, _, err := r.s.E.S.AddSuggested(sid, "agent", "", []store.Suggested{{Method: "PUT", Path: "/items/{id}"}, {Method: "DELETE", Path: "/items/{id}"}}); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"PUT","path":"/items/{id}"}],"writes":"sometimes"}`); st != 400 {
		t.Fatalf("bad writes value: %d", st)
	}
	r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"PUT","path":"/items/{id}"}],"writes":"allow"}`)
	r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"DELETE","path":"/items/{id}"}]}`)
	srs, _ = r.s.E.S.Rules(sid)
	if sj := toJSON(srs); !strings.Contains(sj, `"method":"PUT","pattern":"/items/{id}","effect":"allow"`) || !strings.Contains(sj, `"method":"DELETE","pattern":"/items/{id}","effect":"ask"`) {
		t.Fatalf("writes allow and default: %s", sj)
	}
	// The Ask button: every item asks, reads included.
	r.s.E.S.AddSuggested(sid, "agent", "", []store.Suggested{{Method: "GET", Path: "/secret"}})
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"GET","path":"/secret"}],"effect":"maybe"}`); st != 400 {
		t.Fatalf("bad effect value: %d", st)
	}
	r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"GET","path":"/secret"}],"effect":"ask"}`)
	srs, _ = r.s.E.S.Rules(sid)
	if sj := toJSON(srs); !strings.Contains(sj, `"method":"GET","pattern":"/secret","effect":"ask"`) {
		t.Fatalf("effect ask on a read: %s", sj)
	}
}

func decode(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}
