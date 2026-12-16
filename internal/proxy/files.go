package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/textproto"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// File is a binary body held by sparekey: downloaded from an API, fetched
// from a URL or uploaded by an agent.
type File struct {
	Data []byte
	Type string // media type
	Name string
}

// fileName takes a file name from a Content-Disposition header, else from
// the last segment of a URL path, and keeps it to printable characters.
func fileName(cd, urlPath string) string {
	if _, params, err := mime.ParseMediaType(cd); err == nil {
		if n := CleanName(params["filename"]); n != "" {
			return n
		}
	}
	return CleanName(urlPath)
}

// CleanName keeps the last path segment of a file name, printable only.
func CleanName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == '"' {
			return -1
		}
		return r
	}, name)
	if name == "." || name == "/" || name == ".." {
		return ""
	}
	if len(name) > 200 {
		name = name[len(name)-200:]
	}
	return name
}

// IsImage is true for the image types MCP clients show inline.
func IsImage(ct string) bool {
	mt, _, _ := mime.ParseMediaType(ct)
	switch strings.ToLower(mt) {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return true
	}
	return false
}

var ErrFetchOff = errors.New("fetching files from URLs is turned off on this server")

// FetchFile GETs a file from a URL for use as a request body. It sends no
// credential, follows up to 5 redirects, and every connection goes through
// the same address guard as API calls: public addresses only unless the
// server allows LAN fetches (FetchMode "private").
func (p *Proxy) FetchFile(ctx context.Context, raw string) (*File, error) {
	if p.FetchMode == "off" {
		return nil, ErrFetchOff
	}
	lan := p.FetchMode == "private"
	checkURL := func(u *url.URL) error {
		if u.Scheme != "https" && !(lan && u.Scheme == "http") {
			return &RequestError{Kind: "bad_request", Hint: "file URLs must be https"}
		}
		if u.Host == "" || u.User != nil {
			return &RequestError{Kind: "bad_request", Hint: "file URL needs a host and no user info"}
		}
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, &RequestError{Kind: "bad_request", Hint: "file URL does not parse"}
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return errors.New("dial target is not an IP")
		}
		if err := p.ipAllowed(ip, lan); err != nil {
			return &blockedAddr{err.Error()}
		}
		return nil
	}}
	c := &http.Client{
		Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, ForceAttemptHTTP2: true,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.fetchRoots}, TLSHandshakeTimeout: 10 * time.Second},
		Timeout: 120 * time.Second,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return checkURL(r.URL)
		},
	}
	defer c.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "sparekey-mcp")
	resp, err := c.Do(req)
	if err != nil {
		return nil, fetchErr(err, c.Timeout)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		// A generic message, not the status code: an agent picks the URL, so
		// a precise code would turn file fetches into an SSRF status oracle.
		return nil, errFetchFailed
	}
	if resp.ContentLength > p.fileCap() {
		return nil, &RequestError{Kind: "too_large", Hint: fmt.Sprintf("file over the %d MB limit", p.fileCap()>>20)}
	}
	data, release, err := ReadBody(p.Mem, resp.Body, 0, p.fileCap()+1)
	defer release() // the caller counts the file while it uses it
	if err != nil {
		if errors.Is(err, ErrBusy) {
			return nil, err
		}
		return nil, fetchErr(err, c.Timeout)
	}
	if int64(len(data)) > p.fileCap() {
		return nil, &RequestError{Kind: "too_large", Hint: fmt.Sprintf("file over the %d MB limit", p.fileCap()>>20)}
	}
	ct := resp.Header.Get("Content-Type")
	if err := CheckContent(ct, data); err != nil {
		return nil, err
	}
	if mt, _, err := mime.ParseMediaType(ct); err == nil {
		ct = mt
	} else {
		ct = http.DetectContentType(data)
	}
	return &File{Data: data, Type: ct, Name: fileName(resp.Header.Get("Content-Disposition"), resp.Request.URL.Path)}, nil
}

// Part is one field of a multipart/form-data body.
type Part struct {
	Name  string
	Value string // text field
	File  *File  // file field, if set
}

// Multipart builds a multipart/form-data body and its Content-Type.
func Multipart(parts []Part) ([]byte, string, error) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, p := range parts {
		if p.File == nil {
			if err := w.WriteField(p.Name, p.Value); err != nil {
				return nil, "", err
			}
			continue
		}
		h := textproto.MIMEHeader{}
		name := p.File.Name
		if name == "" {
			name = "file"
		}
		cd := mime.FormatMediaType("form-data", map[string]string{"name": p.Name, "filename": name})
		if cd == "" {
			cd = mime.FormatMediaType("form-data", map[string]string{"name": p.Name, "filename": "file"})
		}
		if cd == "" {
			return nil, "", fmt.Errorf("bad form field name %q", p.Name)
		}
		h.Set("Content-Disposition", cd)
		t := p.File.Type
		if t == "" {
			t = "application/octet-stream"
		}
		h.Set("Content-Type", t)
		pw, err := w.CreatePart(h)
		if err != nil {
			return nil, "", err
		}
		pw.Write(p.File.Data)
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return b.Bytes(), w.FormDataContentType(), nil
}

// errFetchFailed is the one answer an agent gets when a file URL does not
// yield a file. It never says why (status code, refused, DNS, unreachable),
// because the agent chooses the URL: a precise reason would let it scan the
// network and read internal HTTP status codes through the file fetch.
var errFetchFailed = &RequestError{Kind: "bad_request", Hint: "could not fetch the file URL (no file was returned)"}

func fetchErr(err error, timeout time.Duration) error {
	var re *RequestError
	if errors.As(err, &re) {
		return re
	}
	// The address guard's refusal is safe to name: it fires on the URL the
	// agent gave, before any connection, and tells it nothing about a
	// reachable host. Everything else collapses to one message.
	if ue := classify(err, timeout, nil); ue.Kind == "blocked_address" {
		return &RequestError{Kind: "refused", Hint: "the file URL points at a blocked address; sparekey only fetches files from public addresses"}
	}
	return errFetchFailed
}

// PublicClient makes requests to public addresses only (no private, loopback,
// link-local or metadata addresses, checked at dial time), follows no
// redirects and gives up after timeout. sparekey uses it for documents it
// fetches on a stranger's word, such as OAuth client metadata.
func (p *Proxy) PublicClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: timeout, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return errors.New("dial target is not an IP")
		}
		if err := p.ipAllowed(ip, false); err != nil {
			return &blockedAddr{err.Error()}
		}
		return nil
	}}
	return &http.Client{
		Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext, ForceAttemptHTTP2: true,
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.fetchRoots}, TLSHandshakeTimeout: timeout},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
