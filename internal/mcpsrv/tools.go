package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/store"
)

const (
	defaultMaxChars = 6000
	errorBodyChars  = 1500
)

// MaxOutputChars is the most an agent may ask for per call (SPAREKEY_MAX_OUTPUT_CHARS).
var MaxOutputChars = 60000

const maxPattern = 200

func glob(p string, anchored bool) (*regexp.Regexp, error) {
	if len(p) > maxPattern {
		return nil, fmt.Errorf("pattern longer than %d characters", maxPattern)
	}
	q := strings.ReplaceAll(regexp.QuoteMeta(strings.ToLower(p)), `\*`, ".*")
	if anchored {
		q = "^" + q + "$"
	}
	return regexp.Compile(q)
}

type searchRow struct {
	Service string `json:"service"`
	core.AllowedOp
	Note      string `json:"note,omitempty"`       // the user's
	AgentNote string `json:"agent_note,omitempty"` // an agent's, unchecked
	Stale     bool   `json:"note_may_be_outdated,omitempty"`
}

// noteKey labels a note by who wrote it: agents' notes are unchecked.
func noteKey(n *store.PathNote) string {
	if n.By != "" {
		return "agent_note"
	}
	return "note"
}

func withNote(r *searchRow, n store.PathNote) {
	if n.By != "" {
		r.AgentNote = n.Note
	} else {
		r.Note = n.Note
	}
	r.Stale = n.Stale()
}

func search(ctx context.Context, e *core.Engine, in searchIn) (any, error) {
	if in.Path == "" && in.Keyword == "" && in.Service == "" && in.Method == "" {
		return nil, errors.New("give at least one of service, path, keyword or method; list_services shows what there is")
	}
	svcs, err := e.Services(ctx)
	if err != nil {
		return nil, err
	}
	var svcRe, pathRe *regexp.Regexp
	if in.Service != "" {
		if svcRe, err = glob(in.Service, true); err != nil {
			return nil, fmt.Errorf("service: %w", err)
		}
	}
	prefix := ""
	if in.Path != "" {
		p := "/" + strings.TrimLeft(in.Path, "/")
		if strings.Contains(p, "*") {
			if pathRe, err = glob(p, true); err != nil {
				return nil, fmt.Errorf("path: %w", err)
			}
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
		re, err := glob(w, false)
		if err != nil {
			return nil, fmt.Errorf("keyword: %w", err)
		}
		words = append(words, re)
	}
	method := searchMethod(in.Method)
	type hit struct {
		svc      *store.Service
		all      []core.AllowedOp // every method: what the service allows at all
		byMethod int              // of those, how many the method filter keeps
		ops      []core.AllowedOp
	}
	var hits []hit
	total := 0
	for _, svc := range svcs {
		if svcRe != nil && !svcRe.MatchString(strings.ToLower(svc.Name)) {
			continue
		}
		all, err := e.AllowedOps(ctx, svc, "", "")
		if err != nil {
			return nil, err
		}
		var ops []core.AllowedOp
		byMethod := 0
	next:
		for _, op := range all {
			if !methodCovers(op.Method, method) {
				continue
			}
			byMethod++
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
		hits = append(hits, hit{svc, all, byMethod, ops})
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
		if fs := fileSettings(h.svc); fs != "" {
			res = append(res, kv{"files", fs})
		}
		if in.Path == "" && in.Keyword == "" && method == "" {
			if len(h.svc.Ops) > 0 {
				if d := len(h.svc.Ops) - e.CountAllowedSpecOps(ctx, h.svc); d > 0 {
					res = append(res, kv{"not_allowed_in_spec", d})
				}
			}
		}
		pend, _ := e.S.SuggestedList(h.svc.ID)
		switch {
		case h.svc.Off != 0:
			res = append(res, kv{"hint", "This service is switched off: the user turned it off in the sparekey UI, so nothing is allowed until they switch it on. Tell the user if you need it; don't suggest paths for it."})
		case len(h.all) == 0 && len(pend) > 0:
			res = append(res, kv{"hint", fmt.Sprintf("Nothing is allowed on this service yet, and %d suggested paths are waiting for the user's review. Ask the user to approve them in the sparekey UI (search with wait=25 returns as soon as they do); do not propose them again.", len(pend))})
		case len(h.all) == 0 && len(h.svc.Ops) > 0:
			res = append(res, kv{"hint", fmt.Sprintf("Nothing is allowed for you on this service yet. Its API spec lists %d endpoints; propose the ones you need with suggest_paths (real paths from the API docs or what you know), and the user approves them in the sparekey UI.", len(h.svc.Ops))})
		case len(h.all) == 0:
			res = append(res, kv{"hint", "Nothing is allowed on this service yet. Work out the endpoints you need (API docs, source code or what you know) and propose them with suggest_paths; the user approves them in the sparekey UI."})
		}
		for _, op := range h.all {
			if strings.Contains(op.Path, "?") {
				res = append(res, kv{"query_rules", "A path with ?name=value only allows calls that send each of those names once in query with that value (* = any value). Call the part before ?, put the names in query, never in the body."})
				break
			}
		}
		if len(h.svc.Ops) == 0 {
			res = append(res, kv{"no_api_spec", "This service has no API spec, so search only shows allowed paths. If the API publishes an OpenAPI spec, ask the user to import it in the sparekey UI: search then shows every endpoint with its parameters. If calling a path took something not obvious, save a short note on it with suggest_paths."})
		}
		if len(pend) > 0 {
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
	var loose []string // notes on paths no listed operation names exactly
	stale := false
	for _, h := range hits {
		notes, _ := e.S.PathNotes(h.svc.ID)
		byKey := map[string]store.PathNote{}
		for _, n := range notes {
			byKey[n.Method+" "+n.Path] = n
		}
		for _, op := range h.ops {
			row := searchRow{Service: h.svc.Name, AllowedOp: op}
			if n, ok := byKey[op.Method+" "+op.Path]; ok {
				withNote(&row, n)
				stale = stale || n.Stale()
				delete(byKey, op.Method+" "+op.Path)
			}
			rows = append(rows, row)
		}
		if len(hits) == 1 && len(h.ops) > 0 {
			for _, n := range notes {
				if _, left := byKey[n.Method+" "+n.Path]; !left || !methodCovers(n.Method, method) || !under(n.Path) {
					continue
				}
				who := "agent's note"
				if n.By == "" {
					who = "note"
				}
				if n.Stale() {
					who += ", may be out of date"
					stale = true
				}
				loose = append(loose, fmt.Sprintf("%s %s (%s): %s", n.Method, n.Path, who, n.Note))
			}
		}
	}
	if len(loose) > 0 {
		res = append(res, kv{"path_notes", loose})
	}
	if stale {
		res = append(res, kv{"note_hint", "A note marked out of date covers calls that worked before and now keep failing (400, 415 or 422). If you find what changed, send the corrected note with suggest_paths."})
	}
	res = append(res, kv{"matches", len(rows)})
	if len(rows) == 0 {
		switch {
		case len(hits) == 1 && len(hits[0].all) > 0 && method != "" && hits[0].byMethod == 0:
			res = append(res, kv{"hint", fmt.Sprintf("No allowed %s operation on this service; %d other operations are allowed. If the API has the endpoint you need, propose it with suggest_paths.", method, len(hits[0].all))})
		case len(hits) != 1 || len(hits[0].all) > 0:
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

// searchMethod is search's method filter: upper case, HEAD read as GET
// (rules do), and "" for none or "*" (any method).
func searchMethod(m string) string {
	m = strings.ToUpper(strings.TrimSpace(m))
	switch m {
	case "*":
		return ""
	case "HEAD":
		return "GET"
	}
	return m
}

// methodCovers reports whether an operation listed with opMethod is one
// the filter keeps; a "*" rule allows every method.
func methodCovers(opMethod, filter string) bool {
	return filter == "" || opMethod == "*" || strings.EqualFold(opMethod, filter)
}

// waitForReview blocks up to in.Wait seconds while the named service has
// pending suggestions, returning as soon as the user reviews any of them.
// maxWait stays under the 30 s request timeout many MCP clients use.
const maxWait = 25

func waitForReview(ctx context.Context, e *core.Engine, in searchIn) {
	if in.Wait <= 0 || in.Service == "" || strings.Contains(in.Service, "*") {
		return
	}
	svc, err := e.Service(ctx, in.Service)
	if err != nil || svc == nil {
		return
	}
	select {
	case waitSlots <- struct{}{}:
		defer func() { <-waitSlots }()
	default:
		return // too many agents waiting already; answer now
	}
	count := func() int { l, _ := e.S.SuggestedList(svc.ID); return len(l) }
	start := count()
	if start == 0 {
		return
	}
	t := time.NewTimer(time.Duration(min(in.Wait, maxWait)) * time.Second)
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

// waitForService waits up to wait seconds for the user to act on a pending
// service proposal, then says what came of it.
func waitForService(ctx context.Context, e *core.Engine, res *core.ServiceSuggestResult, wait int) {
	if res.Status != "pending" || wait <= 0 {
		return
	}
	owner := core.Owner(ctx)
	settled := func() bool {
		x, err := e.S.SuggestedServiceByID(owner, res.ID)
		return err == nil && (x == nil || x.Declined > 0)
	}
	if !settled() {
		select {
		case waitSlots <- struct{}{}:
			defer func() { <-waitSlots }()
		default:
			return
		}
		t := time.NewTimer(time.Duration(min(wait, maxWait)) * time.Second)
		defer t.Stop()
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
	loop:
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				res.Message = fmt.Sprintf("Still waiting for the user's review after %ds. Show the user review_url (if given); call again with just the name and wait=25 to keep waiting. After a few tries, stop and tell the user it waits for them.", min(wait, maxWait))
				return
			case <-tick.C:
				if settled() {
					break loop
				}
			}
		}
	}
	switch x, _ := e.S.SuggestedServiceByID(owner, res.ID); {
	case x != nil && x.Declined > 0:
		res.Status, res.Paths, res.Message = "declined", 0, "The user declined this service. If you really need it, ask them: they can press Review again next to it on the Services page."
	case x == nil:
		if svc, _ := e.Service(ctx, res.Name); svc != nil {
			res.Status, res.Message = "created", "The user created the service. Use it as usual: search shows what is allowed; proposed paths wait for their review (search with wait=25)."
		} else {
			res.Status, res.Message = "reviewed", "The user reviewed the proposal, but this agent can't use a service named "+res.Name+" yet; list_services shows what it can use."
		}
	}
}

// waitSlots caps how many search calls may wait for a review at once.
var waitSlots = make(chan struct{}, 16)

func budget(n int) int {
	if n <= 0 {
		return defaultMaxChars
	}
	return min(n, MaxOutputChars)
}

func cutText(s string, offset, n int) (string, int) {
	offset, n = max(offset, 0), max(n, 0)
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
	in.Offset = max(in.Offset, 0)
	render := renderCompact
	kid := keyID(req)
	var h *held
	res := obj{}
	truncated := false
	status, errAt := 0, -1
	var problem obj
	if in.Handle != "" {
		if h = handles.get(in.Handle, kid); h == nil {
			return errResult("unknown or expired handle (handles last 10 minutes and only work for the key that made the call); call the endpoint again")
		}
		if !e.StillAllowed(ctx, h.service, h.method, h.path, h.query) {
			return errResult("the rules no longer allow the call this handle came from")
		}
		res = append(res, kv{"handle", in.Handle})
	} else {
		if in.Service == "" || in.Method == "" || in.Path == "" {
			return errResult("service, method and path are required (or a handle from an earlier result)")
		}
		ci := core.CallInput{Service: in.Service, Method: in.Method, Path: in.Path, Query: in.Query, Headers: in.Headers, Body: in.Body, Summary: in.Summary}
		if in.BodyFile != "" || len(in.Form) > 0 || len(in.FormFiles) > 0 {
			release, r := fileBody(ctx, e, req, in, &ci)
			defer release()
			if r != nil {
				return r
			}
		}
		resp, err := e.Call(ctx, agentName(req), ci)
		if err != nil {
			return callErrFor(err, in.Method)
		}
		ct := strings.ToLower(resp.Headers["Content-Type"])
		h = &held{keyID: kid, service: in.Service, method: in.Method, path: in.Path, query: in.Query, body: resp.Body, headers: resp.Headers,
			isJSON: !resp.Truncated && resp.BodyEncoding == "" && strings.Contains(ct, "json"), redact: resp.Redact, auditID: resp.AuditID}
		status = resp.Status
		res = append(res, kv{"status", resp.Status})
		errAt = len(res)
		if strings.Contains(ct, "json") && resp.Body == "" && expectsData(in.Method, resp.Status) {
			problem = errBlock("empty_body", "The API declared JSON but sent an empty body.", false)
		}
		hdr := obj{}
		for _, k := range []string{"Location", "ETag", "Last-Modified", "Retry-After"} {
			if v := resp.Headers[k]; v != "" {
				hdr = append(hdr, kv{k, v})
			}
		}
		for _, k := range []string{"Upload-Offset", "Upload-Length", "Upload-Expires", "Tus-Max-Size"} { // tus uploads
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
		if len(resp.Dropped) > 0 {
			// Silent drops make failures (412, 400) look like API bugs.
			res = append(res, kv{"dropped_headers", strings.Join(resp.Dropped, ", ") + " (not sent: only allowed headers pass; an admin can allow more per service, except auth, cookie and connection headers)"})
		}
		if resp.Redacted {
			res = append(res, kv{"redacted", true})
		}
		if resp.Status >= 200 && resp.Status < 300 && isHTML(ct) && !acceptsHTML(ctx, e, in) {
			// Many APIs answer a missing Accept with their web UI: a 200 that
			// is no data, easy to misread as an empty or odd result.
			res = append(res, kv{"warning", "The API sent a web page (HTML), not data. It may need an Accept header such as application/json; the user can set a default Accept header on the service in sparekey, or send Accept yourself."})
		}
		if n := resp.Note; n != nil && resp.Status >= 400 {
			// The note may be why the request is wrong, or out of date.
			res = append(res, kv{noteKey(n), n.Note}, kv{"note_hint", "That is the note on " + n.Method + " " + n.Path + ". If it is wrong, send the corrected note with suggest_paths (same method and path)."})
		}
		if resp.Raw != nil {
			return binaryResult(e, kid, in, resp, res, errAt)
		}
		truncated = resp.Truncated
	}
	mc := budget(in.MaxChars)
	if status >= 400 && in.MaxChars <= 0 {
		mc = errorBodyChars // error bodies stay short; the handle has the rest
	}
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
	overBudget := false // a note already gives the size
	isJSON := h.isJSON
	if isJSON {
		var err error
		if parsed, err = decodeOrdered([]byte(h.body)); err != nil {
			isJSON, parsed = false, nil
			if h.body != "" && status < 400 {
				problem = errBlock("invalid_json", "The API declared JSON but the body does not parse (often an HTML error page or a cut body); it is shown as text.", false)
			}
		}
	}
	if isJSON {
		if hint := pagingHint(h.headers, parsed); hint != "" && in.Handle == "" {
			res = append(res, kv{"paging", hint})
		}
		doc := parsed
		var werr error
		if in.Where != "" {
			var w whereResult
			if doc, w, werr = applyWhere(parsed, in.Where); werr == nil {
				res = append(res, kv{"matched", w.matched()})
				if w.noMatch != "" {
					res = append(res, kv{"note", w.noMatch})
				}
			}
		}
		var v any
		err := werr
		if err == nil {
			v, err = pick(doc, in.Pick)
		}
		if err == nil && in.Tidy {
			v = tidy(v)
		}
		base := in.Pick
		if err != nil {
			base = ""
			id := stash()
			what := "select"
			if werr != nil {
				what = "where"
			}
			res = append(res, kv{"note", what + " failed: " + err.Error() + ". Try again with handle " + id + " (no new API call); this is the outline."}, kv{"syntax", syntaxGuide})
			v = outline(parsed, 0, 2)
		} else if miss := missingFields(v, in.Pick); len(miss) > 0 {
			res = append(res, kv{"note", "missing or empty everywhere in the result: " + strings.Join(miss, ", ")})
		}
		f := fit(v, render, mc, base)
		bodyText = f.Text
		again := ""
		if in.Where != "" {
			again = " where=" + in.Where
		}
		switch {
		case f.Shown != "":
			overBudget = true
			id := stash()
			next := fmt.Sprintf("handle=%s%s select=%s", id, again, f.More)
			if f.More == "" {
				next = fmt.Sprintf("handle=%s%s with a higher max_chars (up to %d)", id, again, MaxOutputChars)
			}
			res = append(res, kv{"note", fmt.Sprintf("Result is %d chars, over the %d budget. Showing %s. Next: %s; or select only the fields you need ({a,b}); or ask the API for smaller pages.", len(render(v)), mc, f.Shown, next)})
		case f.Outline:
			overBudget = true
			id := stash()
			res = append(res, kv{"note", fmt.Sprintf("Result is %d chars, over the %d budget; this is its outline (first item of each list). Read parts with handle=%s%s and select (e.g. a key, or a list slice like items.0:20), or raise max_chars (up to %d).", len(render(v)), mc, id, again, MaxOutputChars)})
		}
	} else {
		if in.Pick != "" || in.Where != "" {
			res = append(res, kv{"note", "select and where only work on JSON bodies; use offset"})
		}
		t, end := cutText(h.body, in.Offset, mc)
		bodyText = t
		if htmlErrorPage(status, h.headers, h.body) && in.Handle == "" && in.MaxChars <= 0 {
			// Error pages are mostly CSS and markup; their title is in error.message.
			overBudget = true
			id := stash()
			bodyText = ""
			res = append(res, kv{"note", fmt.Sprintf("Body is a %d-char HTML error page, not shown; its title is in error.message. Read it with handle=%s offset=0.", len(h.body), id)})
		} else if end < len(h.body) {
			overBudget = true
			id := stash()
			res = append(res, kv{"note", fmt.Sprintf("Body is %d chars; showing %d-%d. Next: handle=%s offset=%d.", len(h.body), in.Offset, end, id, end)})
		}
	}
	if !overBudget {
		// Fits the budget: say how big it is, so the next max_chars can be sized.
		res = append(res, kv{"size", fmt.Sprintf("%d of %d chars", len(bodyText), mc)})
	}
	if truncated && problem == nil {
		problem = errBlock("truncated", "The API sent more than this service's response size cap, so the body is cut and may not parse. Ask the API for less (paging or filters).", false)
	}
	if errAt >= 0 {
		var blk kv
		switch {
		case status >= 400:
			blk = kv{"error", statusError(h.method, status, h.headers, parsed, h.body)}
		case problem != nil:
			blk = kv{"problem", problem}
		}
		if blk.K != "" {
			res = append(res[:errAt], append(obj{blk}, res[errAt:]...)...)
		}
	}
	out := renderCompact(res)
	if out != "" {
		out += "\n"
	}
	// Last line of defence: whatever the shaping did (JSON decoding undoes
	// \u escapes, paging hints re-encode query strings), redact again.
	out, _ = h.redact.Apply(out + "body:\n" + bodyText)
	e.S.AddAuditOut(h.auditID, len(out))
	if status >= 400 {
		return errResult(out)
	}
	return raw(out)
}

// isHTML reports whether a Content-Type is a web page.
func isHTML(ct string) bool {
	mt, _, _ := strings.Cut(strings.ToLower(ct), ";")
	mt = strings.TrimSpace(mt)
	return mt == "text/html" || mt == "application/xhtml+xml"
}

// acceptsHTML reports whether the call asked for HTML: the agent's Accept,
// or else the service's default one.
func acceptsHTML(ctx context.Context, e *core.Engine, in httpIn) bool {
	for k, v := range in.Headers {
		if strings.EqualFold(k, "Accept") {
			return strings.Contains(strings.ToLower(v), "html")
		}
	}
	svc, err := e.Service(ctx, in.Service)
	if err != nil || svc == nil {
		return false
	}
	for _, hl := range svc.DefaultHeaders {
		if k, v, ok := strings.Cut(hl, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "Accept") {
			return strings.Contains(strings.ToLower(v), "html")
		}
	}
	return false
}

// htmlErrorPage reports an error answer that is a whole HTML page.
func htmlErrorPage(status int, headers map[string]string, body string) bool {
	return status >= 400 && len(body) > 500 && strings.Contains(strings.ToLower(headers["Content-Type"]), "text/html")
}

// opLine is one method's allowed paths, rendered for list_services.
type opLine struct {
	method string
	text   string
}

// stdMethods are always shown in list_services (so "none" tells an agent not
// to try), in this order; any other method with allowed paths is appended.
var stdMethods = []string{"GET", "POST", "PUT", "DELETE"}

const opsPerMethod = 5

// groupOps turns a service's allowed operations into one line per method:
// up to opsPerMethod path patterns, then "+N more", or "none". The paths
// already reflect this caller's key rules and OAuth grant limits, since they
// come from AllowedOps. A wildcard-method rule counts for every standard
// method, or only GET when the caller may only read.
func groupOps(ops []core.AllowedOp, readOnly bool) []opLine {
	byMethod := map[string][]string{}
	var order []string
	for _, op := range ops {
		ms := []string{strings.ToUpper(op.Method)}
		if ms[0] == "*" {
			ms = stdMethods
			if readOnly {
				ms = []string{"GET"}
			}
		}
		label := op.Path
		if op.Ask {
			label += " (asks the user)"
		}
		for _, m := range ms {
			if slices.Contains(byMethod[m], label) {
				continue
			}
			if _, ok := byMethod[m]; !ok {
				order = append(order, m)
			}
			byMethod[m] = append(byMethod[m], label)
		}
	}
	methods := append([]string{}, stdMethods...)
	for _, m := range order {
		if !slices.Contains(methods, m) {
			methods = append(methods, m)
		}
	}
	var out []opLine
	for _, m := range methods {
		paths := byMethod[m]
		if len(paths) == 0 {
			out = append(out, opLine{m, "none"})
			continue
		}
		shown := paths
		extra := ""
		if len(paths) > opsPerMethod {
			shown = paths[:opsPerMethod]
			extra = fmt.Sprintf(" +%d more", len(paths)-opsPerMethod)
		}
		out = append(out, opLine{m, strings.Join(shown, ", ") + extra})
	}
	return out
}

type checkIn struct {
	ID   string `json:"approval_id" jsonschema:"the approval_id from an approval_pending answer"`
	Wait int    `json:"wait,omitempty" jsonschema:"seconds to wait for the user to decide (max 25)"`
}

// checkApproval reports on a call waiting for the user's approval.
func checkApproval(ctx context.Context, e *core.Engine, in checkIn) *mcp.CallToolResult {
	wait := time.Duration(min(max(in.Wait, 0), maxWait)) * time.Second
	if wait > 0 {
		select {
		case waitSlots <- struct{}{}:
			defer func() { <-waitSlots }()
		default:
			wait = 0 // too many agents waiting already; answer now
		}
	}
	x, err := e.CheckApproval(ctx, strings.TrimSpace(in.ID), wait)
	if err != nil {
		return errorResult("not_found", "No such approval for this connection. It may have expired (after "+fmt.Sprint(int(core.AskTimeout/time.Minute))+" minutes) or sparekey restarted; send the call again to ask again.", false)
	}
	res := obj{{"approval_id", x.ID}, {"state", x.State}, {"what", x.Headline()}, {"call", x.Method + " " + x.Path + " on " + x.Service}}
	switch x.State {
	case core.Pending:
		res = append(res, kv{"hint", "Still waiting for the user. Check again (with wait) or tell the user it is waiting in the sparekey UI under Approvals."})
	case core.Approved:
		res = append(res, kv{"hint", "Approved. Send the exact same call again now (same method, path, query, headers and body); it goes through once."},
			kv{"use_before", time.UnixMilli(x.Expires).UTC().Format(time.RFC3339)})
	case core.Rejected:
		res = append(res, kv{"hint", "The user denied it. Do not send it again unless the user asks you to."})
	case core.Expired:
		res = append(res, kv{"hint", "Nobody decided in time, or the approval was not used in time. Send the call again to ask again."})
	case core.Used:
		res = append(res, kv{"hint", "Already used or already answered. Send the call again to ask again."})
	}
	return text(res)
}

// expectsData says whether an empty body is suspicious. Only a read that
// succeeded with content (200, 203, 206) should carry data; many APIs answer
// a write with an empty 200, 201, 202 or 204, which is success, not a problem.
func expectsData(method string, status int) bool {
	if !strings.EqualFold(method, "GET") {
		return false
	}
	return status == 200 || status == 203 || status == 206
}
