package store

import (
	"database/sql"
	"errors"
	"strings"
)

// usersAndOAuth is migration 3. Users that exist before it are the 0.1
// bootstrap admin, so they become admins.
const usersAndOAuth = `
ALTER TABLE users ADD COLUMN email TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN role TEXT NOT NULL DEFAULT 'user';
ALTER TABLE users ADD COLUMN oidc_iss TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN oidc_sub TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN last_login INTEGER NOT NULL DEFAULT 0;
UPDATE users SET role='admin';
CREATE UNIQUE INDEX users_oidc ON users(oidc_iss, oidc_sub) WHERE oidc_sub != '';
CREATE TABLE oauth_clients (
  id TEXT PRIMARY KEY, name TEXT NOT NULL, redirect_uris TEXT NOT NULL, secret_hash TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL, created_by TEXT NOT NULL DEFAULT '', last_used INTEGER NOT NULL DEFAULT 0);
CREATE TABLE oauth_grants (
  id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  client_id TEXT NOT NULL REFERENCES oauth_clients(id) ON DELETE CASCADE,
  resource TEXT NOT NULL DEFAULT '', scope TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0, revoked INTEGER NOT NULL DEFAULT 0);
CREATE INDEX oauth_grants_user ON oauth_grants(user_id);
CREATE TABLE oauth_tokens (
  hash TEXT PRIMARY KEY, grant_id TEXT NOT NULL REFERENCES oauth_grants(id) ON DELETE CASCADE,
  kind TEXT NOT NULL, expires INTEGER NOT NULL, used INTEGER NOT NULL DEFAULT 0);
CREATE INDEX oauth_tokens_grant ON oauth_tokens(grant_id);
ALTER TABLE agent_keys ADD COLUMN all_services INTEGER NOT NULL DEFAULT 1;
CREATE TABLE key_services (
  key_id TEXT NOT NULL REFERENCES agent_keys(id) ON DELETE CASCADE,
  service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
  PRIMARY KEY(key_id, service_id));
CREATE INDEX rules_key ON rules(service_id, agent_key_id) WHERE agent_key_id IS NOT NULL;
ALTER TABLE suggested ADD COLUMN key_id TEXT NOT NULL DEFAULT '';
`

const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

type User struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	PwHash    string `json:"-"`
	Email     string `json:"email"`
	Role      string `json:"role"`
	OIDCIss   string `json:"-"`
	OIDCSub   string `json:"-"`
	SSO       bool   `json:"sso"`
	Disabled  bool   `json:"disabled"`
	Lost      bool   `json:"lost"` // the identity provider no longer lets them in
	Created   int64  `json:"created"`
	LastLogin int64  `json:"last_login"`
}

const userCols = `id,name,pw_hash,email,role,oidc_iss,oidc_sub,disabled,lost,created,last_login`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	u := &User{}
	err := sc.Scan(&u.ID, &u.Name, &u.PwHash, &u.Email, &u.Role, &u.OIDCIss, &u.OIDCSub, &u.Disabled, &u.Lost, &u.Created, &u.LastLogin)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	u.SSO = u.OIDCSub != ""
	return u, err
}

// Active says whether the user may act: not disabled here and not removed
// at the identity provider.
func (u *User) Active() bool { return !u.Disabled && !u.Lost }

func (s *Store) UserByName(name string) (*User, error) {
	return scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE name=?`, name))
}
func (s *Store) UserByID(id string) (*User, error) {
	return scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id))
}
func (s *Store) UserByOIDC(iss, sub string) (*User, error) {
	return scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE oidc_iss=? AND oidc_sub=? AND oidc_sub!=''`, iss, sub))
}

func (s *Store) Users() ([]*User, error) {
	rows, err := s.DB.Query(`SELECT ` + userCols + ` FROM users ORDER BY created`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UpsertUser creates or updates the local (password) user name. A new one
// gets role; an existing one keeps its role.
func (s *Store) UpsertUser(name, hash, role string) (*User, error) {
	u, err := s.UserByName(name)
	if err != nil {
		return nil, err
	}
	if u == nil {
		u = &User{ID: NewID(), Name: name, Role: role}
		_, err = s.DB.Exec(`INSERT INTO users(id,name,pw_hash,role,created) VALUES(?,?,?,?,?)`, u.ID, name, hash, role, now())
	} else {
		_, err = s.DB.Exec(`UPDATE users SET pw_hash=? WHERE id=?`, hash, u.ID)
	}
	u.PwHash = hash
	return u, err
}

// LinkOIDC ties an identity from the identity provider to an existing user,
// so a 0.1 admin keeps its data (credentials are sealed to the user's id).
func (s *Store) LinkOIDC(id, iss, sub, email, role string) error {
	_, err := s.DB.Exec(`UPDATE users SET oidc_iss=?, oidc_sub=?, email=?, role=?, last_login=? WHERE id=?`, iss, sub, email, role, now(), id)
	return err
}

// CreateOIDCUser makes a user on first sign-in. The name must be unique, so
// a number is added when it is taken.
func (s *Store) CreateOIDCUser(name, iss, sub, email, role string) (*User, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "user"
	}
	if len(name) > 60 {
		name = name[:60]
	}
	base := name
	for i := 2; ; i++ {
		u, err := s.UserByName(name)
		if err != nil {
			return nil, err
		}
		if u == nil {
			break
		}
		if i > 1000 {
			return nil, errors.New("no free user name")
		}
		name = base + "-" + itoa(i)
	}
	u := &User{ID: NewID(), Name: name, Email: email, Role: role, OIDCIss: iss, OIDCSub: sub, SSO: true, Created: now()}
	u.LastLogin = u.Created
	_, err := s.DB.Exec(`INSERT INTO users(id,name,pw_hash,email,role,oidc_iss,oidc_sub,created,last_login) VALUES(?,?,'',?,?,?,?,?,?)`,
		u.ID, u.Name, email, role, iss, sub, u.Created, u.LastLogin)
	return u, err
}

func itoa(i int) string {
	b := []byte{}
	for ; i > 0; i /= 10 {
		b = append([]byte{byte('0' + i%10)}, b...)
	}
	return string(b)
}

// UpdateLogin refreshes what the identity provider says at each sign-in.
// A sign-in the provider allowed clears lost.
func (s *Store) UpdateLogin(id, email, role string) error {
	_, err := s.DB.Exec(`UPDATE users SET email=?, role=?, last_login=?, lost=0, idp_checked=? WHERE id=?`, email, role, now(), now(), id)
	return err
}

func (s *Store) TouchLogin(id string) {
	s.DB.Exec(`UPDATE users SET last_login=? WHERE id=?`, now(), id)
}

// SetUserDisabled switches a user off or on. Off ends their admin UI
// sign-ins and connected apps at once; agent keys stop while it lasts.
func (s *Store) SetUserDisabled(id string, disabled bool) error {
	_, err := s.DB.Exec(`UPDATE users SET disabled=? WHERE id=?`, disabled, id)
	if err == nil && disabled {
		err = s.cutAccess(id)
	}
	return err
}

// cutAccess ends a user's admin UI sign-ins and connected apps.
func (s *Store) cutAccess(id string) error {
	if _, err := s.DB.Exec(`UPDATE oauth_grants SET revoked=1 WHERE user_id=?`, id); err != nil {
		return err
	}
	if _, err := s.DB.Exec(`DELETE FROM oauth_tokens WHERE grant_id IN (SELECT id FROM oauth_grants WHERE user_id=?)`, id); err != nil {
		return err
	}
	return s.DeleteUserUISessions(id)
}

// DeleteUser removes a user and everything they own. Audit rows stay until
// they age out.
func (s *Store) DeleteUser(id string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`DELETE FROM services WHERE owner_id=?`, // credentials, rules and the rest cascade
		`DELETE FROM agent_keys WHERE owner_id=?`,
		`DELETE FROM suggested_services WHERE owner_id=?`,
		`DELETE FROM passkeys WHERE owner_id=?`,
		`DELETE FROM users WHERE id=?`, // grants and tokens cascade
	} {
		if _, err := tx.Exec(q, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM meta WHERE k=?`, trustNoteKey(id)); err != nil {
		return err
	}
	return tx.Commit()
}

// The "only add APIs you trust" note is a per-user setting kept in meta, so
// it needs no schema change.
func trustNoteKey(user string) string { return "trust_note_hidden:" + user }

func (s *Store) TrustNoteHidden(user string) (bool, error) {
	v, err := s.GetMeta(trustNoteKey(user))
	return v == "1", err
}

func (s *Store) SetTrustNoteHidden(user string, hidden bool) error {
	if !hidden {
		_, err := s.DB.Exec(`DELETE FROM meta WHERE k=?`, trustNoteKey(user))
		return err
	}
	return s.SetMeta(trustNoteKey(user), "1")
}

// ActiveUser says whether id is a user who may still act: it exists, is
// not disabled and was not removed at the identity provider.
func (s *Store) ActiveUser(id string) bool {
	var d bool
	err := s.DB.QueryRow(`SELECT disabled OR lost FROM users WHERE id=?`, id).Scan(&d)
	return err == nil && !d
}
