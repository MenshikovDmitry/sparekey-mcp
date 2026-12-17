package core

import (
	"context"
	"strings"
	"testing"
)

// An agent's purpose is kept with its suggestion, tidied and capped, for
// paths and for proposed services and their paths.
func TestSuggestPurpose(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := WithKey(context.Background(), "k2")
	long := strings.Repeat("x", 300)
	if _, err := e.Suggest(ctx, "agent", SuggestInput{Service: "api", Paths: []SuggestItem{
		{Method: "POST", Path: "/items", Purpose: "add the\nweekly   list"},
		{Method: "DELETE", Path: "/items/{id}", Purpose: long}}}); err != nil {
		t.Fatal(err)
	}
	l, _ := e.S.SuggestedList(a.ID)
	got := map[string]string{}
	for _, x := range l {
		got[x.Method] = x.Purpose
	}
	if got["POST"] != "add the weekly list" || len([]rune(got["DELETE"])) != 200 {
		t.Fatalf("purposes: %q", got)
	}

	if _, err := e.SuggestService(ctx, "agent", ServiceSuggestInput{Name: "models", BaseURL: "https://models.example.com/api", Purpose: "tag new\tuploads",
		Paths: []SuggestItem{{Method: "GET", Path: "/models", Purpose: "list models"}}}); err != nil {
		t.Fatal(err)
	}
	ps, _ := e.S.SuggestedServices(Owner(ctx))
	if len(ps) != 1 || ps[0].Purpose != "tag new uploads" || len(ps[0].Paths) != 1 || ps[0].Paths[0].Purpose != "list models" {
		t.Fatalf("service proposal: %+v", ps)
	}
}
