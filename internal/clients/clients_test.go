package clients

import (
	"encoding/json"
	"flag"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

//go:generate go test -run TestQuickstartUpToDate -update

var update = flag.Bool("update", false, "rewrite docs/quickstart.md")

const docPath = "../../docs/quickstart.md"

func TestQuickstartUpToDate(t *testing.T) {
	md, err := Markdown(Page{URL: ExampleURL})
	if err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(docPath, []byte(md), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(docPath)
	if err != nil || string(got) != md {
		t.Fatal("docs/quickstart.md is stale: run go generate ./internal/clients")
	}
}

func TestLoad(t *testing.T) {
	f, err := Load(`https://x.example/mcp"q`)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, c := range f.Clients {
		if seen[c.ID] || c.Name == "" || len(c.Snippets) == 0 || (c.Kind != "hosted" && c.Kind != "local") {
			t.Fatalf("bad client %+v", c)
		}
		seen[c.ID] = true
		for _, s := range c.Snippets {
			if s.Auth != "oauth" && s.Auth != "key" {
				t.Fatalf("%s: auth %q", c.ID, s.Auth)
			}
			// a URL with a quote stays inside the JSON string
			if strings.Contains(s.Code, "{{URL}}") {
				t.Fatalf("%s: placeholder left", c.ID)
			}
			// snippets reference a variable; a raw key only ever appears as the kh_... placeholder
			if strings.Contains(s.Code, "kh_") && !strings.Contains(s.Code, "kh_...") {
				t.Fatalf("%s: key-looking text", c.ID)
			}
		}
	}
	for _, id := range []string{"claude-ai", "chatgpt", "claude-code", "codex", "cursor", "vscode", "claude-desktop-config", "other"} {
		if !seen[id] {
			t.Fatalf("missing %s", id)
		}
	}
}

func TestInstancePage(t *testing.T) {
	md, err := Markdown(Page{URL: "https://keys.example.net/mcp", Instance: true, OAuth: true, Metadata: "https://keys.example.net/.well-known/oauth-protected-resource"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(md, ExampleURL) || !strings.Contains(md, "claude mcp add --transport http sparekey https://keys.example.net/mcp") || strings.HasPrefix(md, "---") {
		t.Fatal(md[:400])
	}
}

func TestSetupHandler(t *testing.T) {
	h := Setup("https://keys.example.net/mcp", "")
	for _, p := range []string{"/setup", "/setup.json"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		b := rec.Body.String()
		if rec.Code != 200 || rec.Header().Get("X-Robots-Tag") != "noindex" || !strings.Contains(b, "https://keys.example.net/mcp") {
			t.Fatalf("%s: %d %v", p, rec.Code, rec.Header())
		}
		if !strings.Contains(b, "agent keys only") && p == "/setup" {
			t.Fatal("OAuth off not said")
		}
	}
	// with no configured URL it uses the request's host
	rec := httptest.NewRecorder()
	Setup("", "").ServeHTTP(rec, httptest.NewRequest("GET", "http://localhost:8080/setup.json", nil))
	var v struct {
		URL string `json:"mcp_url"`
	}
	if json.Unmarshal(rec.Body.Bytes(), &v); v.URL != "http://localhost:8080/mcp" {
		t.Fatal(v.URL)
	}
}
