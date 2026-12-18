package admin

import (
	"testing"

	"sparekey-mcp/internal/store"
)

func TestProposerGrant(t *testing.T) {
	gs := []*store.OAuthGrant{{ID: "01MA1ABCDEFG"}, {ID: "01MA1XYZQWER"}}
	label := func(name, grant string) string { return store.AgentLabel(name, store.GrantAgentID(grant)) }
	cases := []struct {
		agent string
		want  string
	}{
		{label("Claude", "01MA1ABCDEFG"), "01MA1ABCDEFG"},
		{label("Renamed since", "01MA1XYZQWER"), "01MA1XYZQWER"}, // the name part is ignored
		{label("Claude", "01MA1NOSUCH1"), ""},
		{"Claude", ""},
		{"Claude #abc", ""},
	}
	for _, c := range cases {
		if got := proposerGrant(c.agent, gs); got != c.want {
			t.Errorf("proposerGrant(%q) = %q, want %q", c.agent, got, c.want)
		}
	}
	// Two apps whose ids end alike: tick neither rather than guess.
	twins := []*store.OAuthGrant{{ID: "AAAAAA123456"}, {ID: "BBBBBB123456"}}
	if got := proposerGrant(label("x", "AAAAAA123456"), twins); got != "" {
		t.Errorf("ambiguous label matched %q", got)
	}
}
