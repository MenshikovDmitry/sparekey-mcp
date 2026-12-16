package store

import (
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
	s.DeclineSuggestedService("u1", x.ID)
	if st, _ := s.AddSuggestedService(&SuggestedService{OwnerID: "u1", Name: "gitea", BaseURL: "https://git.example.com"}); st != "declined" || func() string { st, _ := s.SuggestedServiceStatus("u1", "gitea"); return st }() != "declined" {
		t.Fatalf("after decline: %s", st)
	}
	if list, _ := s.SuggestedServices("u1"); len(list) != 0 {
		t.Fatalf("declined still listed: %+v", list)
	}
	for i := 0; i < MaxSuggestedServices+1; i++ {
		st, _ := s.AddSuggestedService(&SuggestedService{OwnerID: "u3", Name: fmt.Sprintf("s%d", i), BaseURL: "https://x.example"})
		if (i < MaxSuggestedServices) != (st == "added") {
			t.Fatalf("cap at %d: %s", i, st)
		}
	}
}
