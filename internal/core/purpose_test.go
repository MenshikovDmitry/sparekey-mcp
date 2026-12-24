package core

import (
	"context"
	"strings"
	"testing"
	"time"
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

// Deny keeps nothing, and a decline an older release stored doesn't block
// the path either: the agent may suggest it again.
func TestSuggestIgnoresOldDeclines(t *testing.T) {
	e, a, _ := keyRig(t)
	ctx := WithKey(context.Background(), "k2")
	e.S.DB.Exec(`INSERT INTO declined(service_id,method,path,at) VALUES(?,?,?,?)`, a.ID, "DELETE", "/items/{id}", time.Now().UnixMilli())
	res, err := e.Suggest(ctx, "agent", SuggestInput{Service: "api", Paths: []SuggestItem{{Method: "DELETE", Path: "/items/{id}"}}})
	if err != nil || res.Pending != 1 || len(res.Skipped) != 0 {
		t.Fatalf("old decline still blocks: %+v %v", res, err)
	}
	if strings.Contains(res.Message, "declin") {
		t.Fatalf("message still speaks of declines: %s", res.Message)
	}
}
