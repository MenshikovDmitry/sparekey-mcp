package proxy

import (
	"strings"
	"testing"
)

func TestCheckContent(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	exe := []byte("MZ\x90\x00\x03\x00\x00\x00")
	elf := []byte("\x7fELF\x02\x01\x01\x00")
	html := []byte("<!DOCTYPE html><html><script>alert(1)</script></html>")
	pdf := []byte("%PDF-1.7\n")
	zip := []byte("PK\x03\x04\x14\x00")
	stl := []byte("solid cube\nfacet normal 0 0 1\n")
	cases := []struct {
		declared string
		data     []byte
		ok       bool
	}{
		{"image/png", png, true},
		{"image/png; charset=binary", png, true},
		{"application/octet-stream", exe, true},        // promises nothing
		{"application/offset+octet-stream", exe, true}, // tus chunk
		{"", html, true},                               // no type declared
		{"model/stl", stl, true},                       // unknown to the sniffer: trusted
		{"application/vnd.openxmlformats-officedocument.wordprocessingml.document", zip, true},
		{"text/html", html, true},
		{"application/x-msdownload", exe, true},
		{"image/png", exe, false},       // executable passed off as an image
		{"model/stl", elf, false},       // executable as anything not executable
		{"image/png", html, false},      // stored XSS bait
		{"image/svg+xml", html, false},  // html is not svg
		{"application/pdf", zip, false}, // wrong magic
		{"image/jpeg", png, false},      // another image kind
		{"image/png", stl, false},       // png must start like one
		{"image/tiff", pdf, false},      // pdf as an image
		{"font/woff2", html, false},
	}
	for _, c := range cases {
		err := CheckContent(c.declared, c.data)
		if (err == nil) != c.ok {
			t.Errorf("CheckContent(%q, %q) = %v, want ok=%v", c.declared, c.data[:6], err, c.ok)
		}
		if err != nil {
			re, isRE := err.(*RequestError)
			if !isRE || re.Kind != "content_mismatch" || !strings.Contains(re.Hint, "declared as") {
				t.Errorf("error shape: %#v", err)
			}
		}
	}
}

func TestFileTypes(t *testing.T) {
	got, err := NormTypes(" Image/*, application/pdf\nmodel/stl ")
	if err != nil || got != "image/*, application/pdf, model/stl" {
		t.Fatalf("NormTypes: %q %v", got, err)
	}
	for _, bad := range []string{"png", "*/*", "image/", "text/html<script>", "a/b/c"} {
		if _, err := NormTypes(bad); err == nil {
			t.Errorf("NormTypes(%q) accepted", bad)
		}
	}
	if v, _ := NormTypes(""); v != "" {
		t.Fatal("empty list changed")
	}
	for _, c := range []struct {
		list, t string
		ok      bool
	}{
		{"", "application/x-anything", true},
		{got, "image/png", true},
		{got, "IMAGE/PNG; q=1", true},
		{got, "model/stl", true},
		{got, "application/zip", false},
		{got, "image", false},
	} {
		if TypeAllowed(c.list, c.t) != c.ok {
			t.Errorf("TypeAllowed(%q, %q) != %v", c.list, c.t, c.ok)
		}
	}
}
