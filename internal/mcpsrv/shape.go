package mcpsrv

// Response shaping: keep what an agent reads small without losing its way to
// the rest. Measured on real API list responses with Claude's tokenizer:
// minified JSON is the baseline, YAML costs 5-9% more tokens, and the compact
// form below costs 25-60% of minified JSON on list responses.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// kv/obj keep JSON objects in the order the API sent them.
type kv struct {
	K string
	V any
}
type obj []kv

func (o obj) get(k string) (any, bool) {
	for _, e := range o {
		if e.K == k {
			return e.V, true
		}
	}
	return nil, false
}

func (o obj) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(e.K)
		b.Write(k)
		b.WriteByte(':')
		v, err := json.Marshal(e.V)
		if err != nil {
			return nil, err
		}
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func decodeOrdered(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := readVal(dec)
	if err != nil {
		return nil, err
	}
	if dec.More() {
		return nil, fmt.Errorf("trailing data")
	}
	return v, nil
}

func readVal(dec *json.Decoder) (any, error) {
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	d, ok := t.(json.Delim)
	if !ok {
		return t, nil
	}
	switch d {
	case '{':
		o := obj{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, err
			}
			k, _ := kt.(string)
			v, err := readVal(dec)
			if err != nil {
				return nil, err
			}
			o = append(o, kv{k, v})
		}
		_, err = dec.Token()
		return o, err
	case '[':
		a := []any{}
		for dec.More() {
			v, err := readVal(dec)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		_, err = dec.Token()
		return a, err
	}
	return nil, fmt.Errorf("unexpected %v", d)
}

// toOrdered turns any Go value (structs, maps) into obj/[]any via JSON.
func toOrdered(v any) any {
	b, _ := json.Marshal(v)
	o, err := decodeOrdered(b)
	if err != nil {
		return v
	}
	return o
}

// ---- pick ----

// pick walks a value with a dotted path. A segment is a key, an index (0, -1)
// or a slice (0:10). A key applied to a list maps over it, so
// "data.attributes.name" gives the name of every item.
func pick(v any, path string) (any, error) {
	// "a|b" picks a, then b from that result (used by the next-page pointer
	// after a pick that maps over lists).
	for _, part := range strings.Split(path, "|") {
		var err error
		if v, err = pick1(v, part); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func pick1(v any, path string) (any, error) {
	path = strings.TrimPrefix(strings.TrimSpace(path), ".")
	if path == "" {
		return v, nil
	}
	segs, err := splitPick(path)
	if err != nil {
		return nil, err
	}
	return pickSegs(v, segs)
}

// splitPick splits on dots outside {...}. A {a,b.c} segment must be last.
func splitPick(path string) ([]string, error) {
	var segs []string
	depth, start := 0, 0
	for i, r := range path {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
		case '.':
			if depth == 0 {
				segs = append(segs, path[start:i])
				start = i + 1
			}
		}
		if depth < 0 || depth > 1 {
			return nil, errors.New("select: unbalanced or nested braces")
		}
	}
	if depth != 0 {
		return nil, errors.New("select: unbalanced braces")
	}
	segs = append(segs, path[start:])
	for i, s := range segs {
		if strings.HasPrefix(s, "{") && i != len(segs)-1 {
			return nil, errors.New("select: a {field,...} list must come last")
		}
	}
	return segs, nil
}

// missingFields lists the fields of a trailing {a,b} pick that are absent or
// empty everywhere in the result, since empty columns are not printed.
func missingFields(v any, path string) []string {
	first, _, _ := strings.Cut(path, "|")
	i := strings.LastIndex(first, "{")
	if i < 0 || !strings.HasSuffix(first, "}") {
		return nil
	}
	seen := map[string]bool{}
	var walk func(any)
	walk = func(x any) {
		switch t := x.(type) {
		case []any:
			for _, it := range t {
				walk(it)
			}
		case obj:
			for _, e := range t {
				if !empty(prune(e.V)) {
					seen[e.K] = true
				}
			}
		}
	}
	walk(v)
	var miss []string
	fields := strings.Split(first[i+1:len(first)-1], ",")
	names := fieldNames(fields)
	for j, f := range fields {
		if f = strings.TrimSpace(f); f != "" && !seen[names[j]] {
			miss = append(miss, f)
		}
	}
	return miss
}

// fieldNames names each picked field by its last non-index segment
// (attributes.name -> name), keeping the full path where that would clash.
func fieldNames(fields []string) []string {
	short := make([]string, len(fields))
	count := map[string]int{}
	for i, f := range fields {
		segs := strings.Split(strings.TrimSpace(f), ".")
		s := segs[len(segs)-1]
		for j := len(segs) - 1; j >= 0; j-- {
			if _, err := strconv.Atoi(segs[j]); err != nil {
				s = segs[j]
				break
			}
		}
		short[i] = s
		count[s]++
	}
	for i, f := range fields {
		if count[short[i]] > 1 {
			short[i] = strings.TrimSpace(f)
		}
	}
	return short
}

// pickFields builds an object from several sub-paths of one object;
// missing ones are left out.
func pickFields(x obj, seg string) (any, error) {
	fields := strings.Split(strings.TrimSuffix(strings.TrimPrefix(seg, "{"), "}"), ",")
	out := obj{}
	names := fieldNames(fields)
	for i, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if v, err := pickSegs(x, strings.Split(f, ".")); err == nil {
			out = append(out, kv{names[i], v})
		}
	}
	if len(out) == 0 {
		keys := make([]string, 0, len(x))
		for _, e := range x {
			keys = append(keys, e.K)
		}
		return nil, fmt.Errorf("none of %s here; keys: %s", seg, strings.Join(keys, ", "))
	}
	return out, nil
}

func pickSegs(v any, segs []string) (any, error) {
	if len(segs) == 0 {
		return v, nil
	}
	seg, rest := segs[0], segs[1:]
	switch x := v.(type) {
	case []any:
		if a, b, ok := strings.Cut(seg, ":"); ok {
			lo, hi := 0, len(x)
			if a != "" {
				lo, _ = strconv.Atoi(a)
			}
			if b != "" {
				hi, _ = strconv.Atoi(b)
			}
			lo, hi = clampIdx(lo, len(x)), clampIdx(hi, len(x))
			if lo > hi {
				lo = hi
			}
			out := make([]any, 0, hi-lo)
			for _, it := range x[lo:hi] {
				r, err := pickSegs(it, rest)
				if err != nil {
					return nil, err
				}
				out = addRow(out, r, rest)
			}
			return out, nil
		}
		if seg == "*" {
			// Every element, flattened: lists picked below become one row each.
			out := make([]any, 0, len(x))
			for _, it := range x {
				r, err := pickSegs(it, rest)
				if err != nil {
					continue // this element lacks the path
				}
				out = addRow(out, r, rest)
			}
			return out, nil
		}
		if i, err := strconv.Atoi(seg); err == nil {
			if i < 0 {
				i += len(x)
			}
			if i < 0 || i >= len(x) {
				return nil, fmt.Errorf("index %s out of range: the list has %d items", seg, len(x))
			}
			return pickSegs(x[i], rest)
		}
		out := make([]any, 0, len(x))
		var firstErr error
		for _, it := range x {
			r, err := pickSegs(it, segs)
			if err != nil {
				firstErr = cmpErr(firstErr, err)
				if hasStar(segs) {
					continue
				}
				r = nil // this item lacks the key
			}
			out = addRow(out, r, segs)
		}
		for _, r := range out {
			if r != nil {
				return out, nil
			}
		}
		if firstErr != nil {
			return nil, fmt.Errorf("fails on every one of the %d items: %w", len(x), firstErr)
		}
		return out, nil
	case obj:
		if strings.HasPrefix(seg, "{") {
			return pickFields(x, seg)
		}
		if c, ok := x.get(seg); ok {
			return pickSegs(c, rest)
		}
		keys := make([]string, 0, len(x))
		for _, e := range x {
			keys = append(keys, e.K)
		}
		return nil, fmt.Errorf("no key %q here; keys: %s", seg, strings.Join(keys, ", "))
	}
	return nil, fmt.Errorf("cannot apply %q to a plain value", seg)
}

// addRow appends r to out, or splices it in when a * further down the path
// made it a flattened list, so nested lists come out as one flat table.
func addRow(out []any, r any, below []string) []any {
	if l, ok := r.([]any); ok && hasStar(below) {
		return append(out, l...)
	}
	return append(out, r)
}

func hasStar(segs []string) bool {
	for _, s := range segs {
		if s == "*" {
			return true
		}
	}
	return false
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

func clampIdx(i, n int) int {
	if i < 0 {
		i += n
	}
	return max(0, min(i, n))
}

// ---- compact rendering ----

func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case obj:
		return len(x) == 0
	}
	return false
}

func prune(v any) any {
	switch x := v.(type) {
	case obj:
		o := obj{}
		for _, e := range x {
			if p := prune(e.V); !empty(p) {
				o = append(o, kv{e.K, p})
			}
		}
		return o
	case []any:
		a := make([]any, len(x))
		for i, it := range x {
			a[i] = prune(it)
		}
		return a
	}
	return v
}

func flatten(o obj, pre string, out *obj) {
	for _, e := range o {
		if c, ok := e.V.(obj); ok && len(c) > 0 {
			flatten(c, pre+e.K+".", out)
			continue
		}
		// A list holding one object (e.g. Firefly's transaction splits) becomes columns too.
		if a, ok := e.V.([]any); ok && len(a) == 1 {
			if c, ok := a[0].(obj); ok && len(c) > 0 {
				flatten(c, pre+e.K+".0.", out)
				continue
			}
		}
		*out = append(*out, kv{pre + e.K, e.V})
	}
}

func cell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		if looksTyped(x) {
			b, _ := json.Marshal(x) // keep "1" and "true" distinguishable from 1 and true
			return string(b)
		}
		return strings.NewReplacer(`\`, `\\`, "\t", `\t`, "\n", `\n`, "\r", `\r`).Replace(x)
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func looksTyped(s string) bool {
	if s == "" || s == "true" || s == "false" || s == "null" || strings.HasPrefix(s, "\"") {
		return true
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

func objList(a []any) bool {
	if len(a) == 0 {
		return false
	}
	for _, it := range a {
		if _, ok := it.(obj); !ok {
			return false
		}
	}
	return true
}

// renderCompact writes objects as "key: value" lines and lists of objects as a
// table: a header of (flattened) keys and one tab-separated row per item.
// Null and empty fields are left out; a column equal in every row is printed
// once above the table.
func renderCompact(v any) string {
	var b strings.Builder
	writeCompact(&b, prune(v), "")
	return strings.TrimRight(b.String(), "\n")
}

func writeCompact(b *strings.Builder, v any, ind string) {
	switch x := v.(type) {
	case []any:
		if objList(x) {
			writeTable(b, x, ind)
			return
		}
		b.WriteString(ind + cell(x) + "\n")
	case obj:
		for _, e := range x {
			switch c := e.V.(type) {
			case obj:
				b.WriteString(ind + keyStr(e.K) + ":\n")
				writeCompact(b, c, ind+"  ")
				continue
			case []any:
				if objList(c) {
					b.WriteString(ind + keyStr(e.K) + ":\n")
					writeTable(b, c, ind+"  ")
					continue
				}
			}
			b.WriteString(ind + keyStr(e.K) + ": " + cell(e.V) + "\n")
		}
	default:
		b.WriteString(ind + cell(v) + "\n")
	}
}

// keyStr prints a key as is unless it could be misread (empty, edge spaces,
// control characters, tabs, newlines or a ": "), in which case it is quoted,
// so an upstream cannot forge lines such as "note: ...".
func keyStr(k string) string {
	if k == "" || strings.TrimSpace(k) != k || strings.Contains(k, ": ") || strings.HasPrefix(k, `"`) {
		return strconv.Quote(k)
	}
	for _, r := range k {
		if r < 0x20 || r == 0x7f || r == '\u2028' || r == '\u2029' {
			return strconv.Quote(k)
		}
	}
	return k
}

const maxCols = 64

func writeTable(b *strings.Builder, items []any, ind string) {
	rows := make([]map[string]string, len(items))
	var keys []string
	seen := map[string]bool{}
	for i, it := range items {
		var f obj
		flatten(it.(obj), "", &f)
		m := make(map[string]string, len(f))
		for _, e := range f {
			m[e.K] = cell(e.V)
			if !seen[e.K] {
				seen[e.K] = true
				keys = append(keys, e.K)
			}
		}
		rows[i] = m
	}
	var same []string
	var cols []string
	for _, k := range keys {
		first := rows[0][k]
		eq := len(rows) > 2
		for _, r := range rows[1:] {
			if !eq || r[k] != first {
				eq = false
				break
			}
		}
		if eq {
			same = append(same, keyStr(k)+"="+first)
		} else {
			cols = append(cols, k)
		}
	}
	if len(same) > 0 {
		b.WriteString(ind + "same in every row: " + strings.Join(same, "; ") + "\n")
	}
	if len(cols) == 0 {
		b.WriteString(fmt.Sprintf("%s[%d rows, all identical]\n", ind, len(rows)))
		return
	}
	extra := ""
	if len(cols) > maxCols {
		extra = fmt.Sprintf(" (+%d more columns; select the ones you need)", len(cols)-maxCols)
		cols = cols[:maxCols]
	}
	head := make([]string, len(cols))
	for i, k := range cols {
		head[i] = keyStr(k)
	}
	b.WriteString(fmt.Sprintf("%s[%d rows] %s%s\n", ind, len(rows), strings.Join(head, "\t"), extra))
	parts := make([]string, len(cols))
	for _, r := range rows {
		for i, k := range cols {
			parts[i] = r[k]
		}
		b.WriteString(ind + strings.Join(parts, "\t") + "\n")
	}
}

func renderJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// ---- fitting into a budget ----

// keyList names an object's keys for an outline, so the agent can pick
// fields without guessing: "{id, name, amount}", or the first 12 and a count.
func keyList(o obj) string {
	const show = 12
	names := make([]string, 0, min(len(o), show))
	for i, e := range o {
		if i == show {
			break
		}
		names = append(names, e.K)
	}
	if len(o) > show {
		return fmt.Sprintf("{%s, ...%d more keys}", strings.Join(names, ", "), len(o)-show)
	}
	return "{" + strings.Join(names, ", ") + "}"
}

// outline keeps the structure but only the first item of each list and short
// strings, so the agent sees the shape of something too big to show.
func outline(v any, depth, maxDepth int) any {
	switch x := v.(type) {
	case obj:
		if depth >= maxDepth {
			return keyList(x)
		}
		o := make(obj, len(x))
		for i, e := range x {
			o[i] = kv{e.K, outline(e.V, depth+1, maxDepth)}
		}
		return o
	case []any:
		if len(x) == 0 {
			return x
		}
		if depth >= maxDepth {
			return fmt.Sprintf("[%d items]", len(x))
		}
		out := []any{outline(x[0], depth+1, maxDepth)}
		if len(x) > 1 {
			out = append(out, fmt.Sprintf("...%d more items", len(x)-1))
		}
		return out
	case string:
		if r := []rune(x); len(r) > 80 {
			return string(r[:80]) + fmt.Sprintf("...(+%d chars)", len(r)-80)
		}
	}
	return v
}

// largestList finds the biggest list (by JSON size) reachable through object
// keys, so a too-big answer can be cut there instead of everywhere.
func largestList(v any, path []string, depth int) ([]string, []any, int) {
	var bestP []string
	var best []any
	size := -1
	if a, ok := v.([]any); ok && len(a) > 1 {
		return path, a, len(renderJSON(a))
	}
	if o, ok := v.(obj); ok && depth < 4 {
		for _, e := range o {
			p, a, n := largestList(e.V, append(append([]string{}, path...), e.K), depth+1)
			if a != nil && n > size {
				bestP, best, size = p, a, n
			}
		}
	}
	return bestP, best, size
}

func replaceAt(v any, path []string, nv any) any {
	if len(path) == 0 {
		return nv
	}
	o := v.(obj)
	c := make(obj, len(o))
	copy(c, o)
	for i, e := range c {
		if e.K == path[0] {
			c[i] = kv{e.K, replaceAt(e.V, path[1:], nv)}
		}
	}
	return c
}

type fitted struct {
	Text    string
	Shown   string // e.g. "data: items 0-39 of 500"
	More    string // pick value that continues
	Outline bool
}

// fit renders v within budget characters: whole if it fits, else the largest
// list cut to as many items as fit, else an outline.
func fit(v any, render func(any) string, budget int, pickBase string) fitted {
	if s := render(v); len(s) <= budget {
		return fitted{Text: s}
	}
	path, list, _ := largestList(v, nil, 0)
	if list != nil {
		lo, hi, best := 1, len(list)-1, 0
		var bestS string
		for lo <= hi {
			k := (lo + hi) / 2
			s := render(replaceAt(v, path, list[:k]))
			if len(s) <= budget {
				best, bestS, lo = k, s, k+1
			} else {
				hi = k - 1
			}
		}
		if best > 0 {
			where := strings.Join(path, ".")
			label := strings.Trim(pickBase+"|"+where, "|")
			if label == "" {
				label = "the list"
			}
			next := strings.Trim(where+"."+fmt.Sprintf("%d:%d", best, min(len(list), 2*best)), ".")
			if _, err := pick(v, next); err != nil {
				next = "" // a key pick syntax cannot name (empty, or with . | { } etc.)
			} else if pickBase != "" {
				next = pickBase + "|" + next
			}
			return fitted{Text: bestS, Shown: fmt.Sprintf("%s: items 0-%d of %d", label, best-1, len(list)), More: next}
		}
	}
	for d := 6; d >= 1; d-- {
		if s := render(outline(v, 0, d)); len(s) <= budget || d == 1 {
			if len(s) > budget {
				s, _ = cutText(s, 0, budget)
			}
			return fitted{Text: s, Outline: true}
		}
	}
	return fitted{}
}

// ---- pagination hints ----

var linkNext = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

// pagingHint describes the API's own paging, from headers or common body
// fields, so the agent can ask the API for the next page.
func pagingHint(h map[string]string, body any) string {
	var parts []string
	for _, k := range []string{"X-Total-Count", "X-Total"} {
		if v := h[k]; v != "" {
			parts = append(parts, "total "+v)
			break
		}
	}
	if m := linkNext.FindStringSubmatch(h["Link"]); m != nil {
		if u, err := url.Parse(m[1]); err == nil && u.RawQuery != "" {
			parts = append(parts, "next page: query "+u.Query().Encode())
		}
	} else if v := h["X-Next-Page"]; v != "" {
		parts = append(parts, "next page: page="+v)
	}
	if o, ok := body.(obj); ok {
		if meta, ok := o.get("meta"); ok {
			if mo, ok := meta.(obj); ok {
				if pg, ok := mo.get("pagination"); ok {
					if p, ok := pg.(obj); ok {
						g := func(k string) string { v, _ := p.get(k); return cell(v) }
						cur, tot := g("current_page"), g("total_pages")
						parts = append(parts, fmt.Sprintf("page %s of %s, %s per page, %s items", cur, tot, g("per_page"), g("total")))
						if c, e1 := strconv.Atoi(cur); e1 == nil {
							if t, e2 := strconv.Atoi(tot); e2 == nil && c < t {
								parts = append(parts, fmt.Sprintf("next page: query page=%d", c+1))
							}
						}
					}
				}
			}
		}
		for _, k := range []string{"next", "next_cursor", "nextCursor", "next_page", "nextPageToken", "next_page_token", "cursor"} {
			if v, ok := o.get(k); ok && !empty(v) {
				parts = append(parts, "next: "+k+"="+cell(v))
				break
			}
		}
		if l, ok := o.get("links"); ok {
			if lo, ok := l.(obj); ok {
				if n, ok := lo.get("next"); ok && !empty(n) {
					if u, err := url.Parse(cell(n)); err == nil && u.RawQuery != "" {
						parts = append(parts, "next page: query "+u.Query().Encode())
					}
				}
			}
		}
		// Cloudflare: result_info with page numbers, or cursors on some lists.
		if ri := subObj(o, "result_info"); ri != nil {
			g := func(k string) string { v, _ := ri.get(k); return cell(v) }
			if cur, tot := g("page"), g("total_pages"); cur != "" && tot != "" {
				parts = append(parts, fmt.Sprintf("page %s of %s, %s per page, %s items", cur, tot, g("per_page"), g("total_count")))
				if c, e1 := strconv.Atoi(cur); e1 == nil {
					if t, e2 := strconv.Atoi(tot); e2 == nil && c < t {
						parts = append(parts, fmt.Sprintf("next page: query page=%d", c+1))
					}
				}
			}
			if cs := subObj(ri, "cursors"); cs != nil {
				if a, ok := cs.get("after"); ok && !empty(a) {
					parts = append(parts, "next: cursor="+cell(a))
				}
			}
		}
		// Hydra / JSON-LD (API Platform, Manyfold): view.next is a link.
		for _, k := range []string{"totalItems", "hydra:totalItems"} {
			if v, ok := o.get(k); ok && !empty(v) {
				parts = append(parts, "total "+cell(v))
				break
			}
		}
		for _, k := range [][2]string{{"view", "next"}, {"hydra:view", "hydra:next"}} {
			vo := subObj(o, k[0])
			if vo == nil {
				continue
			}
			n, ok := vo.get(k[1])
			if no, isObj := n.(obj); isObj {
				n, ok = no.get("@id")
			}
			if s, isStr := n.(string); ok && isStr && s != "" {
				if u, err := url.Parse(s); err == nil && u.RawQuery != "" {
					parts = append(parts, "next page: query "+u.Query().Encode())
				}
			}
		}
	}
	// Headers and body can both say it: keep the first of each kind.
	var out []string
	seen := map[string]bool{}
	for _, p := range parts {
		for _, pre := range []string{"next page:", "total "} {
			if strings.HasPrefix(p, pre) {
				if seen[pre] {
					p = ""
				}
				seen[pre] = true
			}
		}
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "; ")
}

// subObj is o[k] when that is an object, else nil.
func subObj(o obj, k string) obj {
	v, _ := o.get(k)
	x, _ := v.(obj)
	return x
}

// ---- tidy values ----

var (
	decimalStr  = regexp.MustCompile(`^-?(0|[1-9][0-9]*)\.[0-9]+$`)
	midnightStr = regexp.MustCompile(`^([0-9]{4}-[0-9]{2}-[0-9]{2})T00:00(:00(\.0+)?)?(Z|[+-][0-9]{2}:?[0-9]{2})?$`)
)

// tidy shortens values that cost tokens without carrying information:
// decimals sent as strings ("5.500000") become numbers (5.5) and midnight
// datetimes become dates. Integer-looking strings stay strings: they are
// often IDs, where "007" and 7 differ.
func tidy(v any) any {
	switch x := v.(type) {
	case obj:
		out := make(obj, len(x))
		for i, e := range x {
			out[i] = kv{e.K, tidy(e.V)}
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, it := range x {
			out[i] = tidy(it)
		}
		return out
	case string:
		if decimalStr.MatchString(x) {
			return json.Number(trimDecimal(x))
		}
		if m := midnightStr.FindStringSubmatch(x); m != nil {
			return m[1]
		}
	case json.Number:
		if decimalStr.MatchString(string(x)) {
			return json.Number(trimDecimal(string(x)))
		}
	}
	return v
}

func trimDecimal(s string) string {
	s = strings.TrimRight(s, "0")
	s = strings.TrimSuffix(s, ".")
	if s == "-0" {
		return "0"
	}
	return s
}
