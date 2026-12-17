package core

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// nearMiss explains a denied call that an allowed endpoint almost covers,
// as one sentence, or "". It only names endpoints search already shows
// this caller (AllowedOps, so key limits apply), never other rules.
func (e *Engine) nearMiss(ctx context.Context, svc *store.Service, dc *decider, m, p string) string {
	ops, err := e.AllowedOps(ctx, svc, "", "")
	if err != nil {
		return ""
	}
	var cands []AllowedOp
	for _, op := range ops {
		if (op.Method == m || op.Method == "*") && rules.ValidatePattern(op.Path) == nil {
			cands = append(cands, op)
		}
	}
	// Sorted, so the hint is the same on every call.
	slices.SortFunc(cands, func(a, b AllowedOp) int { return strings.Compare(a.Path, b.Path) })

	// A one-segment placeholder where the path has several: the commonest
	// miss. Name it only if widening it would really let the call through.
	for _, op := range cands {
		i := rules.Spans(op.Path, p, dc.fold)
		if i <= 0 { // widening a first segment would open the whole API
			continue
		}
		segs := rules.Segments(op.Path)
		wide := "/" + strings.Join(append(segs[:i:i], "**"), "/")
		if !dc.widened(m, wide).permitted(m, p) {
			continue
		}
		return fmt.Sprintf("The closest allowed endpoint is %s %s, but %s matches one path segment only; the user can widen it in the sparekey UI (e.g. to %s).", op.Method, op.Path, segs[i], wide)
	}
	best, bestN := "", 0
	for _, op := range cands {
		if n := rules.LiteralPrefix(op.Path, p, dc.fold); n > bestN {
			best, bestN = op.Method+" "+op.Path, n
		}
	}
	if best != "" {
		return fmt.Sprintf("The closest allowed endpoint is %s, which does not cover this path.", best)
	}
	return ""
}

// near puts a nearMiss sentence into a deny message.
func near(s string) string {
	if s == "" {
		return ""
	}
	return " " + s
}

// widened is d with an allow rule for m on pattern added, for the service
// and, where the key is limited to a set, for the key too: what the user
// would have after widening a rule.
func (d *decider) widened(m, pattern string) *decider {
	r := rules.Rule{Method: m, Pattern: pattern, Effect: rules.Allow}
	w := *d
	w.svc = append(slices.Clone(d.svc), r)
	if d.keyAllow {
		w.key = append(slices.Clone(d.key), r)
	}
	return &w
}
