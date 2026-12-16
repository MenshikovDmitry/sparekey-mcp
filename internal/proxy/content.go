package proxy

import (
	"bytes"
	"fmt"
	"mime"
	"net/http"
	"strings"
)

// Content checks catch a file whose bytes plainly contradict its declared
// type: an executable or an HTML page sent as an image, a PDF that is really
// a zip. They are not a malware scan; they stop a file being passed off as
// something an API or a browser will treat more trustingly.

// sniffKind names the file by its first bytes, or "" when unsure.
func sniffKind(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "png"
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return "jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "gif"
	case len(b) >= 12 && bytes.HasPrefix(b, []byte("RIFF")) && string(b[8:12]) == "WEBP":
		return "webp"
	case bytes.HasPrefix(b, []byte("%PDF-")):
		return "pdf"
	case bytes.HasPrefix(b, []byte("PK\x03\x04")), bytes.HasPrefix(b, []byte("PK\x05\x06")):
		return "zip"
	case bytes.HasPrefix(b, []byte("\x1f\x8b")):
		return "gzip"
	case bytes.HasPrefix(b, []byte("MZ")), bytes.HasPrefix(b, []byte("\x7fELF")),
		bytes.HasPrefix(b, []byte("\xfe\xed\xfa\xce")), bytes.HasPrefix(b, []byte("\xfe\xed\xfa\xcf")),
		bytes.HasPrefix(b, []byte("\xce\xfa\xed\xfe")), bytes.HasPrefix(b, []byte("\xcf\xfa\xed\xfe")),
		bytes.HasPrefix(b, []byte("\xca\xfe\xba\xbe")):
		return "executable"
	}
	if strings.HasPrefix(http.DetectContentType(b), "text/html") {
		return "html"
	}
	return ""
}

// typeKind is the kind a declared type promises, when sniffKind can tell.
var typeKind = map[string]string{
	"image/png": "png", "image/apng": "png", "image/jpeg": "jpeg", "image/jpg": "jpeg", "image/pjpeg": "jpeg",
	"image/gif": "gif", "image/webp": "webp", "application/pdf": "pdf",
	"application/zip": "zip", "application/x-zip-compressed": "zip",
	"application/gzip": "gzip", "application/x-gzip": "gzip",
}

var execTypes = map[string]bool{
	"application/x-msdownload": true, "application/vnd.microsoft.portable-executable": true, "application/x-dosexec": true,
	"application/x-executable": true, "application/x-elf": true, "application/x-sharedlib": true,
	"application/x-mach-binary": true, "application/java-vm": true, "application/x-msdos-program": true,
}

// CheckContent refuses data whose first bytes contradict the declared type.
// A missing or octet-stream type promises nothing and passes.
func CheckContent(declared string, data []byte) error {
	mt, _, err := mime.ParseMediaType(declared)
	if err != nil || mt == "" || strings.HasSuffix(mt, "octet-stream") {
		return nil
	}
	got := sniffKind(data)
	if got == "" {
		if want := typeKind[mt]; want != "" && len(data) > 0 {
			return contentErr(mt, "not a "+want+" file")
		}
		return nil
	}
	top, _, _ := strings.Cut(mt, "/")
	switch {
	case typeKind[mt] != "" && typeKind[mt] != got:
	case got == "executable" && !execTypes[mt]:
	case got == "html" && (top == "image" || top == "audio" || top == "video" || top == "font" || top == "model" || typeKind[mt] != ""):
	case top == "image" && typeKind[mt] == "" && (got == "pdf" || got == "zip" || got == "gzip"):
	default:
		return nil
	}
	return contentErr(mt, "the bytes are "+article(got)+got)
}

func article(k string) string {
	if strings.ContainsRune("aeiou", rune(k[0])) {
		return "an "
	}
	return "a "
}

func contentErr(mt, why string) error {
	return &RequestError{Kind: "content_mismatch", Hint: fmt.Sprintf("The file is declared as %s, but %s. Send it with its real type.", mt, why)}
}

// NormTypes validates an allowed-types list ("image/png, model/*") and
// returns it tidied; "" allows any type.
func NormTypes(s string) (string, error) {
	var out []string
	for _, t := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' }) {
		top, sub, ok := strings.Cut(t, "/")
		if !ok || !token(top) || (sub != "*" && !token(sub)) || top == "*" {
			return "", fmt.Errorf("%q is not a media type like image/png or image/*", t)
		}
		out = append(out, t)
	}
	if len(out) > 50 {
		return "", fmt.Errorf("at most 50 file types")
	}
	return strings.Join(out, ", "), nil
}

func token(s string) bool {
	if s == "" || len(s) > 127 {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$&-^_.+", r)) {
			return false
		}
	}
	return true
}

// TypeAllowed reports whether media type t is on the list ("" = any).
func TypeAllowed(list, t string) bool {
	if strings.TrimSpace(list) == "" {
		return true
	}
	mt, _, err := mime.ParseMediaType(t)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(t))
	}
	top, _, ok := strings.Cut(mt, "/")
	if !ok {
		return false
	}
	for _, a := range strings.Split(list, ",") {
		a = strings.TrimSpace(a)
		if a == mt || a == top+"/*" {
			return true
		}
	}
	return false
}
