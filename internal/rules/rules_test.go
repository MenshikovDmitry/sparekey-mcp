package rules

import "testing"

func TestCanonicalRejects(t *testing.T) {
	bad := []string{
		"v1/x", "/a/../b", "/a/./b", "/a//b", "/a/%2e%2e/b", "/a/%2E%2E/b", "/a%2fb", "/a%2Fb",
		"/a%5cb", "/a\\b", "/a;x=1", "/a?b=1", "/a#x", "/a b", "/a/\x00", "/a/%00", "/a%252e",
		"/caf\xc3\xa9", "/a/%zz", "/a/%2", "/..", "/.",
	}
	for _, p := range bad {
		if _, err := Canonical(p); err == nil {
			t.Errorf("expected reject %q", p)
		}
	}
	good := []string{"/", "/v1/notes", "/v1/notes/42", "/repos/o/r/contents/my%20file.txt", "/a/"}
	for _, p := range good {
		if _, err := Canonical(p); err != nil {
			t.Errorf("expected ok %q: %v", p, err)
		}
	}
}

func eff(r *Rule) string {
	if r == nil {
		return "default-deny"
	}
	return string(r.Effect)
}

func TestDecide(t *testing.T) {
	rs := []Rule{
		{Method: "*", Pattern: "/**", Effect: Deny},
		{Method: "GET", Pattern: "/notes/**", Effect: Allow},
		{Method: "DELETE", Pattern: "/notes/{id}", Effect: Deny},
		{Method: "*", Pattern: "/notes/{id}", Effect: Allow},
		{Method: "GET", Pattern: "/notes/secret", Effect: Deny},
		{Method: "POST", Pattern: "/notes", Effect: Allow},
		{Method: "GET", Pattern: "/_apis/admin/**", Effect: Deny},
		{Method: "GET", Pattern: "/_apis/**", Effect: Allow},
	}
	cases := []struct{ m, p, want string }{
		{"GET", "/notes", "allow"},
		{"GET", "/notes/", "allow"},
		{"GET", "/notes/5", "allow"},
		{"PUT", "/notes/5", "allow"},
		{"DELETE", "/notes/5", "deny"},   // exact method beats * at equal specificity
		{"GET", "/notes/secret", "deny"}, // literal beats param
		{"GET", "/notes/5/history", "allow"},
		{"POST", "/notes", "allow"},
		{"POST", "/notes/5/x", "deny"},
		{"GET", "/admin", "deny"},
		{"GET", "/_apis/admin/users", "deny"},
	}
	for _, c := range cases {
		if got := eff(Decide(rs, c.m, c.p, false)); got != c.want {
			t.Errorf("%s %s = %s, want %s", c.m, c.p, got, c.want)
		}
	}
	// case-insensitive upstream (ASP.NET / Azure DevOps): upper-case must not bypass deny
	if got := eff(Decide(rs, "GET", "/_APIS/Admin/users", true)); got != "deny" {
		t.Errorf("case fold bypass: %s", got)
	}
	if got := eff(Decide(nil, "GET", "/x", false)); got != "default-deny" {
		t.Error("no rules must deny")
	}
	// tie: same pattern and method, allow and deny -> deny
	tie := []Rule{{Method: "GET", Pattern: "/a", Effect: Allow}, {Method: "GET", Pattern: "/a", Effect: Deny}}
	if eff(Decide(tie, "GET", "/a", false)) != "deny" {
		t.Error("tie must deny")
	}
}

func TestCanonicalRejectsEncodedUnreserved(t *testing.T) {
	for _, p := range []string{"/repos/x/%73ecret", "/a/%41", "/a/%7E"} {
		if _, err := Canonical(p); err == nil {
			t.Errorf("%s should be rejected", p)
		}
	}
	if _, err := Canonical("/a/b%20c"); err != nil {
		t.Errorf("encoded space should pass: %v", err)
	}
}

func TestDecideAsk(t *testing.T) {
	rs := []Rule{
		{Method: "*", Pattern: "/**", Effect: Allow},
		{Method: "DELETE", Pattern: "/assets/**", Effect: Ask},
		{Method: "DELETE", Pattern: "/assets/locked", Effect: Deny},
		{Method: "*", Pattern: "/tie", Effect: Allow},
		{Method: "*", Pattern: "/tie", Effect: Ask},
		{Method: "*", Pattern: "/tie2", Effect: Ask},
		{Method: "*", Pattern: "/tie2", Effect: Deny},
	}
	cases := []struct{ m, p, want string }{
		{"GET", "/assets/1", "allow"},
		{"DELETE", "/assets/1", "ask"},
		{"DELETE", "/assets/locked", "deny"},
		{"GET", "/tie", "ask"},   // ask beats allow on a full tie
		{"GET", "/tie2", "deny"}, // deny beats ask
	}
	for _, c := range cases {
		if got := eff(Decide(rs, c.m, c.p, false)); got != c.want {
			t.Errorf("%s %s = %s, want %s", c.m, c.p, got, c.want)
		}
	}
	if !Ask.Valid() || Effect("maybe").Valid() {
		t.Error("Valid")
	}
}

func TestSpans(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          int
	}{
		{"/raw/{filename}", "/raw/files/x.stl", 1},
		{"/raw/*", "/raw/a/b/c", 1},
		{"/raw/{filename}", "/raw/x.stl", -1}, // matches already
		{"/users/{id}/files/{name}", "/users/1/files/a/b", 3},
		{"/repos/{repo}/issues", "/repos/a/b/issues", 1},
		{"/repos/{repo}/issues", "/repos/a/b/pulls", -1},
		{"/raw/files", "/raw/files/x", -1},
		{"/raw/**", "/raw/a/b", -1},
		{"/RAW/{f}", "/raw/a/b", -1},
	}
	for _, c := range cases {
		if got := Spans(c.pattern, c.path, false); got != c.want {
			t.Errorf("Spans(%s, %s) = %d, want %d", c.pattern, c.path, got, c.want)
		}
	}
	if Spans("/RAW/{f}", "/raw/a/b", true) != 1 {
		t.Error("fold")
	}
}

func TestLiteralPrefix(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          int
	}{
		{"/models/{id}/files", "/models/7/images", 2},
		{"/models/{id}", "/models", 0}, // path not longer than the literal start
		{"/models", "/models/7", 1},
		{"/api/v1/models", "/api/v1/users", 0},
		{"/{x}/a", "/b/a", 0},
		{"/a/b/c", "/a/b/c/d", 3},
	}
	for _, c := range cases {
		if got := LiteralPrefix(c.pattern, c.path, false); got != c.want {
			t.Errorf("LiteralPrefix(%s, %s) = %d, want %d", c.pattern, c.path, got, c.want)
		}
	}
}
