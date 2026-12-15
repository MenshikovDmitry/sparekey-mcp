package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestUsage(t *testing.T) {
	db := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	// Opening again must not fail on the out_bytes migration.
	if s2, err := Open(db); err != nil {
		t.Fatal(err)
	} else {
		s2.DB.Close()
	}
	add := func(agent, svc, d string, status, raw int) string {
		a := &Audit{OwnerID: "o", Agent: agent, Service: svc, Method: "GET", Path: "/x", Decision: d, Status: status, RespBytes: raw}
		if err := s.AddAudit(a); err != nil {
			t.Fatal(err)
		}
		return a.ID
	}
	id := add("k1", "notes", "allow", 200, 1000)
	s.AddAuditOut(id, 150)
	s.AddAuditOut(id, 50)
	add("k1", "notes", "deny", 0, 0)
	add("k2", "gitea", "error", 502, 0)
	time.Sleep(3 * time.Millisecond)
	add("admin (test connection)", "gitea", "probe", 200, 0)
	add("k1", "other", "allow", 200, 999) // no out size: left out of the saved sum
	hour := int64(3600_000)
	u, err := s.Usage("o", (now()/hour+1)*hour, hour, 24)
	if err != nil {
		t.Fatal(err)
	}
	if u.Allow != 2 || u.Deny != 1 || u.Error != 1 {
		t.Fatalf("totals %+v", u)
	}
	last := u.Buckets[23]
	if last.Allow != 2 || last.Deny != 1 || last.Error != 1 {
		t.Fatalf("last bucket %+v", last)
	}
	if u.RawBytes != 1000 || u.OutBytes != 200 {
		t.Fatalf("bytes %d %d", u.RawBytes, u.OutBytes)
	}
	if n := u.Services["notes"]; n == nil || n.Calls != 2 || n.Denied != 1 || n.Last == nil || n.Last.Status != 200 {
		t.Fatalf("notes %+v", n)
	}
	if g := u.Services["gitea"]; g.Last == nil || g.Last.Kind != "probe" {
		t.Fatalf("gitea last %+v", g.Last)
	}
	if len(u.Agents["k1"]) != 2 || len(u.Agents["admin (test connection)"]) != 0 {
		t.Fatalf("agents %v", u.Agents)
	}
	if o, _ := s.Usage("other-owner", u.To, hour, 24); o.Allow != 0 || len(o.Services) != 0 {
		t.Fatalf("owner leak %+v", o)
	}
}
