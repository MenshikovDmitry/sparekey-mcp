package proxy

import (
	"regexp"
	"strings"
)

// Signed URLs in API answers are credentials of their own: Manyfold's
// updateContentUrl (?sig=...) gives an hour of write access, an S3 or GCS
// presigned URL or an Azure SAS works for anyone who holds it. An agent that
// gets one could use it directly, outside the rules and the audit log, so
// the values of credential-like query parameters are replaced in every
// answer. The rest of the URL stays: paths, ids and paging parameters are
// untouched.

// signedParams are query parameter names (lower case) whose values are
// redacted. Paging parameters such as page_token or cursor are not listed.
var signedParams = map[string]bool{
	"sig": true, "signature": true, "token": true, "access_token": true, "id_token": true, "refresh_token": true,
	"auth": true, "apikey": true, "api_key": true, "key": true, "secret": true, "password": true, "code": true,
	"x-amz-signature": true, "x-amz-credential": true, "x-amz-security-token": true,
	"x-goog-signature": true, "x-goog-credential": true, "awsaccesskeyid": true, "policy": true, "key-pair-id": true,
}

// queryParam finds name=value after a query separator: ?, &, the JSON escape
// & and the HTML entity &amp;.
var queryParam = regexp.MustCompile(`(\?|&amp;|&|\\u0026)([A-Za-z][A-Za-z0-9_.\-]{0,40})=([^&#"'\s<>\\,;)\]}]+)`)

// RedactSignedURLs replaces the values of credential-like query parameters
// in s with [REDACTED].
func RedactSignedURLs(s string) (string, bool) {
	if !strings.Contains(s, "=") {
		return s, false
	}
	hit := false
	out := queryParam.ReplaceAllStringFunc(s, func(m string) string {
		sub := queryParam.FindStringSubmatch(m)
		if !signedParams[strings.ToLower(sub[2])] || sub[3] == "[REDACTED]" {
			return m
		}
		hit = true
		return sub[1] + sub[2] + "=[REDACTED]"
	})
	return out, hit
}
