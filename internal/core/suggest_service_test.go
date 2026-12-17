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
	} {
		if _, err := e.SuggestService(ctx, "agent", in); !errors.As(err, &d) {
			t.Errorf("accepted %+v", in)
		}
	}
	if err := e.S.SaveService(&store.Service{Name: "notes", BaseURL: "https://n.example", AuthType: "none"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.SuggestService(ctx, "agent", ServiceSuggestInput{Name: "notes", BaseURL: "https://n.example"}); !errors.As(err, &d) || !strings.Contains(d.Msg, "already exists") {
		t.Fatalf("existing name: %v", err)
	}
}
