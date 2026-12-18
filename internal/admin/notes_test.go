package admin

import (
	"testing"

	"sparekey-mcp/internal/sso/ssotest"
	"sparekey-mcp/internal/store"
)

// Approving a suggestion keeps the agent's note as the path note; the user
// can then edit or clear it without the access confirmation.
func TestPathNotesAdmin(t *testing.T) {
	r := newRig(t, false)
	boss, _, _ := r.browser(ssotest.User{Sub: "b", Email: "boss@example.com", Verified: true})
	_, svc := r.do(boss, "POST", "/api/services", `{"name":"x","base_url":"https://x.example.com","auth_type":"bearer"}`)
	sid := svc["id"].(string)
	r.s.E.S.AddSuggested(sid, "claude", "", []store.Suggested{{Method: "POST", Path: "/models", Note: "multipart, field file"}})
	if st, _ := r.do(boss, "POST", "/api/services/"+sid+"/suggested/approve", `{"items":[{"method":"POST","path":"/models"}]}`); st != 200 {
		t.Fatalf("approve: %d", st)
	}
	if n, _ := r.s.E.S.PathNote(sid, "POST", "/models"); n == nil || n.Note != "multipart, field file" || n.By != "claude" {
		t.Fatalf("note after approval: %+v", n)
	}
	if _, tree := r.do(boss, "GET", "/api/services/"+sid+"/tree", ""); len(tree["notes"].([]any)) != 1 {
		t.Fatalf("tree notes: %v", tree["notes"])
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/notes", `{"method":"post","path":"/models","note":"multipart; field file, one per request"}`); st != 200 {
		t.Fatalf("edit: %d", st)
	}
	if n, _ := r.s.E.S.PathNote(sid, "POST", "/models"); n == nil || n.By != "" || n.Note != "multipart; field file, one per request" {
		t.Fatalf("edited note: %+v", n)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/notes", `{"method":"POST","path":"/models","note":""}`); st != 200 {
		t.Fatalf("clear: %d", st)
	}
	if n, _ := r.s.E.S.PathNote(sid, "POST", "/models"); n != nil {
		t.Fatalf("not cleared: %+v", n)
	}
	if st, _ := r.do(boss, "PUT", "/api/services/"+sid+"/notes", `{"method":"POST","path":"models","note":"x"}`); st != 400 {
		t.Fatalf("bad path: %d", st)
	}
	// Someone else can't touch the service's notes.
	other, _, _ := r.browser(ssotest.User{Sub: "o", Email: "other@example.com", Verified: true})
	if st, _ := r.do(other, "PUT", "/api/services/"+sid+"/notes", `{"method":"POST","path":"/models","note":"x"}`); st == 200 {
		t.Fatal("another user edited the note")
	}
}
