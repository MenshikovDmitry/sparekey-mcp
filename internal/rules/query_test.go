package rules

import "testing"

func TestQueryPatternValidate(t *testing.T) {
	ok := []string{"/entry.cgi?api=SYNO.FileStation.List&method=list", "/x?a=*", "/x/*?v=1,2", "/x/**?a=b"}
	for _, p := range ok {
		if err := ValidatePattern(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	bad := []string{"/x?", "/x?a", "/x?a=", "/x?=1", "/x?a=1&a=2", "/x?a=1&A=2", "/x?a=b c", "/x?a=%41", "/x?a=1&", "/x?a=b/c",
		"/x?a=1&b=1&c=1&d=1&e=1&f=1&g=1&h=1&i=1", "/x?*=1"}
	for _, p := range bad {
		if ValidatePattern(p) == nil {
			t.Errorf("%s: accepted", p)
		}
	}
	if Literal("/x?a=1") {
		t.Error("a pattern with conditions is no path")
	}
}

func TestQueryDecide(t *testing.T) {
	rs := []Rule{
		{Method: "GET", Pattern: "/webapi/entry.cgi", Effect: Deny},
		{Method: "GET", Pattern: "/webapi/entry.cgi?api=SYNO.FileStation.List&method=list", Effect: Allow},
		{Method: "GET", Pattern: "/webapi/entry.cgi?api=SYNO.FileStation.List", Effect: Ask},
		{Method: "GET", Pattern: "/webapi/entry.cgi?api=SYNO.Core.System&method=*", Effect: Allow},
	}
	cases := []struct {
		path string
		want Effect
	}{
		{"/webapi/entry.cgi?api=SYNO.FileStation.List&method=list&version=2", Allow}, // more conditions win
		{"/webapi/entry.cgi?api=SYNO.FileStation.List&method=delete", Ask},
		{"/webapi/entry.cgi?api=SYNO.FileStation.List&method=list&method=delete", Ask}, // a repeated name meets no condition on it
		{"/webapi/entry.cgi?api=SYNO.FileStation.List&method=list&Method=delete", Ask}, // nor does another spelling
		{"/webapi/entry.cgi?api=SYNO.FileStation.List&method=List", Ask},               // values are exact
		{"/webapi/entry.cgi?api=SYNO.Core.System&method=info", Allow},
		{"/webapi/entry.cgi?api=SYNO.Core.System", Deny}, // * still needs the name once
		{"/webapi/entry.cgi", Deny},
		{"/webapi/entry.cgi?API=SYNO.FileStation.List&method=list", Deny},
	}
	for _, c := range cases {
		d := Decide(rs, "GET", c.path, false)
		got := Deny
		if d != nil {
			got = d.Effect
		}
		if got != c.want {
			t.Errorf("%s: got %s (%+v), want %s", c.path, got, d, c.want)
		}
	}
	// An exact value beats * with the same names.
	w := []Rule{{Method: "GET", Pattern: "/e?m=*", Effect: Ask}, {Method: "GET", Pattern: "/e?m=list", Effect: Allow}}
	if d := Decide(w, "GET", "/e?m=list", false); d == nil || d.Effect != Allow {
		t.Errorf("exact vs *: %+v", d)
	}
	// A path-only rule stays as it was for calls with any query.
	if d := Decide([]Rule{{Method: "GET", Pattern: "/items/*", Effect: Allow}}, "GET", "/items/1?a=1", false); d == nil {
		t.Error("query broke a plain rule")
	}
	// A suggestion's own pattern decides as a path with that query.
	if d := Decide(rs, "GET", "/webapi/entry.cgi?api=SYNO.FileStation.List&method=list", false); d == nil || d.Effect != Allow {
		t.Errorf("pattern as path: %+v", d)
	}
}

func TestBodyNames(t *testing.T) {
	cs := []Cond{{"api", "x"}, {"method", "list"}}
	hit := []string{`api=SYNO.Foo`, `a=1&method=delete`, `{"method":"delete"}`, `{"a":{"API" : 1}}`, `x=1&api[]=2`}
	for _, b := range hit {
		if BodyNames([]byte(b), cs) == "" {
			t.Errorf("%s: missed", b)
		}
	}
	miss := []string{``, `{"apikey":"1"}`, `myapi=1`, `{"methods":[1]}`, `x=api`}
	for _, b := range miss {
		if n := BodyNames([]byte(b), cs); n != "" {
			t.Errorf("%s: flagged %s", b, n)
		}
	}
}
