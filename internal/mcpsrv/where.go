package mcpsrv

// where: keep the rows of a JSON list that match simple conditions, before
// select (pick) shapes the result. Generic on purpose: any API, no joins,
// grouping or sorting.

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// syntaxGuide is sent only when a select or where path fails, so the tool
// description can stay short.
const syntaxGuide = `select and where guide:
- select is a dotted path: key, index (0, -1) or slice (0:20, which also limits rows). A key after a list maps over it: data.attributes.name is the name of every item.
- {a,b.c} at the end gives a table with short column names: data.{id,attributes.name}. After a mapped list an index applies inside each element: items.lines.0.{sku,qty} is the first line of every item.
- * maps and flattens: items.*.lines.*.{sku,qty} gives one row per line.
- where keeps list rows, then select runs on what is left: data.*.status=fault. The part before the last * is the list, the part after it is the field in each row (without *, the first list on the path is filtered).
- operators: = and != (case-insensitive), contains, > and < (numbers, or text such as ISO dates); join conditions with AND: data.*.status=fault AND data.*.size>10. Quote a value with spaces: name="big box".
- where and select work with handle too, to reshape a result without calling the API again.`

type cond struct {
	raw   string
	path  []string // as written, split on dots
	op    string
	value string
}

// whereOps, longest first so != wins over =.
var whereOps = []string{"!=", ">=", "<=", "==", "=", ">", "<"}

func parseWhere(s string) ([]cond, error) {
	var out []cond
	for _, part := range splitAnd(s + " ") { // the space lets a trailing AND split off
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, errors.New("empty condition")
		}
		c := cond{raw: part}
		opAt, opLen := -1, 0
		if i := indexFold(part, " contains "); i > 0 {
			c.op, opAt, opLen = "contains", i, len(" contains ")
		} else if i := strings.IndexAny(part, "!=<>"); i > 0 {
			for _, op := range whereOps {
				if strings.HasPrefix(part[i:], op) {
					c.op, opAt, opLen = op, i, len(op)
					break
				}
			}
		}
		if c.op == "" {
			return nil, fmt.Errorf("%q has no operator (=, !=, >, <, contains)", part)
		}
		if c.op == "==" {
			c.op = "="
		}
		p := strings.TrimSpace(part[:opAt])
		if p == "" || strings.ContainsAny(p, "{}|") {
			return nil, fmt.Errorf("%q: the path must be plain dotted keys and *", part)
		}
		c.path = strings.Split(strings.TrimPrefix(p, "."), ".")
		c.value = unquote(strings.TrimSpace(part[opAt+opLen:]))
		out = append(out, c)
	}
	return out, nil
}

// indexFold is strings.Index ignoring ASCII case, with byte offsets into s
// (strings.ToLower can change the length of non-ASCII text).
func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

// splitAnd splits on AND (any case) outside quotes.
func splitAnd(s string) []string {
	var parts []string
	var q rune
	start := 0
	for i, r := range s {
		switch {
		case q != 0:
			if r == q {
				q = 0
			}
		case r == '"' || r == '\'':
			q = r
		case r == ' ' && i >= start && i+5 <= len(s) && strings.EqualFold(s[i:i+5], " and "):
			parts = append(parts, s[start:i])
			start = i + 5
		}
	}
	return append(parts, s[start:])
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// whereResult says how many rows each filtered list kept.
type whereResult struct {
	kept, total int
	noMatch     string // why nothing matched, with the values seen
}

func (w whereResult) matched() string { return fmt.Sprintf("%d of %d rows", w.kept, w.total) }

// applyWhere filters v. Conditions on the same list are ANDed per row.
func applyWhere(v any, expr string) (any, whereResult, error) {
	conds, err := parseWhere(expr)
	if err != nil {
		return nil, whereResult{}, err
	}
	var res whereResult
	// Group conditions by the list they filter, keeping their order.
	type group struct {
		prefix []string
		conds  []cond
		fields [][]string
	}
	var groups []*group
	for _, c := range conds {
		prefix, field, err := splitWherePath(v, c.path)
		if err != nil {
			return nil, res, fmt.Errorf("%s: %w", c.raw, err)
		}
		if len(field) == 0 {
			return nil, res, fmt.Errorf("%s: name the field to test after the list (data.*.status)", c.raw)
		}
		key := strings.Join(prefix, ".")
		var g *group
		for _, x := range groups {
			if strings.Join(x.prefix, ".") == key {
				g = x
			}
		}
		if g == nil {
			g = &group{prefix: prefix}
			groups = append(groups, g)
		}
		g.conds, g.fields = append(g.conds, c), append(g.fields, field)
	}
	for _, g := range groups {
		var rows []any // every row seen, to explain an empty result
		keep := func(row any) bool {
			rows = append(rows, row)
			for i, c := range g.conds {
				if !rowMatches(row, g.fields[i], c) {
					return false
				}
			}
			return true
		}
		var kept, total int
		nv, err := filterAt(v, g.prefix, keep, &kept, &total)
		if err != nil {
			return nil, res, fmt.Errorf("%s: %w", g.conds[0].raw, err)
		}
		v = nv
		res.kept += kept
		res.total += total
		for i, c := range g.conds {
			if err := fieldMissing(rows, g.fields[i]); err != nil {
				return nil, res, fmt.Errorf("%s: %w", c.raw, err)
			}
		}
		if kept == 0 && total > 0 && res.noMatch == "" {
			res.noMatch = explainNoMatch(rows, g.conds, g.fields)
		}
	}
	return v, res, nil
}

// splitWherePath finds the list a condition filters: before the last *, or
// the first list on the path when there is no *. The returned prefix uses *
// for that list's own level (implicit), the field is the rest.
func splitWherePath(v any, path []string) (prefix, field []string, err error) {
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == "*" {
			return path[:i], path[i+1:], nil
		}
	}
	cur := v
	for i, seg := range path {
		switch x := cur.(type) {
		case []any:
			if n, err := strconv.Atoi(seg); err == nil && !strings.Contains(seg, ":") {
				if n < 0 {
					n += len(x)
				}
				if n < 0 || n >= len(x) {
					return nil, nil, fmt.Errorf("index %s out of range: the list has %d items", seg, len(x))
				}
				cur = x[n]
				continue
			}
			return path[:i], path[i:], nil
		case obj:
			c, ok := x.get(seg)
			if !ok {
				return nil, nil, fmt.Errorf("no key %q here; keys: %s", seg, keyList(x))
			}
			cur = c
		default:
			return nil, nil, errors.New("no list on this path to filter")
		}
	}
	if _, ok := cur.([]any); ok {
		return path, nil, nil
	}
	return nil, nil, errors.New("no list on this path to filter")
}

// filterAt walks prefix (keys, indexes, * and keys over lists map) and
// replaces the list it ends at with the rows keep accepts. v is not changed.
func filterAt(v any, prefix []string, keep func(any) bool, kept, total *int) (any, error) {
	if len(prefix) == 0 {
		l, ok := v.([]any)
		if !ok {
			// "*.status" on {"meta":..,"data":[..]}: skip the wrapper when
			// it holds exactly one list.
			if o, isObj := v.(obj); isObj {
				if k, one := onlyList(o); one {
					return filterAt(v, []string{k}, keep, kept, total)
				}
			}
			return nil, errors.New("this is not a list")
		}
		out := make([]any, 0, len(l))
		for _, row := range l {
			if keep(row) {
				out = append(out, row)
			}
		}
		*total += len(l)
		*kept += len(out)
		return out, nil
	}
	seg, rest := prefix[0], prefix[1:]
	switch x := v.(type) {
	case obj:
		if seg == "*" {
			// "*.status" on {"meta":..,"data":[..]}: agents often skip the
			// wrapper; with one list in the object there is no doubt which.
			var lists []string
			for _, e := range x {
				if _, ok := e.V.([]any); ok {
					lists = append(lists, e.K)
				}
			}
			if len(lists) != 1 {
				return nil, fmt.Errorf("* needs a list, but this is an object; its lists: %s", strings.Join(lists, ", "))
			}
			seg, rest = lists[0], prefix
		}
		c, ok := x.get(seg)
		if !ok {
			return nil, fmt.Errorf("no key %q here; keys: %s", seg, keyList(x))
		}
		nc, err := filterAt(c, rest, keep, kept, total)
		if err != nil {
			return nil, err
		}
		out := make(obj, len(x))
		for i, e := range x {
			if e.K == seg {
				e.V = nc
			}
			out[i] = e
		}
		return out, nil
	case []any:
		if n, err := strconv.Atoi(seg); err == nil {
			if n < 0 {
				n += len(x)
			}
			if n < 0 || n >= len(x) {
				return nil, fmt.Errorf("index %s out of range: the list has %d items", seg, len(x))
			}
			out := append([]any(nil), x...)
			nc, err := filterAt(x[n], rest, keep, kept, total)
			if err != nil {
				return nil, err
			}
			out[n] = nc
			return out, nil
		}
		below := prefix // a key over a list maps over it, like select
		if seg == "*" {
			below = rest
		}
		out := make([]any, len(x))
		var firstErr error
		ok := false
		for i, it := range x {
			nc, err := filterAt(it, below, keep, kept, total)
			if err != nil {
				firstErr = cmpErr(firstErr, err)
				out[i] = it // this element lacks the path
				continue
			}
			out[i], ok = nc, true
		}
		if !ok && firstErr != nil {
			return nil, fmt.Errorf("fails on every one of the %d items: %w", len(x), firstErr)
		}
		return out, nil
	}
	return nil, fmt.Errorf("cannot apply %q to a plain value", seg)
}

func rowMatches(row any, field []string, c cond) bool {
	val, err := pickSegs(row, field)
	if err != nil {
		return c.op == "!=" // a missing field is not equal to anything
	}
	if l, ok := val.([]any); ok { // a mapped field: any element counts
		if c.op == "!=" {
			for _, it := range l {
				if matchVal(it, "=", c.value) {
					return false
				}
			}
			return true
		}
		for _, it := range l {
			if matchVal(it, c.op, c.value) {
				return true
			}
		}
		return false
	}
	return matchVal(val, c.op, c.value)
}

func matchVal(val any, op, want string) bool {
	s, ok := scalarText(val)
	if !ok {
		return op == "!="
	}
	a, errA := strconv.ParseFloat(s, 64)
	b, errB := strconv.ParseFloat(want, 64)
	num := errA == nil && errB == nil
	if op == ">" || op == "<" || op == ">=" || op == "<=" {
		// Ordering a null, or a non-number against a number, means nothing:
		// text order would keep "n/a" or null for size>10.
		if val == nil || (errB == nil && errA != nil) {
			return false
		}
	}
	switch op {
	case "=":
		return (num && a == b) || strings.EqualFold(s, want)
	case "!=":
		return !((num && a == b) || strings.EqualFold(s, want))
	case "contains":
		return strings.Contains(strings.ToLower(s), strings.ToLower(want))
	case ">":
		return (num && a > b) || (!num && s > want)
	case "<":
		return (num && a < b) || (!num && s < want)
	case ">=":
		return (num && a >= b) || (!num && s >= want)
	case "<=":
		return (num && a <= b) || (!num && s <= want)
	}
	return false
}

func scalarText(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "null", true
	case string:
		return x, true
	case bool:
		return strconv.FormatBool(x), true
	case fmt.Stringer: // json.Number
		return x.String(), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

// fieldMissing reports a field no row has at all: almost always a wrong path,
// not an empty result.
func fieldMissing(rows []any, field []string) error {
	if len(rows) == 0 {
		return nil
	}
	for _, r := range rows {
		if _, err := pickSegs(r, field); err == nil {
			return nil
		}
	}
	if o, ok := rows[0].(obj); ok {
		return fmt.Errorf("no row has %s; keys of the first row: %s", strings.Join(field, "."), keyList(o))
	}
	return fmt.Errorf("no row has %s; the rows are plain values", strings.Join(field, "."))
}

// explainNoMatch names the first condition no row passes and the values the
// rows have there, so a wrong spelling is fixed in one more call.
func explainNoMatch(rows []any, conds []cond, fields [][]string) string {
	for i, c := range conds {
		pass := false
		seen := map[string]bool{}
		for _, r := range rows {
			if rowMatches(r, fields[i], c) {
				pass = true
				break
			}
			if val, err := pickSegs(r, fields[i]); err == nil {
				vals := []any{val}
				if l, ok := val.([]any); ok {
					vals = l
				}
				for _, it := range vals {
					if s, ok := scalarText(it); ok && len(seen) < 50 {
						seen[s] = true
					}
				}
			}
		}
		if pass {
			continue
		}
		vals := make([]string, 0, len(seen))
		for s := range seen {
			vals = append(vals, s)
		}
		sort.Strings(vals)
		more := ""
		if len(vals) > 10 {
			vals, more = vals[:10], ", ..."
		}
		return fmt.Sprintf("no row matches %s; values in %s: %s%s", c.raw, strings.Join(fields[i], "."), strings.Join(vals, ", "), more)
	}
	return "no row matches all conditions together"
}

// onlyList returns the key of the one list in o, if there is exactly one.
func onlyList(o obj) (string, bool) {
	k, n := "", 0
	for _, e := range o {
		if _, ok := e.V.([]any); ok {
			k, n = e.K, n+1
		}
	}
	return k, n == 1
}
