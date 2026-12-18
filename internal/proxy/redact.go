package proxy

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"sort"
	"strings"

	"sparekey-mcp/internal/store"
)

// minSecretLen is the shortest secret value that is redacted on its own.
// Shorter values would wipe ordinary words from responses; they are
// redacted only next to their auth label (shortForms), and the UI warns
// about them.
const minSecretLen = 6

// Redactor removes every encoding we know of each secret: plain, percent
// encoded (any case, mixed), JSON escaped (\uXXXX, \/), hex, and base64 in
// the standard and URL alphabets at any alignment inside a longer blob.
// Best effort: an upstream that hashes, splits, encrypts or double-encodes
// the token is not caught.
//
// Matching runs on a decoded view of the text (one level of %XX, \u00XX and
// backslash escapes undone) with a map back to the original offsets, so it
// stays linear in the size of the text.
type Redactor struct {
	forms  []string // literal forms to find in the decoded view
	plain  []string // for the tail check after a cut
	maxLen int      // longest possible match in the original text, in bytes
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// decodeView undoes one level of escaping. off[i] is where decoded byte i
// starts in s; off[len(dec)] is len(s).
func decodeView(s string) ([]byte, []int) {
	dec := make([]byte, 0, len(s))
	off := make([]int, 0, len(s)+1)
	for i := 0; i < len(s); {
		c := s[i]
		if c == '%' && i+2 < len(s) {
			if h, ok := unhex(s[i+1]); ok {
				if l, ok := unhex(s[i+2]); ok {
					dec, off = append(dec, h<<4|l), append(off, i)
					i += 3
					continue
				}
			}
		}
		if c == '\\' && i+1 < len(s) {
			if s[i+1] == 'u' && i+5 < len(s) && s[i+2] == '0' && s[i+3] == '0' {
				if h, ok := unhex(s[i+4]); ok {
					if l, ok := unhex(s[i+5]); ok {
						dec, off = append(dec, h<<4|l), append(off, i)
						i += 6
						continue
					}
				}
			}
			if n := s[i+1]; n == '/' || n == '"' || n == '\\' {
				dec, off = append(dec, n), append(off, i)
				i += 2
				continue
			}
		}
		dec, off = append(dec, c), append(off, i)
		i++
	}
	return dec, append(off, len(s))
}

// Apply returns s with every secret replaced by [REDACTED].
func (r *Redactor) Apply(s string) (string, bool) {
	if r == nil || len(r.forms) == 0 || s == "" {
		return s, false
	}
	var dec []byte
	var off []int
	if strings.ContainsAny(s, `%\`) {
		dec, off = decodeView(s)
	} else {
		dec = []byte(s)
	}
	type span struct{ a, b int }
	var spans []span
	for _, f := range r.forms {
		fb := []byte(f)
		for from := 0; ; {
			i := bytes.Index(dec[from:], fb)
			if i < 0 {
				break
			}
			a, b := from+i, from+i+len(fb)
			if off != nil {
				a, b = off[a], off[b]
			}
			spans = append(spans, span{a, b})
			from += i + 1
		}
	}
	if len(spans) == 0 {
		return s, false
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].a < spans[j].a })
	var out strings.Builder
	last := 0
	for i := 0; i < len(spans); {
		a, b := spans[i].a, spans[i].b
		for i++; i < len(spans) && spans[i].a < b; i++ {
			b = max(b, spans[i].b)
		}
		out.WriteString(s[last:a])
		out.WriteString("[REDACTED]")
		last = b
	}
	out.WriteString(s[last:])
	return out.String(), true
}

// Func is Apply without the flag, for callers that only want the text.
func (r *Redactor) Func() func(string) string {
	return func(s string) string { o, _ := r.Apply(s); return o }
}

// ScrubTail removes a trailing fragment that is the start of a secret, for
// text that was cut in the middle of one.
func (r *Redactor) ScrubTail(s string) (string, bool) {
	if r == nil {
		return s, false
	}
	for _, p := range r.plain {
		for n := len(p) - 1; n >= 4; n-- {
			if strings.HasSuffix(s, p[:n]) {
				return s[:len(s)-n] + "[REDACTED]", true
			}
		}
	}
	return s, false
}

// b64Cores returns the part of the base64 encoding of v that does not depend
// on the bytes around it, for v starting at each of the three byte offsets.
func b64Cores(v []byte, enc *base64.Encoding) []string {
	var out []string
	for k := 0; k < 3; k++ {
		b := append(make([]byte, k), v...)
		e := enc.WithPadding(base64.NoPadding).EncodeToString(b)
		start := (8*k + 5) / 6
		end := (8 * len(b)) / 6
		if end-start >= minSecretLen {
			out = append(out, e[start:end])
		}
	}
	return out
}

// NewRedactor builds the redactor for one service's decrypted secrets.
func NewRedactor(svc *store.Service, sec Secrets) *Redactor {
	seen := map[string]bool{}
	var forms []string
	var plain []string
	add := func(v string) {
		if len(v) < minSecretLen || seen[v] {
			return
		}
		seen[v] = true
		plain = append(plain, v)
		cands := []string{v, hex.EncodeToString([]byte(v)), strings.ToUpper(hex.EncodeToString([]byte(v)))}
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding} {
			cands = append(cands, b64Cores([]byte(v), enc)...)
			cands = append(cands, b64Cores([]byte("Bearer "+v), enc)...)
		}
		forms = append(forms, cands...)
	}
	for k, v := range sec {
		if !PublicFields[k] {
			add(v)
		}
	}
	if svc != nil && svc.AuthType == "basic" {
		add(sec["username"] + ":" + sec["password"])
	}
	if svc != nil && svc.AuthType == "header" && svc.AuthPrefix != "" {
		add(svc.AuthPrefix + sec["token"])
	}
	for _, f := range shortForms(svc, sec["token"]) {
		add(f)
	}
	if len(forms) == 0 {
		return &Redactor{}
	}
	sort.Slice(plain, func(i, j int) bool { return len(plain[i]) > len(plain[j]) })
	var uniq []string
	maxLen := 0
	dup := map[string]bool{}
	for _, f := range forms {
		if !dup[f] {
			dup[f] = true
			uniq = append(uniq, f)
			maxLen = max(maxLen, 6*len(f))
		}
	}
	return &Redactor{forms: uniq, plain: plain, maxLen: maxLen}
}

// shortForms are the places a token too short to redact alone travels
// with its auth label: "Bearer t", "name: t", "name=t" (query or cookie),
// "name":"t". The pair is specific enough to remove without mangling
// ordinary text, which catches the usual echo of the request back.
func shortForms(svc *store.Service, t string) []string {
	if svc == nil || t == "" || len(t) >= minSecretLen {
		return nil
	}
	var names []string
	var out []string
	switch svc.AuthType {
	case "bearer", "oauth2", "github_app":
		return []string{"Bearer " + t, "bearer " + t, "BEARER " + t}
	case "header", "query":
		names = []string{svc.AuthName}
	case "session":
		if svc.Login != nil {
			names = []string{svc.Login.SendName}
		}
	}
	for _, n := range names {
		if n == "" {
			continue
		}
		for _, n := range []string{n, strings.ToLower(n)} {
			out = append(out, n+": "+t, n+":"+t, n+"="+t, `"`+n+`":"`+t+`"`, `"`+n+`": "`+t+`"`)
		}
	}
	return out
}

// MaxMatch is the longest text one secret can occupy, in bytes.
func (r *Redactor) MaxMatch() int {
	if r == nil {
		return 0
	}
	return r.maxLen
}
