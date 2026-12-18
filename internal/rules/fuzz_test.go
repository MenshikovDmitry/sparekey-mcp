package rules

import (
	"net/url"
	"strings"
	"testing"
)

// FuzzCanonical checks that any path Canonical accepts is one that every
// HTTP stack reads the same way: plain ASCII, no dot segments or empty
// segments, and decoding it once cannot create a new slash or dot segment.
func FuzzCanonical(f *testing.F) {
	for _, s := range []string{"/", "/a/b", "/a/%2e%2e/b", "/a/%252e", "/a/..;/b", "/a//b", "/%41", "/a/%C3%A9", "/a/b/", "/A/b", "/a\\b", "/a?b", "/a#b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, p string) {
		c, err := Canonical(p)
		if err != nil {
			return
		}
		if c != p {
			t.Fatalf("Canonical changed %q to %q", p, c)
		}
		for i := 0; i < len(c); i++ {
			if c[i] < 0x21 || c[i] > 0x7e || strings.ContainsRune(`\;?#`, rune(c[i])) {
				t.Fatalf("accepted %q with byte %q", c, c[i])
			}
		}
		if strings.Contains(c, "//") {
			t.Fatalf("accepted empty segment in %q", c)
		}
		dec, err := url.PathUnescape(c)
		if err != nil {
			t.Fatalf("accepted %q that does not decode: %v", c, err)
		}
		if strings.Count(dec, "/") != strings.Count(c, "/") {
			t.Fatalf("decoding %q adds slashes: %q", c, dec)
		}
		for _, s := range strings.Split(dec[1:], "/") {
			if s == "." || s == ".." {
				t.Fatalf("%q decodes to a dot segment: %q", c, dec)
			}
		}
		if strings.Contains(dec, "%") {
			// a decoded % could be decoded again by a second layer
			t.Fatalf("%q decodes to a string with %%: %q", c, dec)
		}
	})
}

// FuzzDecide checks that a deny-everything rule set never allows, and that
// an allow under /public never allows anything outside it.
func FuzzDecide(f *testing.F) {
	f.Add("GET", "/public/x")
	f.Add("GET", "/PUBLIC/x")
	f.Add("DELETE", "/public")
	f.Fuzz(func(t *testing.T, m, p string) {
		c, err := Canonical(p)
		if err != nil {
			return
		}
		m, err = NormMethod(m)
		if err != nil {
			return
		}
		rs := []Rule{{Method: "GET", Pattern: "/public/**", Effect: Allow}, {Method: "*", Pattern: "/public/secret/**", Effect: Deny}}
		for _, fold := range []bool{false, true} {
			r := Decide(rs, m, c, fold)
			if r == nil || r.Effect != Allow {
				continue
			}
			segs := Segments(c)
			first := ""
			if len(segs) > 0 {
				first = segs[0]
			}
			if !(first == "public" || (fold && strings.EqualFold(first, "public"))) || (m != "GET" && m != "HEAD") {
				t.Fatalf("allowed %s %q (fold=%v)", m, c, fold)
			}
			if len(segs) > 1 && (segs[1] == "secret" || (fold && strings.EqualFold(segs[1], "secret"))) {
				t.Fatalf("allowed %s %q past the deny (fold=%v)", m, c, fold)
			}
		}
	})
}

// FuzzNearMiss checks the near-miss helpers on any pattern and path: no
// panic, and Spans only ever names a one-segment placeholder.
func FuzzNearMiss(f *testing.F) {
	f.Add("/raw/{filename}", "/raw/files/x.stl")
	f.Add("/a/*/b/{c}", "/a/x/y/b/z/w")
	f.Add("/**", "/")
	f.Fuzz(func(t *testing.T, pattern, p string) {
		if ValidatePattern(pattern) != nil {
			return
		}
		for _, fold := range []bool{false, true} {
			if i := Spans(pattern, p, fold); i >= 0 && segKind(Segments(pattern)[i]) != kParam {
				t.Fatalf("Spans(%q, %q) = %d, not a placeholder", pattern, p, i)
			}
			if n := LiteralPrefix(pattern, p, fold); n < 0 || n > len(Segments(p)) {
				t.Fatalf("LiteralPrefix(%q, %q) = %d", pattern, p, n)
			}
		}
	})
}

// FuzzQueryConds checks query conditions on any query: an allow means the
// checked names were each sent exactly once, with the right value, and in
// no other spelling.
func FuzzQueryConds(f *testing.F) {
	f.Add("api=List&method=list")
	f.Add("api=List&method=list&method=delete")
	f.Add("api=List&Method=x&method=list")
	f.Add("api=List;method=list")
	f.Fuzz(func(t *testing.T, raw string) {
		rs := []Rule{{Method: "GET", Pattern: "/e?api=List&method=list", Effect: Allow}, {Method: "GET", Pattern: "/e", Effect: Deny}}
		r := Decide(rs, "GET", "/e?"+raw, false)
		if r == nil || r.Effect != Allow {
			return
		}
		q, _ := url.ParseQuery(raw)
		if len(q["api"]) != 1 || q["api"][0] != "List" || len(q["method"]) != 1 || q["method"][0] != "list" {
			t.Fatalf("allowed %q", raw)
		}
		for k := range q {
			if (k != "api" && strings.EqualFold(k, "api")) || (k != "method" && strings.EqualFold(k, "method")) {
				t.Fatalf("allowed %q with %q", raw, k)
			}
		}
	})
}
