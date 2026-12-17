// Package rules canonicalises request paths and decides allow/deny.
//
// Pattern syntax (relative to the service base URL):
//
//	/notes             literal segments
//	/notes/{id}        {name} or * matches exactly one segment
//	/notes/**          ** (last segment only) matches zero or more segments
//
// Decision: default deny. Among matching rules the most specific wins,
// compared segment by segment from the left (literal > one-segment > **),
// then the longer pattern, then an exact method over "*". On a full tie
// the stricter effect wins: deny, then ask, then allow.
//
// Ask is allow with a person in the loop: the call waits until the owner
// approves it in the admin UI.
package rules

import (
	"errors"
	"fmt"
	"strings"
)

var Methods = []string{"GET", "POST", "PUT", "PATCH", "DELETE"}

// NormMethod maps HEAD to GET and rejects anything outside the allowed set.
func NormMethod(m string) (string, error) {
	m = strings.ToUpper(strings.TrimSpace(m))
	if m == "HEAD" {
		return "GET", nil
	}
	for _, x := range Methods {
		if m == x {
			return m, nil
		}
	}
	return "", fmt.Errorf("method %q is not allowed (use GET, HEAD, POST, PUT, PATCH or DELETE)", m)
}

var forbiddenEsc = []string{"%2f", "%2e", "%5c", "%25", "%00", "%3f", "%23", "%3b"}

// Canonical checks an agent-supplied path and returns it unchanged if it is
// unambiguous. Anything that could be read two ways by different HTTP stacks
// is rejected rather than "fixed".
func Canonical(p string) (string, error) {
	if p == "" || p[0] != '/' {
		return "", errors.New("path must start with /")
	}
	if len(p) > 2048 {
		return "", errors.New("path too long")
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case c < 0x21 || c > 0x7e:
			return "", errors.New("path has control, space or non-ASCII characters; percent-encode them")
		case c == '\\' || c == ';' || c == '?' || c == '#':
			return "", fmt.Errorf("path must not contain %q (pass query parameters separately)", c)
		case c == '*' || c == '{' || c == '}':
			return "", fmt.Errorf("path must not contain %q: call a concrete path (percent-encode it if the API really has one)", c)
		case c == '%':
			if i+2 >= len(p) || !isHex(p[i+1]) || !isHex(p[i+2]) {
				return "", errors.New("bad percent-encoding in path")
			}
			esc := strings.ToLower(p[i : i+3])
			if c := unhex(p[i+1])<<4 | unhex(p[i+2]); isUnreserved(c) {
				return "", fmt.Errorf("%s is an encoded %q; write it plainly (rules compare paths as written)", p[i:i+3], c)
			}
			for _, f := range forbiddenEsc {
				if esc == f {
					return "", fmt.Errorf("encoded %s is not allowed in paths", p[i:i+3])
				}
			}
		}
	}
	if strings.Contains(p, "//") {
		return "", errors.New("empty path segment (//) is not allowed")
	}
	for _, s := range strings.Split(p[1:], "/") {
		if s == "." || s == ".." {
			return "", errors.New("dot segments are not allowed")
		}
	}
	return p, nil
}

func unhex(c byte) byte {
	switch {
	case c >= '0' && c <= '9':
		return c - '0'
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10
	}
	return c - 'A' + 10
}

func isUnreserved(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.' || c == '_' || c == '~'
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

// Segments splits a canonical path or a pattern; a trailing slash is ignored.
func Segments(p string) []string {
	p = strings.Trim(p, "/")
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

type Effect string

const (
	Allow Effect = "allow"
	Deny  Effect = "deny"
	Ask   Effect = "ask"
)

// Valid reports whether e is a known effect.
func (e Effect) Valid() bool { return e == Allow || e == Deny || e == Ask }

// Strictness orders effects for tie-breaks: allow < ask < deny.
func (e Effect) Strictness() int {
	switch e {
	case Allow:
		return 0
	case Ask:
		return 1
	}
	return 2
}

type Rule struct {
	ID      string `json:"id,omitempty"`
	Method  string `json:"method"` // GET POST PUT PATCH DELETE or *
	Pattern string `json:"pattern"`
	Effect  Effect `json:"effect"`
	// Purpose says in plain words what the rule is for. It never affects a
	// decision. PurposeBy names the agent that wrote it ('' = the user).
	Purpose   string `json:"purpose,omitempty"`
	PurposeBy string `json:"purpose_by,omitempty"`
}

// ValidatePattern checks pattern syntax.
func ValidatePattern(p string) error {
	if p == "" || p[0] != '/' {
		return errors.New("pattern must start with /")
	}
	segs := Segments(p)
	for i, s := range segs {
		if s == "**" && i != len(segs)-1 {
			return errors.New("** is only allowed as the last segment")
		}
		if strings.Contains(s, "**") && s != "**" || strings.ContainsAny(s, "?#\\ ") {
			return fmt.Errorf("bad segment %q", s)
		}
	}
	return nil
}

// Literal reports whether a canonical path can be a rule pattern that
// matches only itself: every segment is literal.
func Literal(p string) bool {
	if ValidatePattern(p) != nil {
		return false
	}
	for _, s := range Segments(p) {
		if segKind(s) != kLit {
			return false
		}
	}
	return true
}

const (
	kGlob  = 1
	kParam = 2
	kLit   = 3
)

func segKind(s string) int {
	switch {
	case s == "**":
		return kGlob
	case s == "*" || (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")):
		return kParam
	}
	return kLit
}

// match reports whether pattern matches the path segments and returns the
// specificity vector (one kind per pattern segment).
func match(pattern, path []string, fold bool) ([]int, bool) {
	spec := make([]int, 0, len(pattern))
	for i, ps := range pattern {
		k := segKind(ps)
		if k == kGlob {
			return append(spec, k), true
		}
		if i >= len(path) {
			return nil, false
		}
		if k == kLit {
			a, b := ps, path[i]
			if fold {
				a, b = strings.ToLower(a), strings.ToLower(b)
			}
			if a != b {
				return nil, false
			}
		}
		spec = append(spec, k)
	}
	return spec, len(pattern) == len(path)
}

// cmp returns >0 if a is more specific than b.
func cmp(a, b []int, am, bm string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	if (am == "*") != (bm == "*") {
		if am == "*" {
			return -1
		}
		return 1
	}
	return 0
}

// Decide returns the winning rule, or nil (default deny).
func Decide(rs []Rule, method, canonPath string, caseInsensitive bool) *Rule {
	segs := Segments(canonPath)
	var best *Rule
	var bestSpec []int
	for i := range rs {
		r := &rs[i]
		if r.Method != "*" && r.Method != method {
			continue
		}
		spec, ok := match(Segments(r.Pattern), segs, caseInsensitive)
		if !ok {
			continue
		}
		if best == nil {
			best, bestSpec = r, spec
			continue
		}
		c := cmp(spec, bestSpec, r.Method, best.Method)
		if c > 0 || (c == 0 && r.Effect.Strictness() > best.Effect.Strictness()) {
			best, bestSpec = r, spec
		}
	}
	return best
}

// segEq reports whether one pattern segment matches one path segment.
func segEq(ps, s string, fold bool) bool {
	switch segKind(ps) {
	case kParam:
		return true
	case kGlob:
		return false
	}
	if fold {
		return strings.EqualFold(ps, s)
	}
	return ps == s
}

func segsEq(pattern, path []string, fold bool) bool {
	if len(pattern) != len(path) {
		return false
	}
	for i := range pattern {
		if !segEq(pattern[i], path[i], fold) {
			return false
		}
	}
	return true
}

// Spans finds the one-segment placeholder ({name} or *) that would make
// pattern match path if it could match several segments, as agents often
// expect (/raw/{filename} for /raw/dir/a.stl). It returns that segment's
// index, preferring the last, or -1. It explains a miss; it never matches.
func Spans(pattern, path string, fold bool) int {
	ps, ss := Segments(pattern), Segments(path)
	extra := len(ss) - len(ps)
	if extra <= 0 {
		return -1
	}
	for i := len(ps) - 1; i >= 0; i-- {
		if segKind(ps[i]) != kParam {
			continue
		}
		if segsEq(ps[:i], ss[:i], fold) && segsEq(ps[i+1:], ss[i+extra+1:], fold) {
			return i
		}
	}
	return -1
}

// LiteralPrefix returns how many leading segments pattern and path share
// (placeholders count as shared), provided the pattern's literal start
// (up to its first placeholder; at least one segment) is a prefix of a
// longer path; otherwise 0. It ranks near misses for hints.
func LiteralPrefix(pattern, path string, fold bool) int {
	ps, ss := Segments(pattern), Segments(path)
	lit := 0
	for lit < len(ps) && segKind(ps[lit]) == kLit {
		lit++
	}
	if lit == 0 || lit >= len(ss) || !segsEq(ps[:lit], ss[:lit], fold) {
		return 0
	}
	n := lit
	for n < len(ps) && n < len(ss) && segEq(ps[n], ss[n], fold) {
		n++
	}
	return n
}
