package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"

	"sparekey-mcp/internal/rules"
	"sparekey-mcp/internal/store"
)

// Session login: for an API that wants a username and password posted to a
// login endpoint and answers with a session token or cookie. Everything
// about it is settings; there is no code for any one service. The token is
// kept in memory only and redacted like any other secret.

const maxLoginBody = 64 << 10

// sessionLife is how long a session is used when the login sets no
// renew_after_s: until the API answers with a renew_on status.
const sessionLife = 100 * 365 * 24 * time.Hour

// loginHeaderBan lists headers a login template may not set.
var loginHeaderBan = map[string]bool{"host": true, "content-length": true, "transfer-encoding": true, "connection": true, "cookie": true, "te": true, "upgrade": true, "trailer": true}

// ValidateLogin checks a service's login settings and fills defaults.
func ValidateLogin(svc *store.Service) error {
	l := svc.Login
	if l == nil {
		return errors.New("login settings are required for session auth")
	}
	l.Method = strings.ToUpper(strings.TrimSpace(l.Method))
	if l.Method == "" {
		l.Method = http.MethodPost
	}
	if l.Method != http.MethodPost && l.Method != http.MethodGet && l.Method != http.MethodPut {
		return errors.New("login method must be POST, GET or PUT")
	}
	l.Path = strings.TrimSpace(l.Path)
	if p, err := rules.Canonical(l.Path); err != nil || p != l.Path {
		return errors.New("login path must be a plain path below the base URL, like /api/auth/login")
	}
	if l.BodyType == "" {
		l.BodyType = "json"
	}
	if l.BodyType != "json" && l.BodyType != "form" {
		return errors.New("login body_type must be json or form")
	}
	if len(l.Body) > 4096 || len(l.Query) > 2048 || len(l.Headers) > 10 {
		return errors.New("login template is too long")
	}
	dummy := Secrets{"username": "u\"\\x&y", "password": "p\"\\x&y"}
	if l.Body != "" && l.BodyType == "json" {
		if !json.Valid(fill(l.Body, dummy, jsonText)) {
			return errors.New(`login body must be JSON with "{{username}}" and "{{password}}" inside strings`)
		}
	}
	if l.Query != "" {
		if _, err := url.ParseQuery(string(fill(l.Query, dummy, url.QueryEscape))); err != nil {
			return errors.New("login query must look like a=b&c={{password}}")
		}
	}
	for i, hl := range l.Headers {
		k, v, ok := strings.Cut(hl, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || k == "" || strings.ContainsAny(hl, "\r\n") || !validHeaderName(k) || loginHeaderBan[strings.ToLower(k)] {
			return fmt.Errorf("login header %q must be \"Name: value\" (and not %s)", hl, "Host, Cookie or a framing header")
		}
		l.Headers[i] = textproto.CanonicalMIMEHeaderKey(k) + ": " + v
	}
	switch l.TokenFrom {
	case "json", "cookie", "header":
	default:
		return errors.New("token_from must be json, cookie or header")
	}
	l.TokenKey = strings.TrimSpace(l.TokenKey)
	if l.TokenKey == "" || len(l.TokenKey) > 200 {
		return errors.New("token_key is required: a JSON path, cookie name or header name")
	}
	switch l.SendAs {
	case "header":
		if !validHeaderName(l.SendName) || forbiddenIn[strings.ToLower(l.SendName)] && !strings.EqualFold(l.SendName, "Authorization") {
			return errors.New("send_name must be a header name (Authorization or a custom one)")
		}
	case "cookie", "query":
		if l.SendName == "" || strings.ContainsAny(l.SendName, " ;=,&\"\r\n") || len(l.SendName) > 100 {
			return errors.New("send_name must be a cookie or query parameter name")
		}
	default:
		return errors.New("send_as must be header, cookie or query")
	}
	if l.SendValue == "" {
		l.SendValue = "{{token}}"
	}
	if !strings.Contains(l.SendValue, "{{token}}") || strings.ContainsAny(l.SendValue, "\r\n") || len(l.SendValue) > 300 {
		return errors.New("send_value must contain {{token}}, e.g. Bearer {{token}}")
	}
	if l.SendAs != "header" && l.SendValue != "{{token}}" {
		return errors.New("send_value applies to headers only")
	}
	if len(l.RenewOn) == 0 {
		l.RenewOn = []int{http.StatusUnauthorized}
	}
	for _, c := range l.RenewOn {
		if c < 400 || c > 499 {
			return errors.New("renew_on holds 4xx statuses, e.g. 401 or 403")
		}
	}
	if l.RenewAfterS < 0 || l.RenewAfterS > 30*86400 {
		return errors.New("renew_after_s must be 0 to 2592000")
	}
	return nil
}

func validHeaderName(k string) bool {
	if k == "" || len(k) > 100 {
		return false
	}
	for _, r := range k {
		if !(r == '-' || r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return false
		}
	}
	return true
}

// LoginPath reports whether an agent's canonical path is the service's
// login endpoint, which agents may never call: it takes the real password.
func LoginPath(svc *store.Service, p string) bool {
	if svc.AuthType != "session" || svc.Login == nil {
		return false
	}
	trim := func(s string) string { return strings.ToLower(strings.TrimRight(s, "/")) }
	return trim(p) == trim(svc.Login.Path)
}

func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// fill puts the username and password into a template, encoded for where
// the template is used.
func fill(tmpl string, sec Secrets, enc func(string) string) []byte {
	r := strings.NewReplacer("{{username}}", enc(sec["username"]), "{{password}}", enc(sec["password"]))
	return []byte(r.Replace(tmpl))
}

func loginErr(hint string, retry bool, detail string) *UpstreamError {
	return &UpstreamError{Kind: "login", Hint: "sparekey could not log in to this service: " + hint, Retryable: retry, Detail: detail}
}

// login runs the login request and returns the session token.
func (p *Proxy) login(ctx context.Context, svc *store.Service, sec Secrets) (string, time.Duration, error) {
	l := svc.Login
	if l == nil {
		return "", 0, loginErr("it has no login settings. The user can add them in the service settings.", false, "")
	}
	for _, f := range []string{"username", "password"} {
		if strings.Contains(l.Body+l.Query+strings.Join(l.Headers, "\n"), "{{"+f+"}}") && sec[f] == "" {
			return "", 0, loginErr("its "+f+" is not set. The user can set it in the service settings.", false, "")
		}
	}
	base, err := ValidateBaseURL(svc)
	if err != nil {
		return "", 0, loginErr("the base URL is not valid.", false, err.Error())
	}
	u := *base
	u.Path = strings.TrimRight(base.Path, "/") + l.Path
	u.RawPath = ""
	if l.Query != "" {
		u.RawQuery = string(fill(l.Query, sec, url.QueryEscape))
	}
	var body io.Reader
	if l.Body != "" {
		if l.BodyType == "form" {
			body = bytes.NewReader(fill(l.Body, sec, url.QueryEscape))
		} else {
			body = bytes.NewReader(fill(l.Body, sec, jsonText))
		}
	}
	req, err := http.NewRequestWithContext(ctx, l.Method, u.String(), body)
	if err != nil {
		return "", 0, loginErr("the login request could not be built.", false, "")
	}
	if body != nil {
		ct := "application/json"
		if l.BodyType == "form" {
			ct = "application/x-www-form-urlencoded"
		}
		req.Header.Set("Content-Type", ct)
	}
	req.Header.Set("Accept", "application/json, */*")
	req.Header.Set("User-Agent", "sparekey-mcp/0.1")
	for _, hl := range l.Headers {
		k, v, _ := strings.Cut(hl, ":")
		v = string(fill(strings.TrimSpace(v), sec, func(s string) string { return s }))
		if strings.ContainsAny(v, "\r\n") {
			return "", 0, loginErr("a login header would break the request.", false, "")
		}
		req.Header.Set(strings.TrimSpace(k), v)
	}
	c, err := p.client(svc)
	if err != nil {
		return "", 0, loginErr("the service's TLS settings are not valid.", false, err.Error())
	}
	red := NewRedactor(svc, sec)
	resp, err := c.Do(req)
	if err != nil {
		ue := classify(err, c.Timeout, red)
		return "", 0, loginErr("the login request got no answer. "+ue.Hint, ue.Retryable, ue.Detail)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxLoginBody+1))
	if err != nil {
		ue := classify(err, c.Timeout, red)
		return "", 0, loginErr("the login answer broke off. "+ue.Hint, ue.Retryable, ue.Detail)
	}
	detail := func() string {
		d, _ := red.Apply(fmt.Sprintf("login HTTP %d: %.300s", resp.StatusCode, data))
		return d
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return "", 0, loginErr(fmt.Sprintf("the login endpoint answered HTTP %d. Retry later.", resp.StatusCode), true, detail())
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return "", 0, loginErr(fmt.Sprintf("the service refused the username or password (HTTP %d). The user can check them in the service settings.", resp.StatusCode), false, detail())
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "", 0, loginErr("the login endpoint redirected; sparekey doesn't follow redirects with credentials. The user can check the login path.", false, detail())
	case resp.StatusCode >= 400:
		return "", 0, loginErr(fmt.Sprintf("the login endpoint answered HTTP %d. The user can check the login settings.", resp.StatusCode), false, detail())
	}
	if len(data) > maxLoginBody {
		return "", 0, loginErr("the login answer is too large.", false, "")
	}
	var tok string
	switch l.TokenFrom {
	case "cookie":
		for _, ck := range resp.Cookies() {
			if ck.Name == l.TokenKey && ck.Value != "" {
				tok = ck.Value
			}
		}
	case "header":
		tok = resp.Header.Get(l.TokenKey)
	default:
		tok = jsonPath(data, l.TokenKey)
	}
	if tok == "" {
		// Some APIs answer 200 to a wrong password ("Fails.", success:false).
		return "", 0, loginErr(fmt.Sprintf("the login answer held no session token (%s %s). The username or password may be wrong, or the token is somewhere else; the user can check both in the service settings.", l.TokenFrom, l.TokenKey), false, detail())
	}
	if strings.ContainsAny(tok, "\r\n") || len(tok) > 16<<10 {
		return "", 0, loginErr("the login answer held a malformed session token.", false, "")
	}
	life := sessionLife
	if l.RenewAfterS > 0 {
		life = time.Duration(l.RenewAfterS) * time.Second
	}
	return tok, max(life, minTokenLife), nil
}

// jsonPath reads a string or number at a dot path such as data.sid or
// items.0.token. It returns "" when the path doesn't lead to one.
func jsonPath(data []byte, path string) string {
	var v any
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return ""
	}
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i < 0 || i >= len(x) {
				return ""
			}
			v = x[i]
		default:
			return ""
		}
	}
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

// applySession puts the session token where the service expects it.
func applySession(req *http.Request, svc *store.Service, tok string) {
	l := svc.Login
	switch l.SendAs {
	case "header":
		req.Header.Set(l.SendName, strings.ReplaceAll(l.SendValue, "{{token}}", tok))
	case "cookie":
		req.AddCookie(&http.Cookie{Name: l.SendName, Value: tok})
	case "query":
		q := req.URL.Query()
		q.Set(l.SendName, tok)
		req.URL.RawQuery = q.Encode()
	}
}
