// Package rules canonicalises request paths and decides allow/deny.
//
// Pattern syntax (relative to the service base URL):
//
//	/notes             literal segments
//	/notes/{id}        {name} or * matches exactly one segment
//	/notes/**          ** (last segment only) matches zero or more segments
//	/entry.cgi?api=X&method=list
//	                   query conditions: each name must be sent exactly once
//	                   with that value (* = any value); for APIs that pick
//	                   the operation by query parameter (Synology DSM)
//
// Decision: default deny. Among matching rules the most specific wins,
// compared segment by segment from the left (literal > one-segment > **),
// then the longer pattern, then more query conditions (then more of them
// with an exact value), then an exact
// method over "*". On a full tie
// the stricter effect wins: deny, then ask, then allow.
//
// Ask is allow with a person in the loop: the call waits until the owner
// approves it in the admin UI.
package rules

import (
	"errors"
	"fmt"
	"net/url"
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
	p, _ = Split(p) // a pattern's query conditions are not segments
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

// Cond is one query condition of a pattern: Name sent exactly once with
// Value ("*" = any value).
type Cond struct{ Name, Value string }

// MaxConds caps query conditions per pattern.
const MaxConds = 8

// Split separates a pattern (or a path the core joined with its query)
// into the path part and the raw query after "?".
func Split(p string) (path, query string) {
	path, query, _ = strings.Cut(p, "?")
	return path, query
}

// Conds parses a pattern's query conditions (nil without "?"). It assumes
// a valid pattern; ValidatePattern reports errors.
func Conds(pattern string) []Cond {
	_, q := Split(pattern)
	if q == "" {
		return nil
	}
	var out []Cond
	for _, kv := range strings.Split(q, "&") {
		k, v, _ := strings.Cut(kv, "=")
		out = append(out, Cond{k, v})
	}
	return out
}

// condChar: what a query condition name or value may hold. Plain
// characters only, so the condition reads the same as what is sent.
func condChar(c byte) bool {
	return isUnreserved(c) || c == ':' || c == ','
}

func validConds(q string) error {
	parts := strings.Split(q, "&")
	if len(parts) > MaxConds {
		return fmt.Errorf("at most %d query conditions", MaxConds)
	}
	seen := map[string]bool{}
	for _, kv := range parts {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" || v == "" {
			return fmt.Errorf("query condition %q must be name=value (value * = any)", kv)
		}
		for _, s := range []string{k, v} {
			if s == "*" && s == v {
				continue
			}
			for i := 0; i < len(s); i++ {
				if !condChar(s[i]) {
					return fmt.Errorf("query condition %q: use letters, digits and - . _ ~ : , only", kv)
				}
			}
		}
		if seen[strings.ToLower(k)] {
			return fmt.Errorf("query condition %q is listed twice", k)
		}
		seen[strings.ToLower(k)] = true
	}
	return nil
}

// condWeight ranks query conditions: more of them first, then more with
// an exact value (method=list beats method=*).
func condWeight(cs []Cond) int {
	w := len(cs) * (MaxConds + 1)
	for _, c := range cs {
		if c.Value != "*" {
			w++
		}
	}
	return w
}

// condsMatch reports whether the query meets every condition. A name must
// be sent exactly once, and no other spelling of it (API vs api) may be
// sent, since some servers fold names and would read the other one.
func condsMatch(cs []Cond, q url.Values) bool {
	for _, c := range cs {
		vs := q[c.Name]
		if len(vs) != 1 || (c.Value != "*" && vs[0] != c.Value) {
			return false
		}
		for k := range q {
			if k != c.Name && strings.EqualFold(k, c.Name) {
				return false
			}
		}
	}
	return true
}

// BodyNames reports whether a request body seems to set a query
// condition's name itself (form, JSON or multipart field), which servers
// such as PHP read in place of the query. Conservative: it errs on yes.
func BodyNames(body []byte, cs []Cond) string {
	if len(body) == 0 {
		return ""
	}
	low := strings.ToLower(string(body))
	for _, c := range cs {
		k := strings.ToLower(c.Name)
		for i := 0; ; {
			j := strings.Index(low[i:], k)
			if j < 0 {
				break
			}
			j += i
			before := byte(' ')
			if j > 0 {
				before = low[j-1]
			}
			after := byte(0)
			if e := j + len(k); e < len(low) {
				after = low[e]
			}
			if !(isUnreserved(before) && before != '~') && (after == '=' || after == '"' || after == '\'' || after == ':' || after == '[') {
				return c.Name
			}
			i = j + 1
		}
	}
	return ""
}

// ValidatePattern checks pattern syntax.
func ValidatePattern(p string) error {
	if p == "" || p[0] != '/' {
		return errors.New("pattern must start with /")
	}
	p, q, hasQ := strings.Cut(p, "?")
	if hasQ {
		if err := validConds(q); err != nil {
			return err
		}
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
	if strings.Contains(p, "?") || ValidatePattern(p) != nil {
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

// cmp returns >0 if a is more specific than b (ac, bc: query conditions).
func cmp(a, b []int, am, bm string, ac, bc int) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] - b[i]
		}
	}
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	if ac != bc {
		return ac - bc
	}
	if (am == "*") != (bm == "*") {
		if am == "*" {
			return -1
		}
		return 1
	}
	return 0
}

// Decide returns the winning rule, or nil (default deny). canonPath may
// carry the call's query after "?" (as url.Values.Encode writes it); rules
// with query conditions match only when it meets them.
func Decide(rs []Rule, method, canonPath string, caseInsensitive bool) *Rule {
	path, rawQ := Split(canonPath)
	segs := Segments(path)
	var q url.Values
	var best *Rule
	var bestSpec []int
	bestConds := 0
	for i := range rs {
		r := &rs[i]
		if r.Method != "*" && r.Method != method {
			continue
		}
		rp, _ := Split(r.Pattern)
		spec, ok := match(Segments(rp), segs, caseInsensitive)
		if !ok {
			continue
		}
		cs := Conds(r.Pattern)
		cw := condWeight(cs)
		if len(cs) > 0 {
			if q == nil {
				q, _ = url.ParseQuery(rawQ)
				if q == nil {
					q = url.Values{}
				}
			}
			if !condsMatch(cs, q) {
				continue
			}
		}
		if best == nil {
			best, bestSpec, bestConds = r, spec, cw
			continue
		}
		c := cmp(spec, bestSpec, r.Method, best.Method, cw, bestConds)
		if c > 0 || (c == 0 && r.Effect.Strictness() > best.Effect.Strictness()) {
			best, bestSpec, bestConds = r, spec, cw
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
