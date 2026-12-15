package store

import (
	"database/sql"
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
