package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"time"
)

// UpstreamError is a failure to get any answer from the API, described for
// an agent: a short kind, a one-line hint and whether retrying makes sense.
// Detail (scrubbed of secrets) goes only to the audit log, never to agents,
// because it can hold internal addresses.
type UpstreamError struct {
	Kind      string
	Hint      string
	Retryable bool
	Detail    string
}

func (e *UpstreamError) Error() string {
	if e.Detail != "" {
		return e.Kind + ": " + e.Hint + " (" + e.Detail + ")"
	}
	return e.Kind + ": " + e.Hint
}

// RequestError is a request sparekey refuses to send.
type RequestError struct{ Kind, Hint string }

func (e *RequestError) Error() string { return e.Hint }

// blockedAddr marks a connection refused by the address guard.
type blockedAddr struct{ msg string }

func (b *blockedAddr) Error() string { return b.msg }

func classify(err error, timeout time.Duration, red *Redactor) *UpstreamError {
	detail, _ := red.Apply(err.Error())
	ue := func(kind, hint string, retry bool) *UpstreamError {
		return &UpstreamError{Kind: kind, Hint: hint, Retryable: retry, Detail: detail}
	}
	var ba *blockedAddr
	var dns *net.DNSError
	var ua x509.UnknownAuthorityError
	var he x509.HostnameError
	var ci x509.CertificateInvalidError
	var cv *tls.CertificateVerificationError
	var rh tls.RecordHeaderError
	var ne net.Error
	switch {
	case errors.As(err, &ba) && strings.Contains(ba.msg, "(loopback)"):
		return ue("blocked_address", "The base URL points at localhost, which is sparekey's own machine and always blocked. Propose the service again with the app's network address (its LAN IP or host name) under a new name; retrying won't help.", false)
	case errors.As(err, &ba) && strings.Contains(ba.msg, "is private"):
		return ue("blocked_address", "The API is on a private (LAN) address and this service doesn't allow those. The user can tick 'private/LAN address' in the service's settings; retrying won't help.", false)
	case errors.As(err, &ba):
		return ue("blocked_address", "sparekey never calls this address (link-local or cloud metadata); retrying won't help.", false)
	case errors.Is(err, context.Canceled):
		return ue("cancelled", "The call was cancelled before the API answered.", true)
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return ue("timeout", fmt.Sprintf("The API did not answer within %s. Retry later, or ask for less data (paging, filters).", timeout), true)
	case errors.As(err, &dns):
		return ue("dns", "The API's host name did not resolve. The base URL may be wrong, or DNS is down.", dns.IsTemporary || dns.IsTimeout)
	case errors.Is(err, syscall.ECONNREFUSED):
		return ue("connection_refused", "Nothing is listening at the API's address; the API may be down or restarting.", true)
	case errors.As(err, &ua) || errors.As(err, &he) || errors.As(err, &ci) || errors.As(err, &cv) || errors.As(err, &rh) || strings.Contains(err.Error(), "tls:"):
		return ue("tls", "The TLS handshake failed (untrusted, expired or wrong-host certificate, or the API does not speak TLS). The user can add a CA or fix the base URL in the service settings; retrying won't help.", false)
	case errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return ue("connection_reset", "The API closed the connection before answering. Retrying may help.", true)
	case errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH):
		return ue("unreachable", "The API's network is unreachable from sparekey.", true)
	}
	return ue("network", "sparekey could not reach the API.", true)
}
