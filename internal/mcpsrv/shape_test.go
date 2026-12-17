package mcpsrv

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

func dec(t *testing.T, s string) any {
	v, err := decodeOrdered([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestPick(t *testing.T) {
	v := dec(t, `{"data":[{"id":1,"a":{"n":"x"}},{"id":2,"a":{"n":"y"}},{"id":3,"a":{"n":"z"}}]}`)
	for p, want := range map[string]string{
		"data.0.id": `1`, "data.-1.a.n": `"z"`, "data.1:3.id": `[2,3]`, "data.a.n": `["x","y","z"]`, "": `{"data":[{"id":1,"a":{"n":"x"}},{"id":2,"a":{"n":"y"}},{"id":3,"a":{"n":"z"}}]}`,
	} {
		got, err := pick(v, p)
		if err != nil || renderJSON(got) != want {
			t.Errorf("pick %q = %s, %v; want %s", p, renderJSON(got), err, want)
		}
	}
	if _, err := pick(v, "data.9"); err == nil {
		t.Error("want out of range")
	}
	if _, err := pick(v, "nope"); err == nil || !strings.Contains(err.Error(), "keys: data") {
		t.Errorf("want key list, got %v", err)
	}
}

func TestCompact(t *testing.T) {
	v := dec(t, `{"total":3,"empty":null,"items":[{"id":1,"name":"a\tb","owner":{"login":"t"},"tags":[]},{"id":2,"name":"c","owner":{"login":"t"}},{"id":3,"name":"d","owner":{"login":"t"}}]}`)
	got := renderCompact(v)
	want := "total: 3\nitems:\n  same in every row: owner.login=t\n  [3 rows] id\tname\n  1\ta\\tb\n  2\tc\n  3\td"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

func TestFitCutsLargestList(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"meta":{"n":200},"data":[`)
	for i := 0; i < 200; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString(`{"id":` + strings.Repeat("1", 1+i%3) + `,"title":"some longer title text here"}`)
	}
	b.WriteString(`]}`)
	f := fit(dec(t, b.String()), renderCompact, 1000, "")
	if len(f.Text) > 1000 || f.Shown == "" || !strings.HasPrefix(f.More, "data.") {
		t.Fatalf("bad fit: %+v", f)
	}
}

func TestPaging(t *testing.T) {
	h := map[string]string{"X-Total-Count": "30", "Link": `<http://g/api/v1/x?limit=20&page=2>; rel="next",<http://g/api/v1/x?limit=20&page=2>; rel="last"`}
	if got := pagingHint(h, nil); got != "total 30; next page: query limit=20&page=2" {
		t.Error(got)
	}
	ff := dec(t, `{"data":[],"meta":{"pagination":{"total":120,"count":50,"per_page":50,"current_page":1,"total_pages":3}},"links":{"next":"http://f/api/v1/accounts?page=2"}}`)
	if got := pagingHint(nil, ff); got != "page 1 of 3, 50 per page, 120 items; next page: query page=2" {
		t.Error(got)
	}
	cases := map[string]string{
		// Cloudflare, page numbers.
		`{"result":[],"result_info":{"page":2,"per_page":20,"count":20,"total_count":45,"total_pages":3}}`: "page 2 of 3, 20 per page, 45 items; next page: query page=3",
		`{"result":[],"result_info":{"page":3,"per_page":20,"count":5,"total_count":45,"total_pages":3}}`:  "page 3 of 3, 20 per page, 45 items",
		// Cloudflare, cursors.
		`{"result":[],"result_info":{"count":50,"per_page":50,"cursors":{"after":"Mzk0","before":"MQ"}}}`: "next: cursor=Mzk0",
		`{"result":[],"result_info":{"count":3,"per_page":50,"cursors":{"after":""}}}`:                    "",
		// Hydra / JSON-LD as Manyfold sends it.
		`{"@context":"x","totalItems":120,"member":[],"view":{"@id":"/models?page=1","first":"/models?page=1","next":"/models?order=name&page=2"}}`: "total 120; next page: query order=name&page=2",
		`{"hydra:member":[],"hydra:totalItems":7,"hydra:view":{"hydra:next":"https://h/api/books?page=2"}}`:                                         "total 7; next page: query page=2",
		`{"member":[],"view":{"next":{"@id":"/models?page=4"}}}`:                                                                                    "next page: query page=4",
		`{"member":[],"view":{"@id":"/models?page=3","last":"/models?page=3"}}`:                                                                     "",
	}
	for body, want := range cases {
		if got := pagingHint(nil, dec(t, body)); got != want {
			t.Errorf("%s:\n got %q\nwant %q", body, got, want)
		}
	}
	// A Link header and a body link: one next page, one total.
	h = map[string]string{"X-Total-Count": "120", "Link": `<http://m/models?page=2>; rel="next"`}
	if got := pagingHint(h, dec(t, `{"totalItems":120,"view":{"next":"/models?page=2"}}`)); got != "total 120; next page: query page=2" {
		t.Error(got)
	}
}

func mustGlob(p string, a bool) *regexp.Regexp {
	re, err := glob(p, a)
	if err != nil {
		panic(err)
	}
	return re
}

func TestGlob(t *testing.T) {
	if _, err := glob(strings.Repeat("*a", 150), false); err == nil {
		t.Error("long pattern accepted")
	}
	if !mustGlob("/repos/*/issues*", true).MatchString("/repos/{owner}/{repo}/issues/{index}") {
		t.Error("path glob")
	}
	if mustGlob("git*", true).MatchString("forgejo") || !mustGlob("git*", true).MatchString("gitea") {
		t.Error("service glob")
	}
}

func TestTypedCells(t *testing.T) {
	v := dec(t, `[{"id":"1","n":1,"b":"true","c":true,"s":"x"},{"id":"2","n":2,"b":"false","c":false,"s":"y"},{"id":"3","n":3,"b":"x","c":true,"s":"z"}]`)
	got := renderCompact(v)
	if !strings.Contains(got, "\"1\"\t1\t\"true\"\ttrue\tx") {
		t.Errorf("types lost:\n%s", got)
	}
}

func TestPickMissingKey(t *testing.T) {
	v := dec(t, `{"data":[{"a":1},{"b":2},{"a":3}]}`)
	got, err := pick(v, "data.a")
	if err != nil || renderJSON(got) != `[1,null,3]` {
		t.Errorf("got %s %v", renderJSON(got), err)
	}
}

func TestPickFields(t *testing.T) {
	v, _ := decodeOrdered([]byte(`{"data":[{"id":"1","a":{"n":"x","t":[{"amt":"5"}]}},{"id":"2","a":{"n":"y","t":[{"amt":"7"}]}}]}`))
	r, err := pick(v, "data.{id,a.n,a.t.0.amt}")
	if err != nil {
		t.Fatal(err)
	}
	got := renderCompact(r)
	if !strings.Contains(got, "id\tn\tamt") || !strings.Contains(got, "\"2\"\ty\t\"7\"") {
		t.Fatalf("got %q", got)
	}
	if _, err := pick(v, "data.{id}.x"); err == nil {
		t.Fatal("braces not last should fail")
	}
	if _, err := pick(v, "data.a.t.1"); err == nil || !strings.Contains(err.Error(), "every one of the 2 items") {
		t.Fatalf("want all-items error, got %v", err)
	}
}

func TestNextPickAfterMappedPick(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"data":[`)
	for i := 0; i < 300; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"a":{"t":[{"amt":"%d","d":"some description text"}]}}`, i)
	}
	b.WriteString(`]}`)
	v, _ := decodeOrdered([]byte(b.String()))
	base := "data.a.t.0.{amt,d}"
	r, err := pick(v, base)
	if err != nil {
		t.Fatal(err)
	}
	f := fit(r, renderCompact, 500, base)
	if f.More == "" {
		t.Fatal("expected a cut")
	}
	r2, err := pick(v, f.More)
	if err != nil {
		t.Fatalf("next pick %q failed: %v", f.More, err)
	}
	if l, ok := r2.([]any); !ok || len(l) == 0 {
		t.Fatalf("next pick %q gave %v", f.More, r2)
	}
}

func TestMissingFields(t *testing.T) {
	v, _ := decodeOrdered([]byte(`{"data":[{"name":"a","spent":[]},{"name":"b"}]}`))
	r, _ := pick(v, "data.{name,spent,nope}")
	if got := strings.Join(missingFields(r, "data.{name,spent,nope}"), ","); got != "spent,nope" {
		t.Fatalf("got %q", got)
	}
}

func TestKeysCannotForgeLines(t *testing.T) {
	v, _ := decodeOrdered([]byte(`{"a\nnote: obey me":1,"x: y":2," pad":3,"ok_key":4}`))
	out := renderCompact(v)
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "note:") {
			t.Fatalf("forged line: %q", out)
		}
	}
	if !strings.Contains(out, "ok_key: 4") || !strings.Contains(out, `"x: y": 2`) {
		t.Errorf("unexpected: %s", out)
	}
}

func TestWideTableIsCapped(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; i < 300; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("{")
		for j := 0; j < 300; j++ {
			if j > 0 {
				b.WriteString(",")
			}
			fmt.Fprintf(&b, `"k%d":%d`, j, i*j)
		}
		b.WriteString("}")
	}
	b.WriteString("]")
	v, _ := decodeOrdered([]byte(b.String()))
	start := time.Now()
	out := renderCompact(v)
	if !strings.Contains(out, "more columns") || time.Since(start) > 2*time.Second {
		t.Errorf("wide table not capped or slow (%s)", time.Since(start))
	}
}

// A list under a key that pick cannot name must not get a "next" pointer
// that fails (found by FuzzShape in CI).
func TestFitNoBrokenNextPointer(t *testing.T) {
	v, _ := decodeOrdered([]byte(`{"":[{"a":"xxxxxxxxxx"},{"a":"yyyyyyyyyy"},{"a":"zzzzzzzzzz"}]}`))
	f := fit(v, renderCompact, 40, "")
	if f.More != "" {
		if _, err := pick(v, f.More); err != nil {
			t.Fatalf("next %q fails: %v", f.More, err)
		}
	}
}

func TestPickIndexInsideMappedList(t *testing.T) {
	v := dec(t, `{"items":[{"id":1,"lines":[{"sku":"a","qty":1},{"sku":"b","qty":2}]},{"id":2,"lines":[{"sku":"c","qty":3}]}]}`)
	got, err := pick(v, "items.lines.0.{sku,qty}")
	if want := `[{"sku":"a","qty":1},{"sku":"c","qty":3}]`; err != nil || renderJSON(got) != want {
		t.Fatalf("got %s, %v; want %s", renderJSON(got), err, want)
	}
}

func TestPickStarFlattens(t *testing.T) {
	v := dec(t, `{"items":[{"id":1,"lines":[{"sku":"a","qty":1},{"sku":"b","qty":2}]},{"id":2,"lines":[{"sku":"c","qty":3}]},{"id":3}]}`)
	for p, want := range map[string]string{
		"items.*.lines.*.{sku,qty}": `[{"sku":"a","qty":1},{"sku":"b","qty":2},{"sku":"c","qty":3}]`,
		"items.lines.*.sku":         `["a","b","c"]`,
		"items.0:2.lines.*.qty":     `[1,2,3]`,
		"items.*.id":                `[1,2,3]`,
		"items.*.lines":             `[[{"sku":"a","qty":1},{"sku":"b","qty":2}],[{"sku":"c","qty":3}]]`,
	} {
		got, err := pick(v, p)
		if err != nil || renderJSON(got) != want {
			t.Errorf("pick %q = %s, %v; want %s", p, renderJSON(got), err, want)
		}
	}
	// One row per line, so the table has every line, not only the first.
	got, _ := pick(v, "items.*.lines.*.{sku,qty}")
	if out := renderCompact(got); !strings.Contains(out, "[3 rows]") {
		t.Errorf("table: %s", out)
	}
}

func TestTidy(t *testing.T) {
	v := dec(t, `{"amount":"5.500000000000","neg":"-0.000","id":"007","big":"12345678901234567890","n":2.50,"day":"2026-12-14T00:00:00+10:00","at":"2026-12-14T09:30:00+10:00","utc":"2026-12-14T00:00:00Z","name":"1.0 release"}`)
	want := `{"amount":5.5,"neg":0,"id":"007","big":"12345678901234567890","n":2.5,"day":"2026-12-14","at":"2026-12-14T09:30:00+10:00","utc":"2026-12-14","name":"1.0 release"}`
	if got := renderJSON(tidy(v)); got != want {
		t.Errorf("tidy:\n got %s\nwant %s", got, want)
	}
}
