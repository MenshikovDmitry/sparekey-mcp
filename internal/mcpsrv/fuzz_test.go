package mcpsrv

import (
	"testing"
	"unicode/utf8"
)

// FuzzShape feeds arbitrary JSON and picks through the response shaper: it
// must not panic, must keep text valid UTF-8, and must stay near the budget.
func FuzzShape(f *testing.F) {
	f.Add(`{"data":[{"a":1,"b":{"c":"x"}},{"a":2}]}`, "data.{a,b.c}", 200)
	f.Add(`[1,2,3]`, "-1", 10)
	f.Add(`{"a":[[1],[2,3]]}`, "a.0:1|0", 50)
	f.Add(`{"a":"`+"ééé"+`"}`, "", 3)
	f.Add(`{"result_info":{"page":1,"total_pages":2,"cursors":{"after":"x"}},"view":{"next":{"@id":"/m?page=2"}}}`, "", 100)
	f.Fuzz(func(t *testing.T, body, path string, budget int) {
		v, err := decodeOrdered([]byte(body))
		if err != nil {
			return
		}
		if budget < 1 || budget > 100000 {
			budget = 100
		}
		_ = missingFields(v, path)
		_ = pagingHint(nil, v)
		base := path
		p, err := pick(v, path)
		if err != nil {
			p, base = outline(v, 0, 2), ""
		}
		fz := fit(p, renderCompact, budget, base)
		if !utf8.ValidString(fz.Text) {
			t.Fatalf("invalid UTF-8 output")
		}
		if fz.Outline && len(fz.Text) > budget {
			t.Fatalf("outline %d chars over budget %d", len(fz.Text), budget)
		}
		if fz.Shown != "" && len(fz.Text) > budget {
			t.Fatalf("cut list %d chars over budget %d", len(fz.Text), budget)
		}
		if fz.More != "" {
			if _, err := pick(v, fz.More); err != nil {
				t.Fatalf("next pointer %q fails: %v", fz.More, err)
			}
		}
		s, _ := cutText(body, budget%len(body+"x"), budget)
		if utf8.ValidString(body) && !utf8.ValidString(s) {
			t.Fatalf("cutText broke UTF-8")
		}
	})
}
