package store

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func userVersion(t *testing.T, db *sql.DB) int {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestMigrateFreshAndReopen(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if v := userVersion(t, s.DB); v != SchemaVersion {
		t.Fatalf("fresh db at %d, want %d", v, SchemaVersion)
	}
	s.DB.Close()
	if s, err = Open(p); err != nil {
		t.Fatal(err)
	}
	s.DB.Close()
}

func TestMigrateLegacyUnversioned(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(schema); err != nil { // a 0.1 database from before versioning, no out_bytes
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if v := userVersion(t, s.DB); v != SchemaVersion {
		t.Fatalf("legacy db at %d, want %d", v, SchemaVersion)
	}
	var c int
	s.DB.QueryRow(`SELECT count(*) FROM pragma_table_info('audit') WHERE name='out_bytes'`).Scan(&c)
	if c != 1 {
		t.Fatal("out_bytes not added")
	}
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s.DB.Exec(`PRAGMA user_version=99`)
	s.DB.Close()
	if _, err := Open(p); err == nil || !strings.Contains(err.Error(), "newer than this sparekey") {
		t.Fatalf("want refusal, got %v", err)
	}
}

// A 0.1 database (schema 2) keeps its user, who becomes the admin.
func TestMigrate01UserBecomesAdmin(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:2] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`PRAGMA user_version=2`)
	if _, err := db.Exec(`INSERT INTO users(id,name,pw_hash,created) VALUES('U1','admin','x',1)`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	u, err := s.UserByName("admin")
	if err != nil || u == nil || u.Role != RoleAdmin || u.SSO || u.Disabled {
		t.Fatalf("0.1 user after migration: %+v %v", u, err)
	}
	// new users default to the plain role
	n, err := s.CreateOIDCUser("admin", "https://idp", "sub1", "a@x", RoleUser)
	if err != nil || n.Name == "admin" || n.Role != RoleUser {
		t.Fatalf("second user: %+v %v", n, err)
	}
	if _, err := s.CreateOIDCUser("other", "https://idp", "sub1", "", RoleUser); err == nil {
		t.Fatal("same identity created twice")
	}
}

// Schema 4 adds the per-service file settings, off and open by default.
func TestMigrateFileSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:3] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`PRAGMA user_version=3`)
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	svc := &Service{Name: "old", BaseURL: "https://api.example.com", AuthType: "none"}
	if err := s.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	got, err := s.Service("", "old")
	if err != nil || got == nil || got.FileURLs || got.FileTypes != "" {
		t.Fatalf("after migration: %+v %v", got, err)
	}
}

// Schema 5 adds the OAuth2 client credentials settings; a schema 4 service
// keeps working and round-trips the new fields.
func TestMigrateTokenSettings(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:4] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`PRAGMA user_version=4`)
	db.Exec(`INSERT INTO services(id,owner_id,name,description,base_url,auth_type,created,updated) VALUES('s4','','old','','https://api.example.com','bearer',0,0)`)
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	got, err := s.Service("", "old")
	if err != nil || got == nil || got.TokenURL != "" || got.AuthType != "bearer" {
		t.Fatalf("after migration: %+v %v", got, err)
	}
	got.AuthType, got.TokenURL, got.TokenScope, got.TokenAuth = "oauth2", "https://idp.example.com/token", "read write", "body"
	if err := s.SaveService(got); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Service("", "old")
	if again.TokenURL != got.TokenURL || again.TokenScope != "read write" || again.TokenAuth != "body" {
		t.Fatalf("round trip: %+v", again)
	}
}

// Schema 6: services gain login settings, and agent-suggested services get
// a table. A schema 5 database keeps its services as they were.
func TestMigrateLoginAndSuggestedServices(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:5] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`PRAGMA user_version=5`)
	db.Exec(`INSERT INTO services(id,owner_id,name,description,base_url,auth_type,created,updated) VALUES('s5','','old','','https://api.example.com','bearer',0,0)`)
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	got, err := s.Service("", "old")
	if err != nil || got == nil || got.Login != nil {
		t.Fatalf("after migration: %+v %v", got, err)
	}
	got.AuthType = "session"
	got.Login = &Login{Method: "POST", Path: "/login", Body: `{"p":"{{password}}"}`, TokenFrom: "json", TokenKey: "t", SendAs: "header", SendName: "X-T", SendValue: "{{token}}", RenewOn: []int{401}}
	if err := s.SaveService(got); err != nil {
		t.Fatal(err)
	}
	again, _ := s.Service("", "old")
	if again.Login == nil || again.Login.Path != "/login" || again.Login.RenewOn[0] != 401 {
		t.Fatalf("round trip: %+v", again.Login)
	}

	x := &SuggestedService{OwnerID: "u1", Name: "gitea", BaseURL: "https://git.example.com/api/v1", Paths: []Suggested{{Method: "GET", Path: "/repos/search"}}, Agent: "a"}
	if st, err := s.AddSuggestedService(x); st != "added" || err != nil {
		t.Fatal(st, err)
	}
	if st, _ := s.AddSuggestedService(&SuggestedService{OwnerID: "u1", Name: "gitea", BaseURL: "https://evil.example"}); st != "pending" {
		t.Fatalf("second proposal: %s", st)
	}
	if st, _ := s.AddSuggestedService(&SuggestedService{OwnerID: "u2", Name: "gitea", BaseURL: "https://x.example"}); st != "added" {
		t.Fatalf("other owner: %s", st)
	}
	list, _ := s.SuggestedServices("u1")
	if len(list) != 1 || list[0].BaseURL != "https://git.example.com/api/v1" || len(list[0].Paths) != 1 {
		t.Fatalf("list: %+v", list)
	}
	if y, _ := s.SuggestedServiceByID("u2", x.ID); y != nil {
		t.Fatal("another owner read the proposal")
	}
	// A row an older release declined blocks nothing: it is hidden and a
	// new proposal with that name goes through.
	s.DB.Exec(`UPDATE suggested_services SET declined=? WHERE id=?`, now(), x.ID)
	if st, _ := s.SuggestedServiceStatus("u1", "gitea"); st != "" {
		t.Fatalf("old decline still reported: %s", st)
	}
	if y, _ := s.SuggestedServiceByID("u1", x.ID); y != nil {
		t.Fatal("old declined row still readable")
	}
	if st, _ := s.AddSuggestedService(&SuggestedService{OwnerID: "u1", Name: "gitea", BaseURL: "https://git.example.com"}); st != "added" {
		t.Fatalf("after an old decline: %s", st)
	}
	for i := 0; i < MaxSuggestedServices+1; i++ {
		st, _ := s.AddSuggestedService(&SuggestedService{OwnerID: "u3", Name: fmt.Sprintf("s%d", i), BaseURL: "https://x.example"})
		if (i < MaxSuggestedServices) != (st == "added") {
			t.Fatalf("cap at %d: %s", i, st)
		}
	}
}

func TestExpiryAndPushSubs(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	k := &AgentKey{ID: "K1", OwnerID: "u1", Name: "k", Hash: "h", Expires: 1234}
	if err := s.AddAgentKey(k); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.AgentKey("K1"); got.Expires != 1234 {
		t.Fatalf("expires %d", got.Expires)
	}
	if err := s.SetKeyExpires("u2", "K1", 5); err == nil {
		t.Fatal("another user changed the key's expiry")
	}
	if err := s.SetKeyExpires("u1", "K1", 0); err != nil {
		t.Fatal(err)
	}
	if ks, _ := s.AgentKeys("u1"); ks[0].Expires != 0 {
		t.Fatal("expiry not cleared")
	}
	if !Expired(1) || Expired(0) {
		t.Fatal("Expired")
	}
	svc := &Service{OwnerID: "u1", Name: "a", BaseURL: "https://a.example", AuthType: "none", CredExpires: 99}
	if err := s.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	svc.Description = "edited"
	svc.CredExpires = 0 // an edit of the service form doesn't touch the expiry
	s.SaveService(svc)
	if got, _ := s.Service("u1", "a"); got.CredExpires != 99 {
		t.Fatalf("cred_expires %d after edit", got.CredExpires)
	}
	if err := s.SetCredExpires("u2", svc.ID, 1); err == nil {
		t.Fatal("another user changed the expiry")
	}

	p := &PushSub{OwnerID: "u1", Endpoint: "https://push.example/x", P256dh: "k", AuthCT: "c", Approvals: true}
	if err := s.PutPushSub(p); err != nil {
		t.Fatal(err)
	}
	if err := s.PutPushSub(&PushSub{OwnerID: "u2", Endpoint: "https://push.example/x", P256dh: "k", AuthCT: "c"}); err == nil {
		t.Fatal("another user took over a subscription")
	}
	p.Suggestions = true
	if err := s.PutPushSub(p); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.PushSubs("u1"); len(l) != 1 || !l[0].Suggestions {
		t.Fatalf("subs %+v", l)
	}
	s.DeletePushSub("u2", p.ID)
	if l, _ := s.PushSubs("u1"); len(l) != 1 {
		t.Fatal("another user deleted a subscription")
	}
	for i := 0; i < MaxPushSubs; i++ {
		s.PutPushSub(&PushSub{OwnerID: "u1", Endpoint: fmt.Sprintf("https://push.example/%d", i), P256dh: "k", AuthCT: "c"})
	}
	if l, _ := s.PushSubs("u1"); len(l) != MaxPushSubs {
		t.Fatalf("cap: %d", len(l))
	}
}

// Schema 10: suggestions and rules gain a purpose. A schema 9 database keeps
// its rules and suggestions, with no purpose, and round-trips one after.
func TestMigratePurpose(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.db")
	db, err := sql.Open("sqlite", "file:"+p)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range migrations[:9] {
		if _, err := db.Exec(m); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`PRAGMA user_version=9`)
	db.Exec(`INSERT INTO services(id,owner_id,name,description,base_url,auth_type,created,updated) VALUES('s9','','old','','https://api.example.com','bearer',0,0)`)
	db.Exec(`INSERT INTO rules(id,service_id,method,pattern,effect) VALUES('r1','s9','GET','/items','allow')`)
	db.Exec(`INSERT INTO suggested(service_id,method,path,note,agent,created) VALUES('s9','POST','/items','adds one','a',0)`)
	db.Close()
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	rs, err := s.Rules("s9")
	if err != nil || len(rs) != 1 || rs[0].Pattern != "/items" || rs[0].Purpose != "" {
		t.Fatalf("rules after migration: %+v %v", rs, err)
	}
	sg, _ := s.SuggestedList("s9")
	if len(sg) != 1 || sg[0].Note != "adds one" || sg[0].Purpose != "" {
		t.Fatalf("suggestions after migration: %+v", sg)
	}
	rs[0].Purpose, rs[0].PurposeBy = "list stock", "claude"
	if err := s.ReplaceRules(context.Background(), "s9", rs); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.Rules("s9"); again[0].Purpose != "list stock" || again[0].PurposeBy != "claude" {
		t.Fatalf("round trip: %+v", again)
	}
}
