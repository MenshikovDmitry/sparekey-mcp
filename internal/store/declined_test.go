package store

import (
	"path/filepath"
	"testing"
)

// A decline holds for DeclinedFor (7 days), not 7 days' worth of seconds
// read as milliseconds (about 10 minutes).
func TestDeclineLastsAWeek(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{Name: "notes", BaseURL: "https://x", AuthType: "bearer"}
	if err := s.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if err := s.Decline(svc.ID, []Suggested{{Method: "GET", Path: "/a"}, {Method: "GET", Path: "/b"}}); err != nil {
		t.Fatal(err)
	}
	hour := int64(3600 * 1000)
	s.DB.Exec(`UPDATE declined SET at=? WHERE path='/a'`, now()-hour)
	s.DB.Exec(`UPDATE declined SET at=? WHERE path='/b'`, now()-8*24*hour)
	dl, _ := s.DeclinedList(svc.ID)
	if len(dl) != 1 || dl[0].Path != "/a" {
		t.Fatalf("declined an hour ago should hold, 8 days ago should not: %+v", dl)
	}
}
