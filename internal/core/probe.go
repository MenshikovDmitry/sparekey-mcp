package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// ProbeResult is one step of "Test connection". It never carries the
// response body or the credential.
type ProbeResult struct {
	Step    int    `json:"step"`
	Kind    string `json:"kind,omitempty"` // check | auth | open | spec
	Base    string `json:"base,omitempty"` // the base URL this step used
	Path    string `json:"path"`
	Status  int    `json:"status,omitempty"`
	MS      int64  `json:"ms"`
	OK      bool   `json:"ok"`
	Verdict string `json:"verdict"` // ok | reachable | denied | none | redirect | server | limited | fail | spec
	Hint    string `json:"hint"`
	Error   string `json:"error,omitempty"`
	NoToken bool   `json:"no_token,omitempty"` // tested without a credential: none is set yet
	// SuggestBase is set when the answer came from a different base URL on
	// the same origin than the one configured, e.g. one with /api/v1 added.
	SuggestBase string `json:"suggest_base,omitempty"`
}

// ProbeStep is one GET the connection test may make. Every step stays on the
// service's own origin, so the credential never goes anywhere new.
type ProbeStep struct {
	Kind string `json:"kind"`
	Base string `json:"base"`
	Path string `json:"path"`
}

type probeCand struct{ prefix, path string }

// Paths that usually need a token come first, since a 2xx there proves both
// the address and the credential. They are common across many APIs, not
// tied to any one product.
var probeAuth = []probeCand{
	{"", "/user"}, {"/api/v1", "/user"}, {"", "/me"}, {"/api/v1", "/about"}, {"/api", "/user"},
	{"/v1", "/me"}, {"", "/about"}, {"/api/v1", "/me"}, {"/api", "/me"}, {"/v1", "/about"},
	{"/api/v2", "/me"}, {"/api/v1", "/version"},
}

// Paths that usually answer without a token: proof the server is there.
var probeOpen = []probeCand{
	{"", "/health"}, {"", "/healthz"}, {"", "/status"}, {"", "/version"}, {"", "/ping"}, {"/api", "/health"}, {"", "/"},
}

const (
	maxAuthProbes = 5
	maxOpenProbes = 2
)

// apiSeg reports whether a path segment looks like an API prefix (api, v1, v2…).
func apiSeg(s string) bool {
	s = strings.ToLower(s)
	if s == "api" || s == "rest" {
		return true
	}
	if len(s) >= 2 && s[0] == 'v' {
		for _, c := range s[1:] {
			if c < '0' || c > '9' {
				return false
			}
		}
		return true
	}
	return false
}

// ProbePlan lists the GETs "Test connection" may make, in order: the user's
// own check path, then token-checking paths, then open health paths, then
// places an API description often lives. Variants with /api or /v1 added or
// removed are ranked by how close they are to the configured base URL.
func ProbePlan(svc *store.Service, check string) []ProbeStep {
	u, err := url.Parse(svc.BaseURL)
	if err != nil || u.Host == "" {
		return []ProbeStep{{"check", svc.BaseURL, "/"}}
	}
	origin := u.Scheme + "://" + u.Host
	bp := strings.TrimRight(u.EscapedPath(), "/")
	root := bp
	for {
		i := strings.LastIndexByte(root, '/')
		if i < 0 || !apiSeg(root[i+1:]) {
			break
		}
		root = root[:i]
	}
	cp := bp[len(root):] // the API prefix the user gave, e.g. /api
	rank := func(p string) int {
		switch {
		case p == cp:
			return 0
		case strings.HasPrefix(p, cp+"/"):
			return 1 // goes deeper, e.g. /api → /api/v1
		case strings.HasPrefix(cp, p+"/") || (p == "" && cp != ""):
			return 2 // goes up
		}
		return 3
	}
	pick := func(cs []probeCand, n int) []probeCand {
		out := append([]probeCand(nil), cs...)
		sort.SliceStable(out, func(i, j int) bool { return rank(out[i].prefix) < rank(out[j].prefix) })
		if len(out) > n {
			out = out[:n]
		}
		return out
	}
	var steps []ProbeStep
	seen := map[string]bool{}
	add := func(kind, base, path string) {
		if k := base + path; !seen[k] {
			seen[k] = true
			steps = append(steps, ProbeStep{kind, base, path})
		}
	}
	if check != "" && check != "/" {
		add("check", origin+bp, check)
	}
	for _, c := range pick(probeAuth, maxAuthProbes) {
		add("auth", origin+root+c.prefix, c.path)
	}
	for _, c := range pick(probeOpen, maxOpenProbes) {
		add("open", origin+root+c.prefix, c.path)
	}
	// Two common places for an API description; looked at only once the
	// connection works.
	add("spec", origin+bp, "/openapi.json")
	add("spec", origin+root, "/swagger.json")
	return steps
}

// ProbeStepAt runs step i of the plan. A step the plan does not contain is
// refused, so a caller can never aim the credential at another path or host.
func (e *Engine) ProbeStepAt(ctx context.Context, svc *store.Service, check string, i int) *ProbeResult {
	plan := ProbePlan(svc, check)
	if i < 0 || i >= len(plan) {
		return &ProbeResult{Step: i, Verdict: "fail", Error: "no such step", Hint: "The probe plan changed; run the test again."}
	}
	st := plan[i]
	c := *svc
	c.BaseURL = st.Base
	res, resp := e.probeOnce(ctx, &c, st.Path)
	res.Step, res.Kind, res.Base = i, st.Kind, st.Base
	res.Verdict = verdict(st.Kind, res, resp)
	conf := strings.TrimRight(svc.BaseURL, "/")
	switch res.Verdict {
	case "ok", "denied":
		if st.Kind != "open" && st.Kind != "spec" && st.Base != conf {
			res.SuggestBase = st.Base
		}
	case "spec":
		res.Hint = "Found an API description here. Import it so search can list the endpoints."
	}
	return res
}

func verdict(kind string, r *ProbeResult, resp *proxy.Response) string {
	s := r.Status
	switch {
	case s == 0:
		return "fail"
	case s == 429:
		return "limited"
	case kind == "spec":
		if s >= 200 && s < 300 && resp != nil && looksLikeSpec(resp.Body) {
			return "spec"
		}
		return "none"
	case s >= 200 && s < 300:
		if kind == "open" || r.NoToken {
			return "reachable"
		}
		return "ok"
	case s == 401 || s == 403:
		return "denied"
	case s == 404 || s == 405 || s == 410:
		return "none"
	case s >= 300 && s < 400:
		return "redirect"
	}
	return "server"
}

func looksLikeSpec(body string) bool {
	if len(body) > 4096 {
		body = body[:4096]
	}
	b := strings.ToLower(body)
	return strings.Contains(b, `"openapi"`) || strings.Contains(b, `"swagger"`) ||
		strings.HasPrefix(strings.TrimSpace(b), "openapi:") || strings.HasPrefix(strings.TrimSpace(b), "swagger:")
}

// FetchSpec downloads an API description from the service's own origin,
// with the credential, for a spec that "Test connection" found.
func (e *Engine) FetchSpec(ctx context.Context, svc *store.Service, check string, i int) ([]byte, error) {
	plan := ProbePlan(svc, check)
	if i < 0 || i >= len(plan) || plan[i].Kind != "spec" {
		return nil, errors.New("no such spec step; run the test again")
	}
	c := *svc
	c.BaseURL, c.MaxRespKB = plan[i].Base, 20<<10
	sec, err := e.secrets(&c)
	if err != nil {
		c.AuthType, sec = "none", proxy.Secrets{}
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	resp, err := e.P.Do(ctx, &c, sec, proxy.Request{Method: "GET", Path: plan[i].Path})
	if err != nil {
		return nil, err
	}
	if resp.Status != 200 || resp.BodyEncoding != "" || resp.Truncated {
		return nil, fmt.Errorf("fetch spec: HTTP %d", resp.Status)
	}
	return []byte(resp.Body), nil
}

// probeOnce makes one GET to the service with the credential injected. It is
// an admin action: it skips the agent rules but keeps every other proxy guard.
func (e *Engine) probeOnce(ctx context.Context, svc *store.Service, path string) (*ProbeResult, *proxy.Response) {
	if path == "" {
		path = "/"
	}
	res := &ProbeResult{Path: path}
	a := &store.Audit{OwnerID: svc.OwnerID, Agent: "admin (test connection)", Service: svc.Name, Method: "GET", Path: path, Decision: "probe"}
	defer func() { a.Status, a.DurationMS, a.Error = res.Status, res.MS, res.Error; e.S.AddAudit(a) }()
	p, err := rules.Canonical(path)
	if err != nil {
		res.Error, res.Hint = err.Error(), "That test path is not valid."
		return res, nil
	}
	res.Path = p
	if u, err := url.Parse(svc.BaseURL); err == nil {
		a.Path = strings.TrimRight(u.EscapedPath(), "/") + p
	}
	missing := false
	sec, err := e.secrets(svc)
	if err != nil {
		if !errors.Is(err, errNoSecret) {
			res.Error, res.Hint = "cannot read the stored credential", "The credential could not be decrypted; set it again."
			return res, nil
		}
		// No token yet: test the address without one.
		missing = len(SecretFields[svc.AuthType]) > 0
		c := *svc
		c.AuthType, sec = "none", proxy.Secrets{}
		svc = &c
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	resp, err := e.P.Do(ctx, svc, sec, proxy.Request{Method: "GET", Path: p})
	res.MS = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = err.Error()
		res.Hint = errHint(res.Error)
		if ue := (*proxy.UpstreamError)(nil); errors.As(err, &ue) && (ue.Kind == "token" || ue.Kind == "login") {
			res.Hint = strings.ReplaceAll(ue.Hint, "The user can", "You can")
		}
		return res, nil
	}
	res.Status, res.NoToken = resp.Status, missing
	res.Hint = statusHint(resp, missing, strings.TrimRight(svc.BaseURL, "/")+p)
	res.OK = resp.Status >= 200 && resp.Status < 300
	return res, resp
}

func errHint(e string) string {
	l := strings.ToLower(e)
	switch {
	case strings.Contains(l, "is private"):
		return "The address is on a private network. Tick 'private/LAN address' in the settings if that is expected."
	case strings.Contains(l, "plain http") || strings.Contains(l, "allow_http") || strings.Contains(l, "http is not allowed"):
		return "The URL uses plain http. Tick 'allow plain http' in the settings, or use https."
	case strings.Contains(l, "no such host") || strings.Contains(l, "server misbehaving"):
		return "sparekey could not resolve the host name. Check the URL, or DNS where sparekey runs."
	case strings.Contains(l, "refused"):
		return "Nothing is listening at that address and port. Check the URL and port."
	case strings.Contains(l, "deadline") || strings.Contains(l, "timeout"):
		return "The API did not answer in time. Check the URL, firewalls, or the timeout setting."
	case strings.Contains(l, "x509") || strings.Contains(l, "certificate") || strings.Contains(l, "tls"):
		return "TLS failed. For a self-signed or private CA, paste its certificate under Private CA."
	case strings.Contains(l, "blocked"):
		return "sparekey never calls this kind of address (loopback, link-local or cloud metadata)."
	}
	return "sparekey could not reach the API."
}

func statusHint(r *proxy.Response, missing bool, target string) string {
	s := r.Status
	switch {
	case s >= 200 && s < 300:
		if missing {
			return "Reached the API, but no credential is set yet, so this only shows the server answers."
		}
		return "Works: the API answered and accepted the request."
	case s >= 300 && s < 400:
		loc := r.Headers["Location"]
		if u, err := url.Parse(loc); err == nil && u.Host != "" {
			loc = u.Scheme + "://" + u.Host + u.Path
		}
		return fmt.Sprintf("The API redirects (to %s). Usually the base URL needs https, a different host, or a path such as /api/v1.", loc)
	case s == 401 || s == 403:
		if missing {
			return "The API wants a credential and none is set. Add the token."
		}
		return "The API is reachable but rejected the credential. Check the token, its scopes, and the auth type (bearer, header, query or basic)."
	case s == 404:
		if strings.HasSuffix(target, "/") {
			return fmt.Sprintf("The server is reachable but has nothing at %s (404). Many APIs have nothing at their root: try a path you know, such as /user or /health.", target)
		}
		return fmt.Sprintf("The server is reachable but has nothing at %s (404). Check the path, or whether the base URL needs a prefix such as /api/v1.", target)
	case s == 405:
		return "The server answered, but GET is not allowed at this path. The connection itself works."
	case s == 429:
		return "The API is rate limiting. The connection and credential probably work; try again later."
	case s >= 500:
		return "The API answered with a server error. It is reachable, but something is wrong on its side or the base URL points at the wrong service."
	}
	return "The API answered with an unexpected status."
}
