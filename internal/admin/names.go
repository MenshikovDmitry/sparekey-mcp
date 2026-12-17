package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"sparekey-mcp/internal/store"
)

// readName reads {"name": "..."} for a rename. Empty is allowed only where
// it means "back to the default".
func readName(r *http.Request, allowEmpty bool) (string, error) {
	var in struct{ Name string }
	if err := readJSON(r, &in); err != nil {
		return "", err
	}
	n := strings.Join(strings.Fields(in.Name), " ")
	if strings.ContainsFunc(n, func(c rune) bool { return c < 0x20 || c == 0x7f }) {
		return "", errors.New("name has control characters")
	}
	if (n == "" && !allowEmpty) || utf8.RuneCountInString(n) > 60 {
		return "", errors.New("name required (max 60 chars)")
	}
	return n, nil
}

func (s *Server) renameKey(w http.ResponseWriter, r *http.Request) {
	n, err := readName(r, false)
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.E.S.RenameKey(s.owner(r), r.PathValue("key"), n); err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": n})
}

// renameGrant names a connected app; an empty name goes back to the name the
// app registered with.
func (s *Server) renameGrant(w http.ResponseWriter, r *http.Request) {
	n, err := readName(r, true)
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := s.E.S.RenameGrant(s.owner(r), r.PathValue("id"), n); err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "name": n})
}

// grantView is a connected app as the Access page shows it.
type grantView struct {
	*store.OAuthGrant
	App string `json:"app"` // a known client (claude, chatgpt, ...) or ""
}

// known clients, matched on the registered name or a redirect URI's host or
// scheme. Only for the icon: nothing is trusted on it.
var knownApps = []struct{ app, name, host string }{
	{"claude", "claude", "claude.ai"},
	{"claude", "anthropic", "claude.com"},
	{"chatgpt", "chatgpt", "chatgpt.com"},
	{"chatgpt", "openai", "openai.com"},
	{"cursor", "cursor", "cursor"},
	{"gemini", "gemini", "gemini.google.com"},
	{"perplexity", "perplexity", "perplexity.ai"},
	{"windsurf", "windsurf", "windsurf"},
	{"cline", "cline", "cline"},
	{"vscode", "visual studio code", "vscode"},
	{"vscode", "vscode", "vscode-insiders"},
}

func appOf(name string, redirects []string) string {
	ln := strings.ToLower(name)
	for _, k := range knownApps {
		if strings.Contains(ln, k.name) {
			return k.app
		}
	}
	for _, ru := range redirects {
		u, err := url.Parse(ru)
		if err != nil {
			continue
		}
		h := strings.ToLower(u.Hostname())
		for _, k := range knownApps {
			if h == k.host || strings.HasSuffix(h, "."+k.host) || strings.EqualFold(u.Scheme, k.host) {
				return k.app
			}
		}
	}
	return ""
}
