package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://API.Example.com:443/v1": "https://api.example.com",
		"https://api.example.com":        "https://api.example.com",
		"http://10.0.0.5:80/x":           "http://10.0.0.5",
		"http://10.0.0.5:8080/x":         "http://10.0.0.5:8080",
		"https://[::1]:443/":             "https://[::1]",
		"https://[fd00::1]:8443":         "https://[fd00::1]:8443",
	} {
		if got := Origin(in); got != want {
			t.Errorf("Origin(%q) = %q, want %q", in, got, want)
		}
	}
}

// SaveService itself refuses a new origin, whoever calls it.
func TestSaveServiceOriginLocked(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	v := &Service{OwnerID: "u1", Name: "a", BaseURL: "https://api.example.com/v1", AuthType: "bearer"}
	if err := s.SaveService(v); err != nil {
		t.Fatal(err)
	}
	v.BaseURL = "https://other.example.com/v1"
	if err := s.SaveService(v); !errors.Is(err, ErrOriginLocked) {
		t.Fatalf("new host: %v", err)
	}
	v.BaseURL = "https://api.example.com/v2"
	if err := s.SaveService(v); err != nil {
		t.Fatalf("new path: %v", err)
	}
}
