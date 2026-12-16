package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"sparekey-mcp/internal/store"
)

// Client ID Metadata Documents (draft-ietf-oauth-client-id-metadata-document):
// a client's ID is an https URL, and the document at that URL lists its name
// and return addresses. claude.ai and ChatGPT sign in this way. sparekey
// fetches the document only from public addresses, keeps it an hour, and
// stores the client like a registered one so grants can refer to it.

const (
	cimdMaxBytes = 32 << 10
	cimdTTL      = time.Hour
	cimdMax      = 500 // cached documents
	cimdPrefix   = "https://"
)

type cimdEntry struct {
	c   *store.OAuthClient
	err error
	exp time.Time
}

// isCIMD reports whether a client_id is a metadata document URL.
func isCIMD(id string) bool { return strings.HasPrefix(id, cimdPrefix) }

// cimdURL checks a client_id URL as the draft requires: https, a path, no
// dot segments, fragment, user info or query.
func cimdURL(id string) (*url.URL, error) {
	if len(id) > 500 {
		return nil, errors.New("client_id URL is too long")
	}
	u, err := url.Parse(id)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return nil, errors.New("client_id must be an https URL without a query, fragment or user info")
	}
	if u.Path == "" || u.Path == "/" {
		return nil, errors.New("client_id URL must have a path")
	}
	for _, s := range strings.Split(u.EscapedPath(), "/") {
		if s == "." || s == ".." || strings.Contains(strings.ToLower(s), "%2e") || strings.Contains(strings.ToLower(s), "%2f") {
			return nil, errors.New("client_id URL must not have dot segments")
		}
	}
	if u.String() != id {
		return nil, errors.New("client_id URL is not in its plain form")
	}
	return u, nil
}

// cimdClient returns the client a metadata URL describes, fetching it if it
// isn't cached.
func (s *Server) cimdClient(ctx context.Context, id string) (*store.OAuthClient, error) {
	if s.Fetch == nil {
		return nil, errors.New("this sparekey does not accept client metadata URLs")
	}
	now := time.Now()
	s.mu.Lock()
	if e := s.cimd[id]; e != nil && now.Before(e.exp) {
		s.mu.Unlock()
		return e.c, e.err
	}
	s.mu.Unlock()
	c, err := s.fetchCIMD(ctx, id)
	ttl := cimdTTL
	if err != nil {
		ttl = time.Minute // a broken document may be fixed soon
	}
	s.mu.Lock()
	if len(s.cimd) >= cimdMax {
		for k, e := range s.cimd {
			if now.After(e.exp) || len(s.cimd) >= cimdMax {
				delete(s.cimd, k)
			}
		}
	}
	s.cimd[id] = &cimdEntry{c: c, err: err, exp: now.Add(ttl)}
	s.mu.Unlock()
	return c, err
}

func (s *Server) fetchCIMD(ctx context.Context, id string) (*store.OAuthClient, error) {
	u, err := cimdURL(id)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "sparekey-mcp")
	resp, err := s.Fetch.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not fetch the client's metadata from %s", u.Host)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("the client's metadata at %s answered HTTP %d", u.Host, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, cimdMaxBytes+1))
	if err != nil || len(b) > cimdMaxBytes {
		return nil, errors.New("the client's metadata is too large or broken")
	}
	var doc struct {
		ClientID     string   `json:"client_id"`
		ClientName   string   `json:"client_name"`
		RedirectURIs []string `json:"redirect_uris"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
		GrantTypes   []string `json:"grant_types"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, errors.New("the client's metadata is not valid JSON")
	}
	if doc.ClientID != id {
		return nil, errors.New("the client's metadata names a different client_id")
	}
	// No secret can be shared with a document anyone can read, and sparekey
	// does not verify signed client assertions.
	if doc.AuthMethod != "" && doc.AuthMethod != "none" {
		return nil, fmt.Errorf("client authentication %q is not supported for metadata URLs; use none", doc.AuthMethod)
	}
	if len(doc.GrantTypes) > 0 && !slices.Contains(doc.GrantTypes, "authorization_code") {
		return nil, errors.New("the client's metadata does not use the authorization_code grant")
	}
	if len(doc.RedirectURIs) == 0 || len(doc.RedirectURIs) > 10 {
		return nil, errors.New("the client's metadata must list 1 to 10 redirect_uris")
	}
	for _, r := range doc.RedirectURIs {
		if !validRedirect(r) {
			return nil, errors.New("the client's metadata lists a redirect URI sparekey does not accept")
		}
	}
	name := doc.ClientName
	if strings.TrimSpace(name) == "" {
		name = u.Host
	}
	return &store.OAuthClient{ID: id, Name: cleanName(name), RedirectURIs: doc.RedirectURIs, CreatedBy: "cimd:" + u.Host}, nil
}

// lookupClient finds a registered client, or one described by a metadata
// URL. A metadata client is saved (or refreshed) so grants can refer to it.
func (s *Server) lookupClient(ctx context.Context, id string) (*store.OAuthClient, error) {
	if !isCIMD(id) {
		return s.S.OAuthClient(id)
	}
	c, err := s.cimdClient(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.S.PutOAuthClient(c); err != nil {
		return nil, err
	}
	return c, nil
}
