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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"sparekey-mcp/internal/store"
)

// Headers the agent may send. Everything else is dropped.
// The Tus-* and Upload-* ones are the tus resumable upload protocol.
var baseInHeaders = []string{"Accept", "Content-Type", "If-Match", "If-None-Match", "If-Modified-Since", "Prefer", "Accept-Language",
	"Tus-Resumable", "Upload-Length", "Upload-Offset", "Upload-Metadata", "Upload-Concat", "Upload-Defer-Length"}

// Headers that may never be allowed via a service's extra list.
var forbiddenIn = map[string]bool{
	"authorization": true, "proxy-authorization": true, "cookie": true, "host": true, "content-length": true,
	"transfer-encoding": true, "expect": true, "connection": true, "upgrade": true, "te": true, "trailer": true,
	"keep-alive": true, "accept-encoding": true, "x-http-method-override": true, "x-method-override": true,
	"x-http-method": true, "forwarded": true, "x-forwarded-for": true, "x-forwarded-host": true, "x-forwarded-proto": true,
}

// Response headers passed back to the agent.
var outHeaders = []string{"Content-Type", "Location", "ETag", "Last-Modified", "Link", "Retry-After", "X-Total-Count",
	"X-Total", "X-Next-Page", "X-Page", "X-Per-Page", "X-Ms-Continuationtoken", "X-Continuation-Token",
	"Tus-Resumable", "Tus-Version", "Tus-Extension", "Tus-Max-Size", "Upload-Offset", "Upload-Length", "Upload-Expires"}
var outPrefixes = []string{"Ratelimit-", "X-Ratelimit-"}

// ValidateExtraHeaders is called when a service is saved.
func ValidateExtraHeaders(svc *store.Service) error {
	for _, h := range svc.ExtraHeaders {
		l := strings.ToLower(strings.TrimSpace(h))
		if forbiddenIn[l] || (svc.AuthType == "header" && l == strings.ToLower(svc.AuthName)) ||
			(svc.AuthType == "session" && svc.Login != nil && svc.Login.SendAs == "header" && l == strings.ToLower(svc.Login.SendName)) {
			return fmt.Errorf("header %q cannot be passed through", h)
		}
	}
	return nil
}

// ValidateDefaultHeaders checks a service's fixed headers ("Name: value")
// and puts names in canonical form. They may not carry a credential or
// change framing: the same names as extra headers are refused, and the
// service's own credential header.
func ValidateDefaultHeaders(svc *store.Service) error {
	if len(svc.DefaultHeaders) > 10 {
		return errors.New("at most 10 default headers")
	}
	seen := map[string]bool{}
	for i, hl := range svc.DefaultHeaders {
		k, v, ok := strings.Cut(hl, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		l := strings.ToLower(k)
		if !ok || !validHeaderName(k) || v == "" || len(v) > 1000 || strings.ContainsAny(hl, "\r\n") {
			return fmt.Errorf("default header %q must be \"Name: value\"", hl)
		}
		if forbiddenIn[l] || l == "user-agent" || (svc.AuthType == "header" && l == strings.ToLower(svc.AuthName)) ||
			(svc.AuthType == "session" && svc.Login != nil && svc.Login.SendAs == "header" && l == strings.ToLower(svc.Login.SendName)) {
			return fmt.Errorf("header %q cannot be set as a default", k)
		}
		if seen[l] {
			return fmt.Errorf("default header %q is listed twice", k)
		}
		seen[l] = true
		svc.DefaultHeaders[i] = textproto.CanonicalMIMEHeaderKey(k) + ": " + v
	}
	return nil
}

// applyDefaultHeaders sets the service's fixed headers the agent did not send.
func applyDefaultHeaders(req *http.Request, svc *store.Service) {
	for _, hl := range svc.DefaultHeaders {
		k, v, ok := strings.Cut(hl, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if ok && k != "" && !forbiddenIn[strings.ToLower(k)] && req.Header.Get(k) == "" {
			req.Header.Set(k, v)
		}
	}
}

// reservedQuery reports whether a query parameter carries the credential,
// so an agent may not set it.
func reservedQuery(svc *store.Service, k string) bool {
	switch {
	case svc.AuthType == "query":
		return strings.EqualFold(k, svc.AuthName)
	case svc.AuthType == "session" && svc.Login != nil && svc.Login.SendAs == "query":
		return strings.EqualFold(k, svc.Login.SendName)
	}
	return false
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
	if !asciiHost(u) {
		return nil, errors.New("base_url host must be ASCII; write an international domain in its xn-- form")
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

// asciiHost refuses non-ASCII hosts: the origin lock compares hosts in lower
// case, but the transport dials their IDNA form, so "apİ.example.com" would
// pass as api.example.com and reach xn--api-bec.example.com instead.
func asciiHost(u *url.URL) bool {
	for _, r := range u.Host {
		if r > 0x7e || r < 0x21 {
			return false
		}
	}
	return true
}

type Request struct {
	Method  string
	Path    string // canonical, rule-checked
	Query   map[string][]string
	Headers map[string]string
	Body    []byte
	Large   bool // body is a file: capped at MaxFileBytes, not 1 MB
}

type Response struct {
	Status       int               `json:"status"`
	Headers      map[string]string `json:"headers,omitempty"`
	Body         string            `json:"body"`
	BodyEncoding string            `json:"body_encoding,omitempty"` // "binary": the body is in Raw
	Raw          []byte            `json:"-"`                       // binary body, redacted
	Filename     string            `json:"filename,omitempty"`      // from Content-Disposition
	Truncated    bool              `json:"truncated,omitempty"`
	Dropped      []string          `json:"dropped_headers,omitempty"` // request headers not sent
	Redacted     bool              `json:"redacted,omitempty"`
	Redact       *Redactor         `json:"-"` // for every later view of this response
	Bytes        int               `json:"-"`
	AuditID      string            `json:"-"` // the audit row for this call
	Note         *store.PathNote   `json:"-"` // the path note covering this call, if any
}

// Secrets holds decrypted credential fields for one call.
type Secrets map[string]string

type Proxy struct {
	AllowLoopback bool           // dev only
	MaxFileBytes  int64          // largest binary body, either way (SPAREKEY_MAX_FILE_MB)
	FetchMode     string         // file URL fetches: "public" (default), "private" (LAN too) or "off"
	Mem           Memory         // budget for file bytes in memory; nil = none
	fetchRoots    *x509.CertPool // tests only
	mu            sync.Mutex
	clients       map[string]*http.Client
	tokens        map[string]*tokenEntry // OAuth2 access tokens by service id
}

func New() *Proxy {
	return &Proxy{AllowLoopback: os.Getenv("SPAREKEY_DEV_ALLOW_LOOPBACK") == "1", MaxFileBytes: 50 << 20, clients: map[string]*http.Client{}}
}

var (
	cgnat     = mustCIDR("100.64.0.0/10")
	siteLocal = mustCIDR("fec0::/10")
	nat64     = []*net.IPNet{mustCIDR("64:ff9b::/96"), mustCIDR("64:ff9b:1::/48")}
	sixToFour = mustCIDR("2002::/16")
	// Cloud metadata and host-agent addresses outside link-local. Never
	// allowed, not even with "private/LAN address".
	metadata = []net.IP{net.ParseIP("fd00:ec2::254"), net.ParseIP("100.100.100.200"), net.ParseIP("168.63.129.16")}
)

func mustCIDR(s string) *net.IPNet { _, n, _ := net.ParseCIDR(s); return n }

// embeddedV4 returns the IPv4 address carried inside NAT64, 6to4 and the
// old IPv4-compatible form, which reach IPv4 hosts through IPv6.
func embeddedV4(ip net.IP) net.IP {
	ip16 := ip.To16()
	if ip.To4() != nil || ip16 == nil {
		return nil
	}
	for _, n := range nat64 {
		if n.Contains(ip) {
			return net.IP(ip16[12:16])
		}
	}
	if sixToFour.Contains(ip) {
		return net.IP(ip16[2:6])
	}
	zero := true
	for _, b := range ip16[:12] {
		zero = zero && b == 0
	}
	if zero && !ip.Equal(net.IPv6loopback) && !ip.Equal(net.IPv6unspecified) {
		return net.IP(ip16[12:16]) // ::a.b.c.d
	}
	return nil
}

func (p *Proxy) ipAllowed(ip net.IP, allowPrivate bool) error {
	if v4 := embeddedV4(ip); v4 != nil {
		if err := p.ipAllowed(v4, allowPrivate); err != nil {
			return fmt.Errorf("address %s carries a blocked IPv4 address", ip)
		}
	}
	for _, m := range metadata {
		if ip.Equal(m) {
			return fmt.Errorf("address %s is blocked (cloud metadata)", ip)
		}
	}
	switch {
	case ip.IsLinkLocalUnicast(), ip.IsLinkLocalMulticast(), ip.IsMulticast(), ip.IsUnspecified():
		return fmt.Errorf("address %s is blocked (link-local/metadata/multicast)", ip)
	case ip.IsLoopback():
		if !p.AllowLoopback {
			return fmt.Errorf("address %s is blocked (loopback)", ip)
		}
	case ip.IsPrivate() || cgnat.Contains(ip) || siteLocal.Contains(ip):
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
		if err := p.ipAllowed(ip, allowPrivate); err != nil { // checked at connect time, after DNS: no rebinding gap
			return &blockedAddr{err.Error()}
		}
		return nil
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
	// Redirects are never followed: the credential must not travel to
	// another origin, and a same-origin hop would skip the rule check for
	// the new path. The agent gets the 3xx and can call the path itself.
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
	delete(p.tokens, svcID)
}

// Frameworks such as Laravel, Symfony and Rails turn POST ...?_method=DELETE
// (or a _method body field) into another method, which would get around a
// rule that allows only POST. Refuse those fields outright, under every
// spelling PHP and Rack fold into the same name.
func overrideKey(k string) bool {
	k = strings.TrimLeft(k, " \t\r\n\x00")
	if i := strings.IndexByte(k, '['); i > 0 {
		k = k[:i] // _method[] and _method[x] read as _method
	}
	k = strings.NewReplacer(".", "_", " ", "_", "[", "_").Replace(strings.ToLower(strings.TrimRight(k, " ")))
	switch k {
	case "_method", "x_http_method_override", "x_method_override", "x_http_method":
		return true
	}
	return false
}

var errOverride = &RequestError{Kind: "refused", Hint: "a _method field is not allowed (it changes the HTTP method past the rules); call the method you need directly"}

func methodOverride(r Request) error {
	for k := range r.Query {
		if overrideKey(k) {
			return errOverride
		}
	}
	if len(r.Body) == 0 {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(r.Body, &m) == nil {
		for k := range m {
			if overrideKey(k) {
				return errOverride
			}
		}
	}
	// Form bodies: split on & and ; the way lenient parsers do, and keep
	// going past bad escapes instead of giving up.
	for _, part := range strings.FieldsFunc(string(r.Body), func(c rune) bool { return c == '&' || c == ';' }) {
		k, _, _ := strings.Cut(part, "=")
		if u, err := url.QueryUnescape(k); err == nil {
			k = u
		}
		if overrideKey(k) {
			return errOverride
		}
	}
	ct := ""
	for k, v := range r.Headers {
		if strings.EqualFold(k, "Content-Type") {
			ct = v
		}
	}
	if mt, params, err := mime.ParseMediaType(ct); err == nil && strings.HasPrefix(mt, "multipart/") {
		if params["boundary"] == "" {
			return &RequestError{Kind: "bad_request", Hint: "multipart body without a boundary"}
		}
		mr := multipart.NewReader(bytes.NewReader(r.Body), params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return &RequestError{Kind: "bad_request", Hint: "the multipart body could not be parsed"}
			}
			if overrideKey(part.FormName()) {
				return errOverride
			}
		}
	} else if strings.Contains(strings.ToLower(ct), "multipart") {
		return &RequestError{Kind: "bad_request", Hint: "the multipart Content-Type could not be parsed"}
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

// Do sends one request. For an oauth2 or session service it gets the
// token first and, when the API answers that the session ended (401, or the
// statuses the login lists) to a token that is not brand new, it renews the
// token and sends the request once more.
func (p *Proxy) Do(ctx context.Context, svc *store.Service, sec Secrets, r Request) (*Response, error) {
	if svc.AuthType != "oauth2" && svc.AuthType != "session" && svc.AuthType != "github_app" {
		return p.do(ctx, svc, sec, r)
	}
	t, err := p.accessToken(ctx, svc, sec, "")
	if err != nil {
		return nil, err
	}
	resp, err := p.do(ctx, svc, withToken(sec, t.tok), r)
	// A token minutes old that is refused has likely ended; one just made
	// was refused for another reason, and logging in again would not help.
	if err != nil || !renewStatus(svc, resp.Status) || t.fresh || time.Since(t.got) < minRenewAge {
		return resp, err
	}
	// The API refused the call as unauthenticated, so it acted on nothing
	// and sending again is safe.
	t, err = p.accessToken(ctx, svc, sec, t.tok)
	if err != nil {
		return nil, err
	}
	return p.do(ctx, svc, withToken(sec, t.tok), r)
}

// minRenewAge keeps a service that answers 401 or 403 for other reasons
// from getting a new login on every call.
var minRenewAge = 10 * time.Second

func renewStatus(svc *store.Service, status int) bool {
	if svc.AuthType == "session" && svc.Login != nil && len(svc.Login.RenewOn) > 0 {
		return slices.Contains(svc.Login.RenewOn, status)
	}
	return status == http.StatusUnauthorized
}

func (p *Proxy) do(ctx context.Context, svc *store.Service, sec Secrets, r Request) (*Response, error) {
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
		return nil, &RequestError{Kind: "bad_request", Hint: "path would not be forwarded exactly as checked"}
	}
	if err := methodOverride(r); err != nil {
		return nil, err
	}
	q := url.Values{}
	for k, vs := range r.Query {
		if reservedQuery(svc, k) {
			return nil, &RequestError{Kind: "refused", Hint: fmt.Sprintf("query parameter %q is reserved for the credential", k)}
		}
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	if svc.AuthType == "query" {
		q.Set(svc.AuthName, sec["token"])
	}
	u.RawQuery = q.Encode()

	if r.Large {
		if int64(len(r.Body)) > p.fileCap() {
			return nil, &RequestError{Kind: "too_large", Hint: fmt.Sprintf("file over the %d MB limit", p.fileCap()>>20)}
		}
	} else if len(r.Body) > 1<<20 {
		return nil, &RequestError{Kind: "too_large", Hint: "request body over 1 MB"}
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
	var dropped []string
	for k, v := range r.Headers {
		l := strings.ToLower(k)
		if allowed[l] && !forbiddenIn[l] && !strings.ContainsAny(v, "\r\n") {
			req.Header.Set(k, v)
		} else if l != "content-length" { // set from the body anyway
			dropped = append(dropped, k)
		}
	}
	sort.Strings(dropped)
	applyDefaultHeaders(req, svc)
	if req.Header.Get("Content-Type") == "" && len(r.Body) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", "sparekey-mcp/0.1")
	switch svc.AuthType {
	case "bearer", "oauth2", "github_app":
		req.Header.Set("Authorization", "Bearer "+sec["token"])
	case "header":
		req.Header.Set(svc.AuthName, svc.AuthPrefix+sec["token"])
	case "basic":
		req.SetBasicAuth(sec["username"], sec["password"])
	case "session":
		applySession(req, svc, sec["token"])
	case "query", "none":
	default:
		return nil, fmt.Errorf("unknown auth_type %q", svc.AuthType)
	}

	c, err := p.client(svc)
	if err != nil {
		return nil, err
	}
	red := NewRedactor(svc, sec)
	resp, err := c.Do(req)
	if err != nil {
		return nil, classify(err, c.Timeout, red)
	}
	defer resp.Body.Close()
	max := svc.MaxRespKB
	if max <= 0 {
		max = 1024
	}
	limit := int64(max) * 1024
	ct := resp.Header.Get("Content-Type")
	readCap := limit
	if !textType(ct) && p.fileCap() > limit {
		readCap = p.fileCap() // may be a file: room for the whole thing
	}
	// Read past the cap by the longest form a secret can take, so a secret
	// that straddles the cap is redacted whole before the body is cut.
	// A large body (a file) counts against the file memory budget while
	// sparekey holds it; the caller's file store counts it after.
	data, release, err := ReadBody(p.Mem, resp.Body, limit, readCap+int64(red.MaxMatch())+1)
	defer release()
	if err != nil {
		if errors.Is(err, ErrBusy) {
			return nil, err
		}
		ue := classify(err, c.Timeout, red)
		if ue.Kind == "connection_reset" || ue.Kind == "network" {
			ue.Kind, ue.Hint = "truncated_upstream", "The API started answering but the connection broke mid-body. Retrying may help."
		}
		return nil, ue
	}
	out := &Response{Status: resp.StatusCode, Headers: map[string]string{}, Bytes: len(data), Redact: red, Dropped: dropped}
	for _, h := range outHeaders {
		if v := resp.Header.Get(h); v != "" {
			out.Headers[h] = v
		}
	}
	if v := resp.Header.Get("Allow"); v != "" && resp.StatusCode == 405 {
		out.Headers["Allow"] = v
	}
	for k, vs := range resp.Header {
		for _, pfx := range outPrefixes {
			if strings.HasPrefix(k, pfx) {
				out.Headers[k] = strings.Join(vs, ", ")
			}
		}
	}
	for k, v := range out.Headers {
		if nv, hit := red.Apply(v); hit {
			out.Headers[k], out.Redacted = nv, true
		}
		if nv, hit := RedactSignedURLs(out.Headers[k]); hit {
			out.Headers[k], out.Redacted = nv, true
		}
	}
	if name := fileName(resp.Header.Get("Content-Disposition"), ""); name != "" {
		out.Filename, _ = red.Apply(name)
	}
	s, hit := red.Apply(string(data))
	out.Redacted = out.Redacted || hit
	if len(data) > 0 && isText(ct, []byte(s)) {
		if ns, hit := RedactSignedURLs(s); hit {
			s, out.Redacted = ns, true
		}
	}
	if len(data) > 0 && !isText(ct, []byte(s)) {
		// Binary: kept as bytes. A cut file is useless, so Truncated tells
		// the caller not to hand it on.
		raw := data // no secret found: no second copy of a big file
		if hit {
			raw = []byte(s)
		}
		if int64(len(raw)) > readCap {
			out.Truncated, raw = true, raw[:readCap]
		}
		out.Raw, out.BodyEncoding = raw, "binary"
		return out, nil
	}
	if int64(len(data)) > limit {
		out.Truncated = true
		if int64(len(s)) > limit {
			s = s[:limit]
		}
		if ns, hit := red.ScrubTail(s); hit {
			s, out.Redacted = ns, true
		}
	}
	out.Body = s
	return out, nil
}

func (p *Proxy) fileCap() int64 {
	if p.MaxFileBytes > 0 {
		return p.MaxFileBytes
	}
	return 1 << 20
}

// textType is true for Content-Types that are always text.
func textType(ct string) bool {
	ct = strings.ToLower(ct)
	for _, t := range []string{"json", "text/", "xml", "javascript", "yaml", "x-www-form-urlencoded", "csv", "graphql"} {
		if strings.Contains(ct, t) {
			return true
		}
	}
	return false
}

func isText(ct string, data []byte) bool {
	if textType(ct) {
		return true
	}
	mt, _, _ := mime.ParseMediaType(ct)
	switch strings.ToLower(mt) {
	case "":
		return !bytes.ContainsRune(data, 0)
	case "application/octet-stream":
		// Often a plain text file served generically.
		return strings.HasPrefix(http.DetectContentType(data), "text/plain")
	}
	return false
}
