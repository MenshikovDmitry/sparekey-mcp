package mcpsrv

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"sparekey-mcp/internal/core"
	"sparekey-mcp/internal/proxy"
)

// Every failure an agent sees has the same shape: a short kind, a one-line
// hint and whether retrying makes sense. Nothing internal (stack traces,
// addresses, Go error text from the network stack) and never the token.

func errBlock(kind, hint string, retryable bool, extra ...kv) obj {
	o := obj{{"kind", kind}, {"hint", hint}, {"retryable", retryable}}
	return append(o, extra...)
}

func errorResult(kind, hint string, retryable bool, extra ...kv) *mcp.CallToolResult {
	return errResult(renderCompact(obj{{"error", errBlock(kind, hint, retryable, extra...)}}))
}

// callErr turns an engine or proxy error into an agent-facing error.
func callErr(err error) *mcp.CallToolResult {
	var d *core.Denied
	var pa *core.PendingApproval
	var ue *proxy.UpstreamError
	var re *proxy.RequestError
	switch {
	case errors.As(err, &pa):
		extra := []kv{{"approval_id", pa.ID}}
		if pa.URL != "" {
			extra = append(extra, kv{"approval_url", pa.URL})
		}
		return errorResult("approval_pending", pa.Msg, true, extra...)
	case errors.As(err, &d):
		return errorResult("denied", d.Msg, false)
	case errors.As(err, &ue):
		return errorResult(ue.Kind, ue.Hint, ue.Retryable)
	case errors.As(err, &re):
		return errorResult(re.Kind, re.Hint, false)
	}
	return errorResult("sparekey_error", "sparekey could not make the call: "+firstLine(err.Error()), false)
}

// callErrFor is callErr for a call that may have reached the API. A POST or
// PATCH that timed out or lost its connection may have been applied, so
// retrying could make the change twice.
func callErrFor(err error, method string) *mcp.CallToolResult {
	var ue *proxy.UpstreamError
	if errors.As(err, &ue) && ue.Retryable && !idempotent(method) {
		switch ue.Kind {
		case "timeout", "connection_reset", "network", "cancelled":
			return errorResult(ue.Kind, ue.Hint+" This was a "+strings.ToUpper(method)+", which may or may not have been applied: read the object back before retrying.", false)
		}
	}
	return callErr(err)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	if len(s) > 200 {
		s, _ = cutText(s, 0, 200)
	}
	return s
}

// safe keeps one bad call from taking the server down.
func safe[In any](h func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error)) func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (res *mcp.CallToolResult, out any, err error) {
		defer func() {
			if r := recover(); r != nil {
				log.Printf("sparekey: tool %s panicked: %v\n%s", req.Params.Name, r, debug.Stack())
				res, out, err = errorResult("internal", "sparekey hit an internal error on this call (logged for the user). Try a different request.", false), nil, nil
			}
		}()
		ctx = core.WithOwner(ctx, ownerOf(req))
		if req.Extra != nil && req.Extra.TokenInfo != nil {
			ctx = core.WithCaller(ctx, keyID(req))
			if req.Extra.TokenInfo.Extra["oauth"] != true {
				ctx = core.WithKey(ctx, keyID(req)) // OAuth grants have no per-key rules
			}
			ctx = core.WithLimit(ctx, limitOf(req.Extra.TokenInfo))
		}
		return h(ctx, req, in)
	}
}

// statusError describes an HTTP error status from the API for a call made
// with method.
func statusError(method string, status int, headers map[string]string, parsed any, bodyText string) obj {
	retry := headers["Retry-After"]
	var kind, hint string
	retryable := false
	switch {
	case status == 400:
		kind, hint = "bad_request", "The API rejected the request as malformed. Check the body, query and types against the API docs."
	case status == 401:
		kind, hint = "auth", "The API did not accept the credential (wrong, expired or revoked token). The user must update it in the sparekey UI; retrying won't help."
	case status == 403:
		kind, hint = "forbidden", "The credential works but lacks permission for this call (scope or role). The user must grant it in the API; retrying won't help."
	case status == 404:
		kind, hint = "not_found", "No such path or object on the API. Check the path and IDs (search lists allowed paths); the object may have been deleted."
	case status == 405:
		kind, hint = "method_not_allowed", "The API does not support this method on this path."
	case status == 406 || status == 415:
		kind, hint = "unsupported_format", "The API rejects the request or response format. Check Content-Type and Accept; search shows the types the API docs declare (accept, content_type)."
	case status == 408:
		kind, hint, retryable = "timeout", "The API timed out waiting for the request. Retrying may help.", true
	case status == 409:
		kind, hint = "conflict", "The request conflicts with the object's current state (duplicate, or changed meanwhile). Read it again and retry with fresh data."
	case status == 410:
		kind, hint = "gone", "The object or endpoint no longer exists."
	case status == 413:
		kind, hint = "too_large", "The API says the request is too large. Send less."
	case status == 422:
		kind, hint = "validation", "The API rejected some fields. Fix them and send again."
	case status == 429:
		kind, hint, retryable = "rate_limited", "The API's rate limit is reached. Wait before calling again.", true
	case status == 502 || status == 503 || status == 504:
		kind, hint, retryable = "api_unavailable", "The API, or a gateway in front of it, is down or overloaded. Retry later.", true
	case status >= 500:
		kind, hint, retryable = "api_error", "The API failed with an internal error. Retrying may help; if it repeats, this request may trigger a bug in the API.", true
	default:
		kind, hint = "client_error", fmt.Sprintf("The API refused the request with HTTP %d.", status)
	}
	// A server error or timeout on POST or PATCH may come after the change
	// was made; a blind retry can write it twice. 429 means not processed.
	if retryable && status != 429 && !idempotent(method) {
		retryable = false
		hint += " This was a " + strings.ToUpper(method) + ", which may or may not have been applied: read the object back before retrying."
	}
	var extra []kv
	if retry != "" && (retryable || status == 429 || status == 408 || status >= 500) {
		extra = append(extra, kv{"retry_after", retry})
	}
	if a := headers["Allow"]; a != "" && status == 405 {
		extra = append(extra, kv{"allowed_methods", a})
	}
	msg, fields := errorDetails(parsed)
	if msg == "" && parsed == nil {
		msg = htmlTitle(bodyText)
	}
	if msg != "" {
		extra = append(extra, kv{"message", msg})
	}
	if len(fields) > 0 {
		extra = append(extra, kv{"fields", strings.Join(fields, "; ")})
	}
	return errBlock(kind, hint, retryable, extra...)
}

// idempotent reports whether sending method twice has the same effect as
// once (RFC 9110 9.2.2), so a failed call is safe to retry.
func idempotent(method string) bool {
	switch strings.ToUpper(method) {
	case "GET", "HEAD", "PUT", "DELETE", "OPTIONS":
		return true
	}
	return false
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func htmlTitle(s string) string {
	if m := titleRe.FindStringSubmatch(s); m != nil {
		return short(strings.Join(strings.Fields(m[1]), " "), 160)
	}
	return ""
}

func short(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		s, _ = cutText(s, 0, n)
		s += "…"
	}
	return s
}

// errorDetails pulls a message and per-field errors out of the common error
// body shapes: Laravel/Rails {message, errors:{field:[...]}}, JSON:API
// {errors:[{detail, source:{pointer}}]}, FastAPI {detail:[{loc, msg}]},
// RFC 7807 {title, detail, invalid-params:[{name, reason}]} and plain
// {error/message}.
func errorDetails(v any) (string, []string) {
	o, ok := v.(obj)
	if !ok {
		return "", nil
	}
	str := func(x any) string {
		switch t := x.(type) {
		case string:
			return t
		case obj:
			for _, k := range []string{"message", "msg", "detail", "description"} {
				if s, ok := t.get(k); ok {
					if ss, ok := s.(string); ok {
						return ss
					}
				}
			}
		}
		return ""
	}
	var msg string
	for _, k := range []string{"message", "error_description", "error", "title", "detail"} {
		if x, ok := o.get(k); ok {
			if s := str(x); s != "" {
				msg = s
				break
			}
		}
	}
	var fields []string
	addField := func(name, m string) {
		if m == "" || len(fields) >= 10 {
			return
		}
		if name != "" {
			m = name + ": " + m
		}
		fields = append(fields, short(m, 140))
	}
	listMsg := func(x any) string {
		if l, ok := x.([]any); ok {
			var ms []string
			for _, e := range l {
				if s := str(e); s != "" {
					ms = append(ms, s)
				}
			}
			return strings.Join(ms, ", ")
		}
		return str(x)
	}
	itemName := func(e obj) string {
		for _, k := range []string{"field", "name", "param", "parameter", "path", "property"} {
			if x, ok := e.get(k); ok {
				if s, ok := x.(string); ok {
					return s
				}
			}
		}
		if src, ok := e.get("source"); ok {
			if so, ok := src.(obj); ok {
				for _, k := range []string{"pointer", "parameter"} {
					if x, ok := so.get(k); ok {
						if s, ok := x.(string); ok {
							return strings.TrimPrefix(strings.TrimPrefix(s, "/data/attributes/"), "/")
						}
					}
				}
			}
		}
		if loc, ok := e.get("loc"); ok {
			if l, ok := loc.([]any); ok {
				var parts []string
				for _, p := range l {
					if s := cell(p); s != "body" && s != "query" {
						parts = append(parts, strings.Trim(s, `"`))
					}
				}
				return strings.Join(parts, ".")
			}
		}
		return ""
	}
	for _, k := range []string{"errors", "invalid-params", "invalid_params", "violations", "detail", "details", "fieldErrors"} {
		x, ok := o.get(k)
		if !ok {
			continue
		}
		switch t := x.(type) {
		case obj:
			keys := make([]string, 0, len(t))
			for _, e := range t {
				keys = append(keys, e.K)
			}
			sort.Strings(keys)
			for _, key := range keys {
				val, _ := t.get(key)
				addField(key, listMsg(val))
			}
		case []any:
			for _, e := range t {
				if eo, ok := e.(obj); ok {
					m := str(eo)
					if m == "" {
						if r, ok := eo.get("reason"); ok {
							m, _ = r.(string)
						}
					}
					addField(itemName(eo), m)
				} else if s, ok := e.(string); ok {
					addField("", s)
				}
			}
		}
	}
	if msg != "" {
		msg = short(msg, 200)
	}
	return msg, fields
}
