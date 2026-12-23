package store

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

type OAuthClient struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	SecretHash   string   `json:"-"` // sha256 hex; empty for public clients
	Created      int64    `json:"created"`
	CreatedBy    string   `json:"-"`
	LastUsed     int64    `json:"last_used"`
}

func (s *Store) AddOAuthClient(c *OAuthClient) error {
	b, _ := json.Marshal(c.RedirectURIs)
	c.Created = now()
	_, err := s.DB.Exec(`INSERT INTO oauth_clients(id,name,redirect_uris,secret_hash,created,created_by) VALUES(?,?,?,?,?,?)`, c.ID, c.Name, string(b), c.SecretHash, c.Created, c.CreatedBy)
	return err
}

// PutOAuthClient saves a client described by a metadata URL, or refreshes
// its name and redirect URIs. It never sets a secret.
func (s *Store) PutOAuthClient(c *OAuthClient) error {
	b, _ := json.Marshal(c.RedirectURIs)
	c.Created = now()
	_, err := s.DB.Exec(`INSERT INTO oauth_clients(id,name,redirect_uris,secret_hash,created,created_by) VALUES(?,?,?,'',?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, redirect_uris=excluded.redirect_uris, secret_hash=''`, c.ID, c.Name, string(b), c.Created, c.CreatedBy)
	return err
}

func (s *Store) OAuthClient(id string) (*OAuthClient, error) {
	c := &OAuthClient{}
	var uris string
	err := s.DB.QueryRow(`SELECT id,name,redirect_uris,secret_hash,created,created_by,last_used FROM oauth_clients WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &uris, &c.SecretHash, &c.Created, &c.CreatedBy, &c.LastUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal([]byte(uris), &c.RedirectURIs)
	return c, err
}

// CountClients counts all registered clients, for the overall cap.
func (s *Store) CountClients() int {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM oauth_clients`).Scan(&n)
	return n
}

// CountClientsSince counts registrations from one source, for the
// registration limit.
func (s *Store) CountClientsSince(by string, since time.Time) int {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM oauth_clients WHERE created_by=? AND created>=?`, by, since.UnixMilli()).Scan(&n)
	return n
}

type OAuthGrant struct {
	ID         string   `json:"id"`
	UserID     string   `json:"-"`
	ClientID   string   `json:"client_id"`
	ClientName string   `json:"client_name"`
	Name       string   `json:"name"` // what the user calls it; '' = ClientName
	Redirects  []string `json:"-"`    // the client's redirect URIs
	Resource   string   `json:"-"`
	Scope      string   `json:"scope"`
	Created    int64    `json:"created"`
	LastUsed   int64    `json:"last_used"`
	Revoked    bool     `json:"-"`
	// Services the sign-in may use (nil: every service of the user), and
	// whether it may only read. Chosen on the consent screen.
	Services []string `json:"services"`
	ReadOnly bool     `json:"read_only"`
	Expires  int64    `json:"expires"` // unix ms the user set; 0 = never
}

// Tok is a token to store: only its hash is kept.
type Tok struct {
	Hash, Kind string
	Exp        time.Time
}

// NewGrant creates a grant together with its first tokens, in one
// transaction, so pruning never sees a grant with no token.
func (s *Store) NewGrant(g *OAuthGrant, toks ...Tok) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	g.ID, g.Created = NewID(), now()
	svcs := ""
	if g.Services != nil {
		b, _ := json.Marshal(g.Services)
		svcs = string(b)
	}
	if _, err := tx.Exec(`INSERT INTO oauth_grants(id,user_id,client_id,resource,scope,created,last_used,services,read_only) VALUES(?,?,?,?,?,?,?,?,?)`,
		g.ID, g.UserID, g.ClientID, g.Resource, g.Scope, g.Created, g.Created, svcs, g.ReadOnly); err != nil {
		return err
	}
	for _, t := range toks {
		if _, err := tx.Exec(`INSERT INTO oauth_tokens(hash,grant_id,kind,expires) VALUES(?,?,?,?)`, t.Hash, g.ID, t.Kind, t.Exp.UnixMilli()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Rotate marks refresh token old as used and stores the new tokens, in one
// transaction. It reports false if old was already used, so two refreshes
// racing on one token can't both win.
func (s *Store) Rotate(old, grant string, toks ...Tok) (bool, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE oauth_tokens SET used=? WHERE hash=? AND kind='refresh' AND used=0`, now(), old)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, nil
	}
	for _, t := range toks {
		if _, err := tx.Exec(`INSERT INTO oauth_tokens(hash,grant_id,kind,expires) VALUES(?,?,?,?)`, t.Hash, grant, t.Kind, t.Exp.UnixMilli()); err != nil {
			return false, err
		}
	}
	return true, tx.Commit()
}

const grantCols = `g.id,g.user_id,g.client_id,c.name,g.name,c.redirect_uris,g.resource,g.scope,g.created,g.last_used,g.revoked,g.services,g.read_only,g.expires`

func scanGrant(sc interface{ Scan(...any) error }) (*OAuthGrant, error) {
	g := &OAuthGrant{}
	var svcs, ru string
	err := sc.Scan(&g.ID, &g.UserID, &g.ClientID, &g.ClientName, &g.Name, &ru, &g.Resource, &g.Scope, &g.Created, &g.LastUsed, &g.Revoked, &svcs, &g.ReadOnly, &g.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		json.Unmarshal([]byte(ru), &g.Redirects)
	}
	if err == nil {
		err = grantServices(g, svcs)
	}
	return g, err
}

func grantServices(g *OAuthGrant, svcs string) error {
	if svcs == "" {
		return nil
	}
	g.Services = []string{}
	return json.Unmarshal([]byte(svcs), &g.Services)
}

// Grants lists a user's live connections, newest first.
func (s *Store) Grants(user string) ([]*OAuthGrant, error) {
	rows, err := s.DB.Query(`SELECT `+grantCols+` FROM oauth_grants g JOIN oauth_clients c ON c.id=g.client_id
		WHERE g.user_id=? AND g.revoked=0 ORDER BY g.created DESC`, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*OAuthGrant{}
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// SetGrantAccess changes what a user's connected app may use: services nil
// means every service (including ones added later), otherwise only those of
// the user's services listed. readOnly allows only GET and HEAD.
func (s *Store) SetGrantAccess(user, id string, services []string, readOnly bool) error {
	svcs := ""
	if services != nil {
		mine := []string{}
		for _, sid := range services {
			var n int
			if err := s.DB.QueryRow(`SELECT count(*) FROM services WHERE id=? AND owner_id=?`, sid, user).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				mine = append(mine, sid)
			}
		}
		b, _ := json.Marshal(mine)
		svcs = string(b)
	}
	r, err := s.DB.Exec(`UPDATE oauth_grants SET services=?, read_only=? WHERE id=? AND user_id=? AND revoked=0`, svcs, readOnly, id, user)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return errors.New("no such connected app")
	}
	return nil
}

// SetGrantExpires sets when a connected app loses access (unix ms; 0 = never).
// DisplayName is what the user sees and calls carry for the grant.
func (g *OAuthGrant) DisplayName() string { return cmp.Or(g.Name, g.ClientName) }

// RenameGrant names one of user's connected apps (” = the client's own name).
func (s *Store) RenameGrant(user, id, name string) error {
	return one(s.DB.Exec(`UPDATE oauth_grants SET name=? WHERE id=? AND user_id=? AND revoked=0`, name, id, user))("no such connection")
}

// GrantAddService lets a connected app that is limited to some services use
// svc too. An app that sees every service is left as it is.
func (s *Store) GrantAddService(user, id, svc string) error {
	var cur string
	var ro bool
	err := s.DB.QueryRow(`SELECT services, read_only FROM oauth_grants WHERE id=? AND user_id=? AND revoked=0`, id, user).Scan(&cur, &ro)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("no such connected app")
		}
		return err
	}
	if cur == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(cur), &list); err != nil {
		return err
	}
	if slices.Contains(list, svc) {
		return nil
	}
	return s.SetGrantAccess(user, id, append(list, svc), ro)
}

func (s *Store) SetGrantExpires(user, id string, at int64) error {
	return one(s.DB.Exec(`UPDATE oauth_grants SET expires=? WHERE id=? AND user_id=? AND revoked=0`, max(at, 0), id, user))("no such connected app")
}

// OAuthPausedKey is the meta key the admin UI sets ("1") to stop new app
// sign-ins. Apps already connected keep working.
const OAuthPausedKey = "oauth_paused"

// RevokeAllGrants disconnects every app of every user. It reports how many.
func (s *Store) RevokeAllGrants() (int64, error) {
	r, err := s.DB.Exec(`UPDATE oauth_grants SET revoked=1 WHERE revoked=0`)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	_, err = s.DB.Exec(`DELETE FROM oauth_tokens`)
	return n, err
}

func (s *Store) RevokeGrant(user, id string) error {
	_, err := s.DB.Exec(`UPDATE oauth_grants SET revoked=1 WHERE id=? AND (user_id=? OR ?='')`, id, user, user)
	if err == nil {
		_, err = s.DB.Exec(`DELETE FROM oauth_tokens WHERE grant_id=?`, id)
	}
	return err
}

// OAuthTokenInfo is a token joined with its grant, client and user.
type OAuthTokenInfo struct {
	Kind    string
	Expires time.Time
	Used    int64 // when a refresh token was rotated, 0 if not yet
	Grant   OAuthGrant
	UserOK  bool // user exists, is not disabled and not removed at the provider
}

func (s *Store) OAuthToken(hash string) (*OAuthTokenInfo, error) {
	t := &OAuthTokenInfo{}
	var exp int64
	var disabled bool
	var svcs, ru string
	g := &t.Grant
	err := s.DB.QueryRow(`SELECT t.kind,t.expires,t.used,`+grantCols+`,u.disabled OR u.lost FROM oauth_tokens t
		JOIN oauth_grants g ON g.id=t.grant_id JOIN oauth_clients c ON c.id=g.client_id JOIN users u ON u.id=g.user_id
		WHERE t.hash=?`, hash).
		Scan(&t.Kind, &exp, &t.Used, &g.ID, &g.UserID, &g.ClientID, &g.ClientName, &g.Name, &ru, &g.Resource, &g.Scope, &g.Created, &g.LastUsed, &g.Revoked, &svcs, &g.ReadOnly, &g.Expires, &disabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.Expires, t.UserOK = time.UnixMilli(exp), !disabled
	json.Unmarshal([]byte(ru), &g.Redirects)
	return t, grantServices(g, svcs)
}

// ClientHasGrant says whether anyone ever connected the client (a revoked
// grant counts).
func (s *Store) ClientHasGrant(client string) bool {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM oauth_grants WHERE client_id=?`, client).Scan(&n)
	return n > 0
}

// TouchGrant records use at most once a minute.
func (s *Store) TouchGrant(id string) {
	t := now()
	s.DB.Exec(`UPDATE oauth_grants SET last_used=? WHERE id=? AND last_used < ?`, t, id, t-60_000)
	s.DB.Exec(`UPDATE oauth_clients SET last_used=? WHERE id=(SELECT client_id FROM oauth_grants WHERE id=?) AND last_used < ?`, t, id, t-60_000)
}

// PruneOAuth deletes expired tokens, grants with no live token left, and
// registered clients that never got a grant. Rotated refresh tokens stay
// until they expire, so reuse of one is always caught. Grants are created
// together with their first tokens, so none is caught half made.
func (s *Store) PruneOAuth(unusedClientAge time.Duration) {
	t := now()
	s.DB.Exec(`DELETE FROM oauth_tokens WHERE expires < ?`, t)
	s.DB.Exec(`DELETE FROM oauth_grants WHERE revoked=1`)
	s.DB.Exec(`DELETE FROM oauth_grants WHERE NOT EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id=oauth_grants.id)`)
	s.DB.Exec(`DELETE FROM oauth_clients WHERE created < ? AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.client_id=oauth_clients.id)`,
		t-unusedClientAge.Milliseconds())
}
