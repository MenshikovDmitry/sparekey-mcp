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
