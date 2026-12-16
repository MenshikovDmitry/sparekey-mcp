// Package clients holds how each MCP client connects to sparekey. One JSON
// file feeds the static quick start (docs/quickstart.md), the admin
// "Connect a client" panel and the /setup page on the MCP listener.
package clients

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"strings"
	"text/template"
)

//go:embed clients.json
var raw []byte

//go:embed quickstart.md.tmpl
var tmpl string

// ExampleURL stands in for the instance URL in the static docs.
const ExampleURL = "https://sparekey.example.com/mcp"

type Snippet struct {
	Auth string `json:"auth"` // "oauth" or "key"
	Text string `json:"text"`
	Lang string `json:"lang"`
	Code string `json:"code"`
}

type Client struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Kind     string    `json:"kind"` // "hosted": connects from the vendor's cloud
	Auth     []string  `json:"auth"`
	KeyName  string    `json:"key_name,omitempty"`
	Where    string    `json:"where,omitempty"`
	Intro    string    `json:"intro,omitempty"`
	Install  string    `json:"install,omitempty"` // "cursor" or "vscode": the panel offers a link for the OAuth config
	Snippets []Snippet `json:"snippets"`
	Check    string    `json:"check,omitempty"`
	Notes    []string  `json:"notes,omitempty"`
	Docs     string    `json:"docs,omitempty"`
	Panel    *bool     `json:"panel,omitempty"` // false: docs only
}

type Other struct {
	Name  string `json:"name"`
	Where string `json:"where"`
	Code  string `json:"code"`
}

type File struct {
	Checked string   `json:"checked"`
	Clients []Client `json:"clients"`
	Others  []Other  `json:"others"`
}

// Load returns the client list with url in place of {{URL}}.
func Load(url string) (*File, error) {
	var f File
	if err := json.Unmarshal(bytes.ReplaceAll(raw, []byte("{{URL}}"), []byte(jsonEsc(url))), &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// Raw is the list with {{URL}} left in, for the admin panel's address picker.
func Raw() []byte { return raw }

func jsonEsc(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// Page is what the quick start template gets.
type Page struct {
	*File
	URL      string
	Instance bool // served by a running sparekey, not the docs in the repo
	OAuth    bool // that instance offers OAuth sign-in
	Metadata string
}

// Markdown renders the quick start for url. For the static docs, pass
// ExampleURL and instance false.
func Markdown(p Page) (string, error) {
	f, err := Load(p.URL)
	if err != nil {
		return "", err
	}
	p.File = f
	t, err := template.New("q").Funcs(template.FuncMap{
		"has":   func(xs []string, x string) bool { return strings.Contains(","+strings.Join(xs, ",")+",", ","+x+",") },
		"pipes": func(s string) string { return strings.ReplaceAll(s, "|", `\|`) },
	}).Parse(tmpl)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.Execute(&b, p); err != nil {
		return "", err
	}
	return b.String(), nil
}
