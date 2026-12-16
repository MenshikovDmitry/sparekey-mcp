package mcpsrv

import (
	"strings"
	"testing"

	"sparekey-mcp/internal/core"
)

func TestGroupOps(t *testing.T) {
	ops := []core.AllowedOp{
		{Method: "GET", Path: "/v1/transactions"},
		{Method: "GET", Path: "/v1/accounts"},
		{Method: "GET", Path: "/v1/accounts/{id}"},
		{Method: "GET", Path: "/v1/budgets"},
		{Method: "GET", Path: "/v1/bills"},
		{Method: "GET", Path: "/v1/tags"},
		{Method: "GET", Path: "/v1/tags"}, // duplicate: ignored
		{Method: "POST", Path: "/v1/transactions"},
		{Method: "post", Path: "/v1/accounts"}, // lower-case folds to POST
		{Method: "PATCH", Path: "/v1/x"},       // a non-standard method still shows
	}
	lines := groupOps(ops, false)
	got := map[string]string{}
	var order []string
	for _, l := range lines {
		got[l.method] = l.text
		order = append(order, l.method)
	}
	// The four standard methods always appear, in order, before any extra.
	if strings.Join(order, ",") != "GET,POST,PUT,DELETE,PATCH" {
		t.Fatalf("method order: %v", order)
	}
	// GET has 6 distinct paths: 5 shown, "+1 more".
	if !strings.HasPrefix(got["GET"], "/v1/transactions, /v1/accounts, /v1/accounts/{id}, /v1/budgets, /v1/bills") || !strings.HasSuffix(got["GET"], "+1 more") {
		t.Fatalf("GET line: %q", got["GET"])
	}
	if got["POST"] != "/v1/transactions, /v1/accounts" {
		t.Fatalf("POST line: %q", got["POST"])
	}
	if got["PUT"] != "none" || got["DELETE"] != "none" {
		t.Fatalf("empty methods: PUT=%q DELETE=%q", got["PUT"], got["DELETE"])
	}
	if got["PATCH"] != "/v1/x" {
		t.Fatalf("PATCH line: %q", got["PATCH"])
	}
}

func TestGroupOpsEmpty(t *testing.T) {
	lines := groupOps(nil, false)
	if len(lines) != 4 {
		t.Fatalf("want 4 standard methods, got %d", len(lines))
	}
	for _, l := range lines {
		if l.text != "none" {
			t.Fatalf("%s should be none, got %q", l.method, l.text)
		}
	}
}

func TestGroupOpsWildcardMethod(t *testing.T) {
	ops := []core.AllowedOp{{Method: "*", Path: "/notes/**"}}
	for _, ro := range []bool{false, true} {
		got := map[string]string{}
		for _, l := range groupOps(ops, ro) {
			got[l.method] = l.text
		}
		for _, m := range stdMethods {
			want := "/notes/**"
			if ro && m != "GET" {
				want = "none"
			}
			if got[m] != want {
				t.Fatalf("readOnly=%v %s: got %q, want %q", ro, m, got[m], want)
			}
		}
	}
}
