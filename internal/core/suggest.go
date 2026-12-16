package core

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// MaxSuggestPerCall caps how many paths one suggest_paths call may send.
const MaxSuggestPerCall = 50

// SuggestItem is one path an agent proposes. It is only a proposal: it never
// becomes a rule unless the user approves it in the admin UI.
type SuggestItem struct {
	Method string `json:"method" jsonschema:"GET, POST, PUT, PATCH or DELETE"`
	Path   string `json:"path" jsonschema:"path below the service base URL, e.g. /repos/{owner}/{repo}/issues; use {name} for variable segments"`
	Note   string `json:"note,omitempty" jsonschema:"what the endpoint does, in a few words (max 200 characters)"`
}

type SuggestInput struct {
	Service string        `json:"service" jsonschema:"service name from list_services"`
	Paths   []SuggestItem `json:"paths" jsonschema:"endpoints you know this API has (max 50 per call)"`
}

type SuggestSkip struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type SuggestResult struct {
	Service string        `json:"service"`
	Added   int           `json:"added"`
	Skipped []SuggestSkip `json:"skipped,omitempty"`
	Message string        `json:"message"`
}

func cleanNote(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

var templateSeg = regexp.MustCompile(`^\{[A-Za-z0-9_-]{1,64}\}$`)

// suggestPath validates a proposed path: a concrete path or a template with
// {name} segments; no globs.
func suggestPath(p string) (string, error) {
	if len(p) > 300 {
		return "", fmt.Errorf("path too long")
	}
	if err := rules.ValidatePattern(p); err != nil {
		return "", err
	}
	segs := rules.Segments(p)
	for _, seg := range segs {
		if seg == "*" || seg == "**" {
			return "", fmt.Errorf("wildcards are not allowed; list concrete endpoints, using {name} for variable parts")
		}
	}
	if len(segs) == 0 || strings.HasPrefix(segs[0], "{") {
		return "", fmt.Errorf("the first path segment must be literal (e.g. /repos/{owner}), not a {variable}")
	}
	// A {name} must be a whole segment; check the rest as a concrete path.
	concrete := make([]string, len(segs))
	for i, seg := range segs {
		if strings.ContainsAny(seg, "{}") {
			if !templateSeg.MatchString(seg) {
				return "", fmt.Errorf("segment %q: a {name} must be a whole segment of letters, digits, _ or -", seg)
			}
			concrete[i] = "x"
		} else {
			concrete[i] = seg
		}
	}
	if _, err := rules.Canonical("/" + strings.Join(concrete, "/")); err != nil {
		return "", err
	}
	return p, nil
}

// Suggest records proposed endpoints for review. It cannot create or change rules.
func (e *Engine) Suggest(ctx context.Context, agent string, in SuggestInput) (*SuggestResult, error) {
	a := &store.Audit{OwnerID: Owner(ctx), Agent: agent, Service: in.Service, Method: "SUGGEST", Decision: "suggest"}
	svc, err := e.Service(ctx, in.Service)
	if err != nil {
		return nil, err
	}
	if svc == nil {
		a.Decision, a.Error = "deny", "unknown service"
		e.S.AddAudit(a)
		return nil, &Denied{fmt.Sprintf("unknown service %q (call list_services)", in.Service)}
	}
	if len(in.Paths) == 0 {
		return nil, &Denied{"paths is empty"}
	}
	if len(in.Paths) > MaxSuggestPerCall {
		return nil, &Denied{fmt.Sprintf("at most %d paths per call; split them into several calls", MaxSuggestPerCall)}
	}
	dc, err := e.decider(ctx, svc)
	if err != nil {
		return nil, err
	}
	res := &SuggestResult{Service: svc.Name}
	var ok []store.Suggested
	seen := map[string]bool{}
	declined := map[string]bool{}
	if dl, err := e.S.DeclinedList(svc.ID); err == nil {
		for _, x := range dl {
			declined[x.Method+" "+x.Path] = true
		}
	}
	for _, x := range in.Paths {
		m, err := rules.NormMethod(x.Method)
		if err != nil {
			res.Skipped = append(res.Skipped, SuggestSkip{x.Method, x.Path, err.Error()})
			continue
		}
		p, err := suggestPath(x.Path)
		if err != nil {
			res.Skipped = append(res.Skipped, SuggestSkip{m, x.Path, err.Error()})
			continue
		}
		if seen[m+" "+p] {
			continue
		}
		seen[m+" "+p] = true
		if r, byKey := dc.decide(m, p); r != nil && r.Effect == rules.Allow {
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, "already allowed"})
			continue
		} else if ExplicitDeny(r) {
			why := "the user explicitly denied this; ask them directly if you really need it"
			if byKey {
				why = "the user explicitly denied this for this agent key; ask them directly if you really need it"
			}
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, why})
			continue
		}
		if declined[m+" "+p] {
			res.Skipped = append(res.Skipped, SuggestSkip{m, p, "the user declined this recently; ask them directly if you really need it"})
			continue
		}
		ok = append(ok, store.Suggested{Method: m, Path: p, Note: cleanNote(x.Note)})
	}
	added, full, err := e.S.AddSuggested(svc.ID, agent, KeyID(ctx), ok)
	if err != nil {
		return nil, err
	}
	res.Added = added
	if dup := len(ok) - added; dup > 0 && !full {
		res.Skipped = append(res.Skipped, SuggestSkip{"", "", fmt.Sprintf("%d already waiting for review", dup)})
	}
	if full {
		res.Skipped = append(res.Skipped, SuggestSkip{"", "", fmt.Sprintf("review queue for this service is full (%d); the user needs to review it first", store.MaxSuggested)})
	}
	res.Message = "Suggestions are not permissions. The user allows or declines each path separately in the sparekey UI; search shows what is still pending_user_review and what was declined_by_user (search with wait=25 to wait for the review). Do not retry a path with http_request until search lists it."
	first := ""
	if len(ok) > 0 {
		first = ok[0].Method + " " + ok[0].Path
	}
	a.Path = first
	a.Rule = fmt.Sprintf("added %d of %d", added, len(in.Paths))
	e.S.AddAudit(a)
	return res, nil
}
