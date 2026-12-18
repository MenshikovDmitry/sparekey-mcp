package core

import (
	"regexp"
	"strings"
	"unicode"

	"sparekey-mcp/internal/store"
)

// An approval should read as what the call does ("Delete the 3D model
// Rabbit"), with the method and path as the detail. Two sources:
//
//   - the agent's summary: specific (it knows the name) but untrusted, so the
//     UI always labels it as the agent's words and shows the real call next to it;
//   - sparekey's own reading: the API spec's summary for the matching
//     operation, or a phrase built from the method and path. Generic, but it
//     can't be made to lie by the agent.

// SummaryMax is the longest agent summary kept.
const SummaryMax = 120

// CleanSummary tidies an agent's summary for display: one line, no control,
// invisible or direction-changing characters, at most SummaryMax characters.
func CleanSummary(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r):
			return ' '
		case unicode.Is(unicode.Cf, r): // zero-width and bidi controls: they can reorder or hide text
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > SummaryMax {
		s = strings.TrimSpace(string(r[:SummaryMax-1])) + "…"
	}
	return s
}

// Where sparekey's own description of a call came from.
const (
	FromSpec = "api_docs" // the operation's summary in the imported API spec
	FromPath = "path"     // built from the method and path
)

// describe says what a call does in sparekey's own words.
func describe(svc *store.Service, m, p string) (string, string) {
	if op := specOp(svc, m, p); op != nil {
		if s := humanize(op.Summary); s != "" {
			return s, FromSpec
		}
	}
	return pathPhrase(m, p), FromPath
}

// specOp finds the spec operation whose path template matches p.
// A literal segment beats a {param} one, so /models/new wins over /models/{id}.
func specOp(svc *store.Service, m, p string) *store.Op {
	if svc == nil {
		return nil
	}
	segs := strings.Split(strings.Trim(p, "/"), "/")
	var best *store.Op
	bestLit := -1
	for i := range svc.Ops {
		op := &svc.Ops[i]
		if !strings.EqualFold(op.Method, m) {
			continue
		}
		ts := strings.Split(strings.Trim(op.Path, "/"), "/")
		if len(ts) != len(segs) {
			continue
		}
		lit, ok := 0, true
		for j, t := range ts {
			if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
				if segs[j] == "" {
					ok = false
					break
				}
				continue
			}
			if t != segs[j] {
				ok = false
				break
			}
			lit++
		}
		if ok && lit > bestLit {
			best, bestLit = op, lit
		}
	}
	return best
}

var camelBreak = regexp.MustCompile(`([a-z0-9])([A-Z])`)

// humanize turns a spec summary into a short sentence: operation ids like
// deleteModel or delete_model become "Delete model"; a trailing full stop goes.
func humanize(s string) string {
	s = CleanSummary(s)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, " ") {
		s = camelBreak.ReplaceAllString(s, "$1 $2")
		s = strings.NewReplacer("_", " ", "-", " ").Replace(s)
		s = strings.ToLower(strings.Join(strings.Fields(s), " "))
	}
	s = strings.TrimSuffix(s, ".")
	r := []rune(s)
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

var (
	digit   = regexp.MustCompile(`[0-9]`)
	idLike  = regexp.MustCompile(`^(?:[0-9]+|[0-9a-fA-F-]{16,}|[A-Za-z0-9_-]{6,})$`)
	noise   = map[string]bool{"api": true, "rest": true, "v1": true, "v2": true, "v3": true, "v4": true}
	verbFor = map[string]string{"DELETE": "Delete", "PUT": "Update", "PATCH": "Update", "POST": "Create"}
)

// isID guesses whether a path segment names one object rather than a kind:
// a number, a UUID or hash, or a token with digits in it.
func isID(s string) bool {
	return idLike.MatchString(s) && digit.MatchString(s)
}

// singular is a rough English singular, good enough for "models", "files",
// "entries" and "boxes".
func singular(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.HasSuffix(l, "ies") && len(l) > 4:
		return s[:len(s)-3] + "y"
	case strings.HasSuffix(l, "sses"), strings.HasSuffix(l, "xes"), strings.HasSuffix(l, "ches"), strings.HasSuffix(l, "shes"):
		return s[:len(s)-2]
	case strings.HasSuffix(l, "ss"), strings.HasSuffix(l, "us"):
		return s
	case strings.HasSuffix(l, "s") && len(l) > 2:
		return s[:len(s)-1]
	}
	return s
}

// an puts "a" or "an" before a noun phrase.
func an(s string) string {
	if s != "" && strings.ContainsRune("aeiou", rune(s[0])) {
		return "an " + s
	}
	return "a " + s
}

func words(s string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '_' || r == '-' || r == '.' }), " "))
}

// pathPhrase builds a plain description from the method and path:
// DELETE /models/jsu37 is "Delete a model", POST /models is "Create a
// model", POST /printer/print/start is "Run print start".
func pathPhrase(m, p string) string {
	var segs []string
	for _, s := range strings.Split(strings.Trim(p, "/"), "/") {
		if s != "" && !noise[strings.ToLower(s)] {
			segs = append(segs, s)
		}
	}
	verb, ok := verbFor[m]
	if !ok {
		verb = strings.ToUpper(m[:1]) + strings.ToLower(m[1:])
	}
	if len(segs) == 0 {
		return verb + " at the top level"
	}
	last := segs[len(segs)-1]
	switch {
	case isID(last) && len(segs) > 1:
		// one object: /models/jsu37 or /models/jsu37/files/9
		kind := an(words(singular(segs[len(segs)-2])))
		if m == "POST" {
			return "Send to " + kind
		}
		return verb + " " + kind
	case isID(last):
		if m == "POST" {
			return "Send to an item"
		}
		return verb + " an item"
	case m == "POST" && strings.HasSuffix(strings.ToLower(last), "s") && singular(last) != last:
		return "Create " + an(words(singular(last)))
	case m == "POST":
		// an action endpoint: /printer/print/start
		parts := []string{}
		for _, s := range segs[max(0, len(segs)-2):] {
			if !isID(s) {
				parts = append(parts, words(s))
			}
		}
		return "Run " + strings.Join(parts, " ")
	}
	return verb + " " + words(last)
}
