// Package proxy performs the upstream HTTP call with the credential injected.
// The agent controls only method, path (already canonical and rule-checked),
// query, a small set of headers, and the body. Scheme, host and port come from
// the service config.
package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"sparekey-mcp/internal/store"
)

// Headers the agent may send. Everything else is dropped.
var baseInHeaders = []string{"Accept", "Content-Type", "If-Match", "If-None-Match", "If-Modified-Since", "Prefer", "Accept-Language"}

// Headers that may never be allowed via a service's extra list.
var forbiddenIn = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true, "host": true, "content-length": true,
	"transfer-encoding": true, "expect": true, "connection": true, "upgrade": true, "te": true, "trailer": true,
	"keep-alive": true, "accept-encoding": true, "x-http-method-override": true, "x-method-override": true,
	"x-http-method": true, "forwarded": true, "x-forwarded-for": true, "x-forwarded-host": true, "x-forwarded-proto": true,
}

// Response headers passed back to the agent.
var outHeaders = []string{"Content-Type", "Location", "ETag", "Last-Modified", "Link", "Retry-After", "X-Total-Count",
	"X-Total", "X-Next-Page", "X-Page", "X-Per-Page", "X-Ms-Continuationtoken", "X-Continuation-Token"}
var outPrefixes = []string{"Ratelimit-", "X-Ratelimit-"}

// ValidateExtraHeaders is called when a service is saved.
func ValidateExtraHeaders(svc *store.Service) error {
	for _, h := range svc.ExtraHeaders {
		l := strings.ToLower(strings.TrimSpace(h))
		if forbiddenIn[l] || (svc.AuthType == "header" && l == strings.ToLower(svc.AuthName)) {
			return fmt.Errorf("header %q cannot be passed through", h)
		}
	}
	return nil
}

// ValidateBaseURL checks the base URL shape.
func ValidateBaseURL(svc *store.Service) (*url.URL, error) {
	u, err := url.Parse(svc.BaseURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("base_url must be an absolute URL")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("base_url must not contain credentials, query or fragment")
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !svc.AllowHTTP {
			return nil, errors.New("plain http needs allow_http (only for in-cluster targets)")
		}
	default:
		return nil, errors.New("base_url scheme must be https")
	}
	return u, nil
}

type Request struct {
	Method  string
	Path    string // canonical, rule-checked
	Query   map[string][]string
	Headers map[string]string
	Body    []byte
}

type Response struct {
	Status       int               `json:"status"`
	Headers      map[string]string `json:"headers,omitempty"`
	Body         string            `json:"body"`
	BodyEncoding string            `json:"body_encoding,omitempty"` // "base64" for binary
	Truncated    bool              `json:"truncated,omitempty"`
	Redacted     bool              `json:"redacted,omitempty"`
	Bytes        int               `json:"-"`
}

// Secrets holds decrypted credential fields for one call.
type Secrets map[string]string

type Proxy struct {
	AllowLoopback bool // dev only
	mu            sync.Mutex
	clients       map[string]*http.Client
}

func New() *Proxy {
	return &Proxy{AllowLoopback: os.Getenv("SPAREKEY_DEV_ALLOW_LOOPBACK") == "1", clients: map[string]*http.Client{}}
}

var cgnat = mustCIDR("100.64.0.0/10")

func mustCIDR(s string) *net.IPNet { _, n, _ := net.ParseCIDR(s); return n }

func (p *Proxy) ipAllowed(ip net.IP, allowPrivate bool) error {
	switch {
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsMulticast(), ip.IsUnspecified():
		return fmt.Errorf("address %s is blocked (link-local/metadata/multicast)", ip)
	case ip.IsLoopback():
		if !p.AllowLoopback {
			return fmt.Errorf("address %s is blocked (loopback)", ip)
		}
	case ip.IsPrivate() || cgnat.Contains(ip):
		if !allowPrivate {
			return fmt.Errorf("address %s is private; the user can allow it by ticking 'private/LAN address' in the service settings", ip)
		}
	}
	return nil
}

func (p *Proxy) client(svc *store.Service) (*http.Client, error) {
	key := fmt.Sprintf("%s|%v|%d|%x", svc.ID, svc.AllowPrivate, svc.TimeoutS, len(svc.CAPEM)) + svc.CAPEM
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.clients[key]; ok {
		return c, nil
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if strings.TrimSpace(svc.CAPEM) != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(svc.CAPEM)) {
			return nil, errors.New("ca_pem holds no valid certificate")
		}
		tlsCfg.RootCAs = pool
	}
	allowPrivate := svc.AllowPrivate
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(network, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return errors.New("dial target is not an IP")
		}
		return p.ipAllowed(ip, allowPrivate) // checked at connect time, after DNS: no rebinding gap
	}}
	tr := &http.Transport{
		Proxy:               nil, // never send upstream traffic through an env proxy
		DialContext:         dialer.DialContext,
		TLSClientConfig:     tlsCfg,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        20,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	timeout := time.Duration(svc.TimeoutS) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	c := &http.Client{
		Transport:     tr,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	p.clients[key] = c
	return c, nil
}

// Forget drops cached clients for a service after it is edited.
func (p *Proxy) Forget(svcID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k := range p.clients {
		if strings.HasPrefix(k, svcID+"|") {
			delete(p.clients, k)
		}
	}
}

// Frameworks such as Laravel, Symfony and Rails turn POST ...?_method=DELETE
// (or a _method body field) into another method, which would get around a
// rule that allows only POST. Refuse those fields outright.
func methodOverride(r Request) error {
	bad := func(k string) bool { return strings.EqualFold(strings.TrimSpace(k), "_method") }
	for k := range r.Query {
		if bad(k) {
			return errors.New("the _method parameter is not allowed (it changes the HTTP method); call the method you need directly")
		}
	}
	if len(r.Body) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(r.Body, &m) == nil {
		for k := range m {
			if bad(k) {
				return errors.New("a _method body field is not allowed (it changes the HTTP method); call the method you need directly")
			}
		}
	}
	if f, err := url.ParseQuery(string(r.Body)); err == nil {
		for k := range f {
			if bad(k) {
				return errors.New("a _method form field is not allowed (it changes the HTTP method)")
			}
		}
	}
	return nil
}

// Fetch GETs a URL (e.g. an API spec) with the same network guards as API
// calls for this service: no env proxy, no redirects, no blocked addresses.
func (p *Proxy) Fetch(ctx context.Context, svc *store.Service, raw string, max int64) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return nil, errors.New("spec url must be http(s)")
	}
	if u.Scheme == "http" && !svc.AllowHTTP {
		return nil, errors.New("plain http needs 'allow http' in the service settings")
	}
	c, err := p.client(svc)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, errors.New("could not fetch the spec (blocked address, DNS or connection error)")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("fetch spec: HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

func (p *Proxy) Do(ctx context.Context, svc *store.Service, sec Secrets, r Request) (*Response, error) {
	base, err := ValidateBaseURL(svc)
	if err != nil {
		return nil, err
	}
	// Build the URL: base path + canonical path, escaped form forwarded as checked.
	basePath := strings.TrimRight(base.EscapedPath(), "/")
	raw := basePath + r.Path
	dec, err := url.PathUnescape(raw)
	if err != nil {
		return nil, err
	}
	u := &url.URL{Scheme: base.Scheme, Host: base.Host, Path: dec, RawPath: raw}
	if u.EscapedPath() != raw {
		return nil, errors.New("path would not be forwarded exactly as checked")
	}
	if err := methodOverride(r); err != nil {
		return nil, err
	}
	q := url.Values{}
	for k, vs := range r.Query {
		if svc.AuthType == "query" && strings.EqualFold(k, svc.AuthName) {
			return nil, fmt.Errorf("query parameter %q is reserved for the credential", k)
		}
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	if svc.AuthType == "query" {
		q.Set(svc.AuthName, sec["token"])
	}
	u.RawQuery = q.Encode()

	if len(r.Body) > 1<<20 {
		return nil, errors.New("request body over 1 MB")
	}
	var body io.Reader
	if len(r.Body) > 0 {
		body = bytes.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, h := range baseInHeaders {
		allowed[strings.ToLower(h)] = true
	}
	for _, h := range svc.ExtraHeaders {
		l := strings.ToLower(h)
		if !forbiddenIn[l] {
			allowed[l] = true
		}
	}
	for k, v := range r.Headers {
		l := strings.ToLower(k)
		if allowed[l] && !forbiddenIn[l] && !strings.ContainsAny(v, "\r\n") {
			req.Header.Set(k, v)
		}
	}
	if req.Header.Get("Content-Type") == "" && len(r.Body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "sparekey-mcp/0.1")
	switch svc.AuthType {
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+sec["token"])
	case "header":
		req.Header.Set(svc.AuthName, svc.AuthPrefix+sec["token"])
	case "basic":
		req.SetBasicAuth(sec["username"], sec["password"])
	case "query", "none":
	default:
		return nil, fmt.Errorf("unknown auth_type %q", svc.AuthType)
	}

	c, err := p.client(svc)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, scrubErr(err, sec)
	}
	defer resp.Body.Close()
	max := svc.MaxRespKB
	if max <= 0 {
		max = 1024
	}
	limit := int64(max) * 1024
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, scrubErr(err, sec)
	}
	out := &Response{Status: resp.StatusCode, Headers: map[string]string{}, Bytes: len(data)}
	if int64(len(data)) > limit {
		data, out.Truncated = data[:limit], true
	}
	red := redactor(svc, sec)
	for _, h := range outHeaders {
		if v := resp.Header.Get(h); v != "" {
			out.Headers[h] = v
		}
	}
	for k, vs := range resp.Header {
		for _, pfx := range outPrefixes {
			if strings.HasPrefix(k, pfx) {
				out.Headers[k] = strings.Join(vs, ", ")
			}
		}
	}
	for k, v := range out.Headers {
		if nv := red(v); nv != v {
			out.Headers[k], out.Redacted = nv, true
		}
	}
	if isText(resp.Header.Get("Content-Type"), data) {
		s := string(data)
		if ns := red(s); ns != s {
			s, out.Redacted = ns, true
		}
		out.Body = s
	} else {
		out.Body, out.BodyEncoding = base64.StdEncoding.EncodeToString(data), "base64"
	}
	return out, nil
}

func isText(ct string, data []byte) bool {
	ct = strings.ToLower(ct)
	for _, t := range []string{"json", "text/", "xml", "javascript", "yaml", "x-www-form-urlencoded", "csv", "graphql"} {
		if strings.Contains(ct, t) {
			return true
		}
	}
	if ct == "" {
		return !bytes.ContainsRune(data, 0)
	}
	return false
}

// redactor replaces every encoding of every secret we know of. Best effort:
// an upstream that transforms the token (hashing, splitting) is not caught.
func redactor(svc *store.Service, sec Secrets) func(string) string {
	var needles []string
	add := func(v string) {
		if len(v) < 6 {
			return
		}
		needles = append(needles, v, base64.StdEncoding.EncodeToString([]byte(v)), base64.RawURLEncoding.EncodeToString([]byte(v)),
			url.QueryEscape(v), strings.TrimRight(base64.StdEncoding.EncodeToString([]byte(v)), "="))
	}
	for _, v := range sec {
		add(v)
	}
	if svc.AuthType == "basic" {
		add(sec["username"] + ":" + sec["password"])
	}
	sort.Slice(needles, func(i, j int) bool { return len(needles[i]) > len(needles[j]) })
	return func(s string) string {
		for _, n := range needles {
			if n != "" {
				s = strings.ReplaceAll(s, n, "[REDACTED]")
			}
		}
		return s
	}
}

func scrubErr(err error, sec Secrets) error {
	msg := err.Error()
	for _, v := range sec {
		if len(v) >= 4 {
			msg = strings.ReplaceAll(msg, v, "[REDACTED]")
			msg = strings.ReplaceAll(msg, url.QueryEscape(v), "[REDACTED]")
		}
	}
	return errors.New(msg)
}
