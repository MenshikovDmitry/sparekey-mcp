package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/store"
)

const defaultMaxChars = 6000

// MaxOutputChars is the most an agent may ask for per call (SPAREKEY_MAX_OUTPUT_CHARS).
var MaxOutputChars = 60000

func glob(p string, anchored bool) *regexp.Regexp {
	q := strings.ReplaceAll(regexp.QuoteMeta(strings.ToLower(p)), `\*`, ".*")
	if anchored {
		q = "^" + q + "$"
	}
	return regexp.MustCompile(q)
}

type searchRow struct {
	Service string `json:"service"`
	core.AllowedOp
}

func search(e *core.Engine, in searchIn) (any, error) {
	if in.Path == "" && in.Keyword == "" && in.Service == "" && in.Method == "" {
		return nil, errors.New("give at least one of service, path, keyword or method")
	}
	svcs, err := e.S.Services(e.Owner)
	if err != nil {
		return nil, err
	}
	var svcRe, pathRe *regexp.Regexp
	if in.Service != "" {
		svcRe = glob(in.Service, true)
	}
	prefix := ""
	if in.Path != "" {
		p := "/" + strings.TrimLeft(in.Path, "/")
		if strings.Contains(p, "*") {
			pathRe = glob(p, true)
		} else {
			prefix = strings.TrimRight(p, "/")
		}
	}
	under := func(p string) bool {
		return prefix == "" || strings.EqualFold(p, prefix) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(prefix)+"/")
	}
	var words []*regexp.Regexp
	for i, w := range strings.Fields(in.Keyword) {
		if i == 8 {
			break
		}
		words = append(words, glob(w, false))
	}
	type hit struct {
		svc *store.Service
		all []core.AllowedOp
		ops []core.AllowedOp
	}
	var hits []hit
	total := 0
	for _, svc := range svcs {
		if svcRe != nil && !svcRe.MatchString(strings.ToLower(svc.Name)) {
			continue
		}
		all, err := e.AllowedOps(svc, "", in.Method)
		if err != nil {
			return nil, err
		}
		var ops []core.AllowedOp
	next:
		for _, op := range all {
			if !under(op.Path) || (pathRe != nil && !pathRe.MatchString(strings.ToLower(op.Path))) {
				continue
			}
			hay := strings.ToLower(op.Method + " " + op.Path + " " + op.Summary + " " + op.Params)
			for _, w := range words {
				if !w.MatchString(hay) {
					continue next
				}
			}
			ops = append(ops, op)
		}
		hits = append(hits, hit{svc, all, ops})
		total += len(ops)
	}
	if svcRe != nil && len(hits) == 0 {
		return nil, fmt.Errorf("no service matches %q; call list_services", in.Service)
	}
	res := obj{}
	// One service: add its context (base URL, pending review, how to grow it).
	if len(hits) == 1 {
		h := hits[0]
		res = append(res, kv{"service", h.svc.Name}, kv{"base_url", h.svc.BaseURL}, kv{"allowed_total", len(h.all)})
		if in.Path == "" && in.Keyword == "" && in.Method == "" {
			if len(h.svc.Ops) > 0 {
				if d := len(h.svc.Ops) - e.CountAllowedSpecOps(h.svc); d > 0 {
					res = append(res, kv{"not_allowed_in_spec", d})
				}
			}
		}
		if len(h.all) == 0 {
			res = append(res, kv{"hint", "Nothing is allowed on this service yet. Work out the endpoints you need (API docs, source code or what you know) and propose them with suggest_paths; the user approves them in the sparekey UI."})
		}
		if pend, _ := e.S.SuggestedList(h.svc.ID); len(pend) > 0 {
			list := []string{}
			for i, x := range pend {
				if i == 30 {
					list = append(list, fmt.Sprintf("...%d more", len(pend)-30))
					break
				}
				list = append(list, x.Method+" "+x.Path)
			}
			res = append(res, kv{"pending_user_review", list})
		}
		if dl, _ := e.S.DeclinedList(h.svc.ID); len(dl) > 0 {
			list := []string{}
			for i, x := range dl {
				if i == 30 {
					list = append(list, fmt.Sprintf("...%d more", len(dl)-30))
					break
				}
				list = append(list, x.Method+" "+x.Path)
			}
			res = append(res, kv{"declined_by_user", list})
		}
		// Browsing (no keyword or pattern) a big service: show the tree.
		if len(words) == 0 && pathRe == nil && len(h.ops) > leafLimit {
			at, here, groups := browse(h.ops, prefix, "")
			res = append(res, kv{"path", at}, kv{"groups", toOrdered(groups)},
				kv{"hint", "Too many to list: call again with path set to a group, or add a keyword."})
			if len(here) > 0 {
				res = append(res, kv{"operations", toOrdered(here)})
			}
			return res, nil
		}
	} else if len(words) == 0 && pathRe == nil && prefix == "" && total > pageSize {
		var rows []obj
		for _, h := range hits {
			if len(h.ops) > 0 {
				rows = append(rows, obj{{"service", h.svc.Name}, {"operations", len(h.ops)}})
			}
		}
		return append(res, kv{"matches", total}, kv{"by_service", toOrdered(rows)},
			kv{"hint", "Many matches: add service, path or keyword."}), nil
	}
	var rows []searchRow
	for _, h := range hits {
		for _, op := range h.ops {
			rows = append(rows, searchRow{h.svc.Name, op})
		}
	}
	res = append(res, kv{"matches", len(rows)})
	if len(rows) == 0 {
		if len(hits) != 1 || len(hits[0].all) > 0 {
			res = append(res, kv{"hint", "No allowed operation matches. If the API has the endpoint you need, propose it with suggest_paths."})
		}
		return res, nil
	}
	if in.Cursor > 0 {
		rows = rows[min(in.Cursor, len(rows)):]
	}
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		res = append(res, kv{"next_cursor", in.Cursor + pageSize})
	}
	ops := toOrdered(rows)
	if len(hits) == 1 {
		// The service is already named above; drop it from every row.
		if l, ok := ops.([]any); ok {
			for i, r := range l {
				if o, ok := r.(obj); ok && len(o) > 0 && o[0].K == "service" {
					l[i] = o[1:]
				}
			}
		}
	}
	return append(res, kv{"operations", ops}), nil
}

// waitForReview blocks up to in.Wait seconds while the named service has
// pending suggestions, returning as soon as the user reviews any of them.
func waitForReview(ctx context.Context, e *core.Engine, in searchIn) {
	if in.Wait <= 0 || in.Service == "" || strings.Contains(in.Service, "*") {
		return
	}
	svc, err := e.S.Service(e.Owner, in.Service)
	if err != nil {
		return
	}
	count := func() int { l, _ := e.S.SuggestedList(svc.ID); return len(l) }
	start := count()
	if start == 0 {
		return
	}
	t := time.NewTimer(time.Duration(min(in.Wait, 60)) * time.Second)
	defer t.Stop()
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			return
		case <-tick.C:
			if count() < start {
				return
			}
		}
	}
}

func budget(n int) int {
	if n <= 0 {
		return defaultMaxChars
	}
	return min(n, MaxOutputChars)
}

func cutText(s string, offset, n int) (string, int) {
	if offset >= len(s) {
		return "", len(s)
	}
	for offset > 0 && !utf8.RuneStart(s[offset]) {
		offset--
	}
	end := offset + n
	if end >= len(s) {
		return s[offset:], len(s)
	}
	for end > offset && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[offset:end], end
}

func httpRequest(ctx context.Context, e *core.Engine, req *mcp.CallToolRequest, in httpIn) *mcp.CallToolResult {
	render := renderCompact
	kid := keyID(req)
	var h *held
	res := obj{}
	truncated := false
	if in.Handle != "" {
		if h = handles.get(in.Handle, kid); h == nil {
			return errResult("unknown or expired handle (handles last 10 minutes and only work for the key that made the call); call the endpoint again")
		}
		if !e.StillAllowed(h.service, h.method, h.path) {
			return errResult("the rules no longer allow the call this handle came from")
		}
		res = append(res, kv{"handle", in.Handle})
	} else {
		if in.Service == "" || in.Method == "" || in.Path == "" {
			return errResult("service, method and path are required (or a handle from an earlier result)")
		}
		resp, err := e.Call(ctx, agentName(req), core.CallInput{Service: in.Service, Method: in.Method, Path: in.Path, Query: in.Query, Headers: in.Headers, Body: in.Body})
		if err != nil {
			var d *core.Denied
			if errors.As(err, &d) {
				return errResult(d.Msg)
			}
			return errResult("sparekey: " + err.Error())
		}
		ct := strings.ToLower(resp.Headers["Content-Type"])
		h = &held{keyID: kid, service: in.Service, method: in.Method, path: in.Path, body: resp.Body, headers: resp.Headers,
			isJSON: !resp.Truncated && resp.BodyEncoding == "" && strings.Contains(ct, "json")}
		res = append(res, kv{"status", resp.Status})
		hdr := obj{}
		for _, k := range []string{"Location", "ETag", "Last-Modified", "Retry-After"} {
			if v := resp.Headers[k]; v != "" {
				hdr = append(hdr, kv{k, v})
			}
		}
		for k, v := range resp.Headers {
			if l := strings.ToLower(k); strings.HasPrefix(l, "x-ratelimit-") || strings.HasPrefix(l, "ratelimit-") {
				hdr = append(hdr, kv{k, v})
			}
		}
		if !h.isJSON && ct != "" {
			hdr = append(hdr, kv{"Content-Type", resp.Headers["Content-Type"]})
		}
		if len(hdr) > 0 {
			res = append(res, kv{"headers", hdr})
		}
		if resp.BodyEncoding != "" {
			res = append(res, kv{"body_encoding", resp.BodyEncoding})
		}
		if resp.Redacted {
			res = append(res, kv{"redacted", true})
		}
		truncated = resp.Truncated
	}
	mc := budget(in.MaxChars)
	stash := func() string {
		if in.Handle != "" {
			return in.Handle
		}
		id := handles.put(h)
		res = append(res, kv{"handle", id})
		return id
	}
	var bodyText string
	var parsed any
	isJSON := h.isJSON
	if isJSON {
		var err error
		if parsed, err = decodeOrdered([]byte(h.body)); err != nil {
			isJSON = false
		}
	}
	if isJSON {
		if hint := pagingHint(h.headers, parsed); hint != "" && in.Handle == "" {
			res = append(res, kv{"paging", hint})
		}
		v, err := pick(parsed, in.Pick)
		if err != nil {
			id := stash()
			res = append(res, kv{"note", "pick failed: " + err.Error() + ". Try another pick with handle " + id + "."})
			v = outline(parsed, 0, 2)
		} else if miss := missingFields(v, in.Pick); len(miss) > 0 {
			res = append(res, kv{"note", "missing or empty everywhere in the result: " + strings.Join(miss, ", ")})
		}
		f := fit(v, render, mc, in.Pick)
		bodyText = f.Text
		switch {
		case f.Shown != "":
			id := stash()
			res = append(res, kv{"note", fmt.Sprintf("Result is %d chars, over the %d budget. Showing %s. Next: handle=%s pick=%s; or pick only the fields you need ({a,b}); or ask the API for smaller pages.", len(render(v)), mc, f.Shown, id, f.More)})
		case f.Outline:
			id := stash()
			res = append(res, kv{"note", fmt.Sprintf("Result is %d chars, over the %d budget; this is its outline (first item of each list). Read parts with handle=%s and pick (e.g. a key, or a list slice like items.0:20), or raise max_chars (up to %d).", len(render(v)), mc, id, MaxOutputChars)})
		}
	} else {
		if in.Pick != "" {
			res = append(res, kv{"note", "pick only works on JSON bodies; use offset"})
		}
		t, end := cutText(h.body, in.Offset, mc)
		bodyText = t
		if end < len(h.body) {
			id := stash()
			res = append(res, kv{"note", fmt.Sprintf("Body is %d chars; showing %d-%d. Next: handle=%s offset=%d.", len(h.body), in.Offset, end, id, end)})
		}
	}
	if truncated {
		res = append(res, kv{"truncated", "the API sent more than this service's response size cap, so the body is cut. Ask the API for less (paging or filters)."})
	}
	out := renderCompact(res)
	if out != "" {
		out += "\n"
	}
	return raw(out + "body:\n" + bodyText)
}
