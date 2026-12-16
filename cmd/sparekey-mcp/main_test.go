package main

import "testing"

func TestUploadBase(t *testing.T) {
	for _, c := range []struct {
		in    string
		allow bool
		want  string
	}{
		{"https://mcp.example.com/", false, "https://mcp.example.com"},
		{"http://127.0.0.1:8080", false, "http://127.0.0.1:8080"},
		{"http://localhost:8080", false, "http://localhost:8080"},
		{"http://[::1]:8080", false, "http://[::1]:8080"},
		{"http://sparekey.lan:8080", false, ""}, // the upload URL is a credential: no plain http
		{"http://sparekey.lan:8080", true, "http://sparekey.lan:8080"},
		{"ftp://x", true, ""},
		{"https://x/?a=b", false, ""},
		{"", false, ""},
	} {
		if got := uploadBase(c.in, c.allow); got != c.want {
			t.Errorf("uploadBase(%q, %v) = %q, want %q", c.in, c.allow, got, c.want)
		}
	}
}

func TestSameHost(t *testing.T) {
	for _, c := range []struct {
		admin, mcp string
		warn       bool
	}{
		{"https://sk.example.com", "https://sk.example.com", true},
		{"https://sk.example.com/", "https://sk.example.com", true},
		{"https://sk-admin.example.com", "https://sk.example.com", false},
		{"https://sk.example.com/admin", "https://sk.example.com", false},
		{"", "https://sk.example.com", false},
	} {
		if got := sameHost(c.admin, c.mcp) != ""; got != c.warn {
			t.Errorf("%s %s: warn=%v", c.admin, c.mcp, got)
		}
	}
}
