package core

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"sparekey-mcp/internal/proxy"
	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// ProbeResult is what "Test connection" shows. It never carries the response
// body or the credential.
type ProbeResult struct {
	Path   string `json:"path"`
	Status int    `json:"status,omitempty"`
	MS     int64  `json:"ms"`
	OK     bool   `json:"ok"`
	Hint   string `json:"hint"`
	Error  string `json:"error,omitempty"`
	// Tried lists the paths that answered 404 or 405 before Path, when
	// sparekey went on to common paths.
	Tried []ProbeTry `json:"tried,omitempty"`
}

// ProbeTry is one path the connection test tried without finding anything.
type ProbeTry struct {
	Path   string `json:"path"`
	Status int    `json:"status"`
}

// probePaths are tried, in order, when the chosen path answers 404 or 405:
// health, status and version endpoints first, the base URL itself last.
var probePaths = []string{"/health", "/healthz", "/status", "/version", "/v1/about", "/api/v1/version", "/ping", "/"}

// Probe tests the connection at path. If the server answers but has nothing
// there (404 or 405), it tries the common paths above and reports the first
// one that answers anything else, so a reachable server never looks broken.
func (e *Engine) Probe(ctx context.Context, svc *store.Service, path string) *ProbeResult {
	first := e.probeOnce(ctx, svc, path)
	if !nothingThere(first) {
		return first
	}
	tried := []ProbeTry{{first.Path, first.Status}}
	for _, p := range probePaths {
		if p == first.Path {
			continue
		}
		r := e.probeOnce(ctx, svc, p)
		if r.Status == 0 {
			break // stopped answering; keep the first result
		}
		if !nothingThere(r) {
			r.Tried = tried
			r.Hint = fmt.Sprintf("Nothing at %s, but %s answered, so the server is reachable. %s Use %s as the check path.", first.Path, r.Path, r.Hint, r.Path)
			return r
		}
		tried = append(tried, ProbeTry{r.Path, r.Status})
	}
	first.Tried = tried[1:]
	first.Hint = "The server is reachable: it answered, but none of the common health or version paths exist below this base URL. " + first.Hint
	return first
}

func nothingThere(r *ProbeResult) bool { return r.Status == 404 || r.Status == 405 }

// probeOnce makes one GET to the service with the credential injected. It is
// an admin action: it skips the agent rules but keeps every other proxy guard.
func (e *Engine) probeOnce(ctx context.Context, svc *store.Service, path string) *ProbeResult {
	if path == "" {
		path = "/"
	}
	res := &ProbeResult{Path: path}
	a := &store.Audit{OwnerID: svc.OwnerID, Agent: "admin (test connection)", Service: svc.Name, Method: "GET", Path: path, Decision: "probe"}
	defer func() { a.Status, a.DurationMS, a.Error = res.Status, res.MS, res.Error; e.S.AddAudit(a) }()
	p, err := rules.Canonical(path)
	if err != nil {
		res.Error, res.Hint = err.Error(), "That test path is not valid."
		return res
	}
	res.Path = p
	missing := false
	sec, err := e.secrets(svc)
	if err != nil {
		if len(svc.Secrets) > 0 {
			res.Error, res.Hint = "cannot read the stored credential", "The credential could not be decrypted; set it again."
			return res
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
		return res
	}
	res.Status = resp.Status
	res.Hint = statusHint(resp, missing, strings.TrimRight(svc.BaseURL, "/")+p)
	res.OK = resp.Status >= 200 && resp.Status < 300
	return res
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
