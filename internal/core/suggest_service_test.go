package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"sparekey-mcp/internal/store"
)

// A proposed service is inert: it creates no service, rule or credential,
// and refuses URLs that carry credentials or point nowhere sensible.
func TestSuggestService(t *testing.T) {
	e := testEngine(t)
	ctx := WithKey(context.Background(), "k1")
	res, err := e.SuggestService(ctx, "agent", ServiceSuggestInput{Name: " Gitea ", BaseURL: "https://git.example.com/api/v1/", AuthType: "Bearer",
		Note: "token under Settings\n> Applications", Paths: []SuggestItem{{"get", "/repos/{owner}/{repo}", "", ""}, {"GET", "/repos/{owner}/{repo}", "", ""}, {"GET", "/../x", "", ""}}})
	if err != nil || res.Status != "pending" || res.Paths != 1 || len(res.Skipped) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if svcs, _ := e.S.Services(""); len(svcs) != 0 {
		t.Fatal("a proposal created a service")
	}
	ps, _ := e.S.SuggestedServices("")
	if len(ps) != 1 || ps[0].Name != "gitea" || ps[0].BaseURL != "https://git.example.com/api/v1" || ps[0].AuthType != "bearer" || ps[0].KeyID != "k1" || strings.Contains(ps[0].Note, "\n") {
		t.Fatalf("stored: %+v", ps)
	}
	if res, _ := e.SuggestService(ctx, "agent", ServiceSuggestInput{Name: "gitea", BaseURL: "https://evil.example"}); res.Status != "pending" || res.Paths != 0 || res.ID == "" {
		t.Fatalf("again: %+v", res)
	}
	var d *Denied
	for _, in := range []ServiceSuggestInput{
		{Name: "a b", BaseURL: "https://x.example"},
		{Name: "x", BaseURL: "https://user:pass@x.example"},
		{Name: "x", BaseURL: "ftp://x.example"},
		{Name: "x", BaseURL: "/api"},
		{Name: "x", BaseURL: "https://x.example/?token=abc"},
		{Name: "x", BaseURL: "https://x.example/a b"},
		{Name: "x", BaseURL: "https://x.example", AuthType: "kerberos"},
		{Name: "x", BaseURL: "https://x.example", DocsURL: "javascript:alert(1)"},
		{Name: "x", BaseURL: "https://x.example", KeyURL: "javascript:alert(1)"},
		{Name: "x", BaseURL: "https://x.example", KeyURL: "https://u:p@x.example/keys"},
	} {
		if _, err := e.SuggestService(ctx, "agent", in); !errors.As(err, &d) {
			t.Errorf("accepted %+v", in)
		}
	}
	// Where to get the key: tidied text and a checked link, kept with the
	// other settings for the review form.
	if _, err := e.SuggestService(ctx, "agent", ServiceSuggestInput{Name: "forge", BaseURL: "https://forge.example/api",
		KeyHelp: "Settings >\n Applications > Generate token", KeyURL: "https://forge.example/user/settings/applications"}); err != nil {
		t.Fatal(err)
	}
	ps, _ = e.S.SuggestedServices("")
	for _, p := range ps {
		if p.Name == "forge" && (p.Settings == nil || p.Settings.KeyHelp != "Settings > Applications > Generate token" || p.Settings.KeyURL != "https://forge.example/user/settings/applications") {
			t.Fatalf("key help: %+v", p.Settings)
		}
	}
	if err := e.S.SaveService(&store.Service{Name: "notes", BaseURL: "https://n.example", AuthType: "none"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SuggestService(ctx, "agent", ServiceSuggestInput{Name: "notes", BaseURL: "https://n.example"}); !errors.As(err, &d) || !strings.Contains(d.Msg, "already exists") {
		t.Fatalf("existing name: %v", err)
	}
}

func TestLoopbackHost(t *testing.T) {
	for u, want := range map[string]bool{"http://127.0.0.1:9000": true, "http://localhost/api": true, "http://[::1]:80": true,
		"http://192.168.1.5:9000": false, "https://notes.example.com": false, "http://notes-api:9000": false} {
		if loopbackHost(u) != want {
			t.Errorf("%s: want %v", u, want)
		}
	}
}

// Proposing an existing name with another base URL says it can't change it;
// another host needs a new service.
func TestSuggestServiceExistingOtherURL(t *testing.T) {
	e := testEngine(t)
	e.S.SaveService(&store.Service{Name: "notes", BaseURL: "http://192.168.1.5:9000", AuthType: "bearer"})
	res, err := e.SuggestService(context.Background(), "agent", ServiceSuggestInput{Name: "notes", BaseURL: "http://192.168.1.6:9000"})
	if err != nil || res.Status != "created" || !strings.Contains(res.Message, "new service") {
		t.Fatalf("%+v %v", res, err)
	}
	res, _ = e.SuggestService(context.Background(), "agent", ServiceSuggestInput{Name: "notes", BaseURL: "http://192.168.1.5:9000/api"})
	if !strings.Contains(res.Message, "can't change it") || strings.Contains(res.Message, "new service") {
		t.Fatalf("same host, new path: %+v", res)
	}
	res, _ = e.SuggestService(context.Background(), "agent", ServiceSuggestInput{Name: "notes", BaseURL: "http://192.168.1.5:9000/"})
	if strings.Contains(res.Message, "can't change it") {
		t.Fatalf("same URL: %+v", res)
	}
}

// localhost is sparekey's own machine: refused up front, with the reason.
func TestSuggestServiceLoopback(t *testing.T) {
	e := testEngine(t)
	e.P.AllowLoopback = false
	for _, u := range []string{"http://127.0.0.1:9000", "http://localhost/api"} {
		_, err := e.SuggestService(context.Background(), "agent", ServiceSuggestInput{Name: "x", BaseURL: u})
		var d *Denied
		if !errors.As(err, &d) || !strings.Contains(d.Error(), "network") {
			t.Fatalf("%s: %v", u, err)
		}
	}
}
