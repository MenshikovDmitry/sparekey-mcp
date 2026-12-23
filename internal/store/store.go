// Package store is the SQLite persistence layer. Every user-owned table has
// owner_id; services, rules and credentials belong to one user.
package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
	_ "modernc.org/sqlite"

	"sparekey-mcp/internal/rules"
)

func NewID() string { return ulid.Make().String() }

// ValidName reports whether n can name a service: 1-40 of a-z, 0-9, - or _.
func ValidName(n string) bool {
	if n == "" || len(n) > 40 {
		return false
	}
	for _, c := range n {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}
func now() int64 { return time.Now().UnixMilli() }

type Store struct{ DB *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users (
  id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE, pw_hash TEXT NOT NULL, created INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS services (
  id TEXT PRIMARY KEY, owner_id TEXT NOT NULL, name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
  base_url TEXT NOT NULL, auth_type TEXT NOT NULL, auth_name TEXT NOT NULL DEFAULT '', auth_prefix TEXT NOT NULL DEFAULT '',
  case_insensitive INTEGER NOT NULL DEFAULT 0, allow_private INTEGER NOT NULL DEFAULT 0, allow_http INTEGER NOT NULL DEFAULT 0,
  ca_pem TEXT NOT NULL DEFAULT '', extra_headers TEXT NOT NULL DEFAULT '[]', ops TEXT NOT NULL DEFAULT '[]',
  max_resp_kb INTEGER NOT NULL DEFAULT 1024, timeout_s INTEGER NOT NULL DEFAULT 30,
  created INTEGER NOT NULL, updated INTEGER NOT NULL, UNIQUE(owner_id, name));
CREATE TABLE IF NOT EXISTS credentials (
  id TEXT PRIMARY KEY, owner_id TEXT NOT NULL, service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
  field TEXT NOT NULL, value_ct TEXT NOT NULL, updated INTEGER NOT NULL, UNIQUE(service_id, field));
CREATE TABLE IF NOT EXISTS rules (
  id TEXT PRIMARY KEY, service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE,
  agent_key_id TEXT, method TEXT NOT NULL, pattern TEXT NOT NULL, effect TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS rules_svc ON rules(service_id);
CREATE TABLE IF NOT EXISTS agent_keys (
  id TEXT PRIMARY KEY, owner_id TEXT NOT NULL, name TEXT NOT NULL, hash TEXT NOT NULL,
  created INTEGER NOT NULL, last_used INTEGER, revoked INTEGER NOT NULL DEFAULT 0);
CREATE TABLE IF NOT EXISTS audit (
  id TEXT PRIMARY KEY, ts INTEGER NOT NULL, owner_id TEXT NOT NULL, agent TEXT NOT NULL, service TEXT NOT NULL,
  method TEXT NOT NULL, path TEXT NOT NULL, query TEXT NOT NULL DEFAULT '', decision TEXT NOT NULL,
  rule TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, duration_ms INTEGER NOT NULL DEFAULT 0,
  resp_bytes INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS audit_ts ON audit(ts);
CREATE TABLE IF NOT EXISTS discovered (
  service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE, method TEXT NOT NULL, path TEXT NOT NULL,
  hits INTEGER NOT NULL, last_seen INTEGER NOT NULL, PRIMARY KEY(service_id, method, path));
CREATE TABLE IF NOT EXISTS suggested (
  service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE, method TEXT NOT NULL, path TEXT NOT NULL,
  note TEXT NOT NULL DEFAULT '', agent TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL,
  PRIMARY KEY(service_id, method, path));
CREATE TABLE IF NOT EXISTS declined (
  service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE, method TEXT NOT NULL, path TEXT NOT NULL,
  at INTEGER NOT NULL, PRIMARY KEY(service_id, method, path));
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: one writer; keeps things simple and safe
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return &Store{DB: db}, nil
}

// migrations are numbered by position: migrations[0] is schema version 1.
// They are forward-only: never edit or reorder one that has been released;
// append a new one instead. The version lives in SQLite's user_version.
var migrations = []string{
	schema, // 1: 0.1.0 base schema
	`ALTER TABLE audit ADD COLUMN out_bytes INTEGER NOT NULL DEFAULT 0`, // 2: bytes sent to the agent, for the usage view
	usersAndOAuth, // 3: 0.2.0 multi-user, OIDC identities, OAuth clients and grants
	// 4: per-service file settings: may agents send files fetched from URLs,
	// and which file types the service accepts ('' = any)
	`ALTER TABLE services ADD COLUMN file_urls INTEGER NOT NULL DEFAULT 0;
ALTER TABLE services ADD COLUMN file_types TEXT NOT NULL DEFAULT '';`,
	// 5: OAuth2 client credentials: the token endpoint, scope and how the
	// client authenticates there (basic | body); the ID and secret are credentials
	`ALTER TABLE services ADD COLUMN token_url TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN token_scope TEXT NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN token_auth TEXT NOT NULL DEFAULT '';`,
	// 6: session login settings (JSON, '' = none) and services agents suggested
	`ALTER TABLE services ADD COLUMN login TEXT NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS suggested_services (
  id TEXT PRIMARY KEY, owner_id TEXT NOT NULL DEFAULT '', name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
  base_url TEXT NOT NULL, auth_type TEXT NOT NULL DEFAULT '', docs_url TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '',
  paths TEXT NOT NULL DEFAULT '[]', agent TEXT NOT NULL DEFAULT '', key_id TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL,
  declined INTEGER NOT NULL DEFAULT 0, UNIQUE(owner_id, name));`,
	// 7: read-only agent keys, and limits an OAuth sign-in was approved with
	// (services: JSON list of ids, '' = every service)
	`ALTER TABLE agent_keys ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oauth_grants ADD COLUMN services TEXT NOT NULL DEFAULT '';
ALTER TABLE oauth_grants ADD COLUMN read_only INTEGER NOT NULL DEFAULT 0;`,
	// 8: headers sparekey sends on every call to a service ("Name: value" lines, JSON list)
	// and the non-secret settings an agent proposed with a service (JSON, '' = none)
	`ALTER TABLE services ADD COLUMN default_headers TEXT NOT NULL DEFAULT '[]';
ALTER TABLE suggested_services ADD COLUMN settings TEXT NOT NULL DEFAULT '';`,
	// 9: optional expiry (unix ms, 0 = never) on a service's credential, agent
	// keys and connected apps; a name the user gave a connected app ('' = the
	// client's own); which key or app an audit row was for, so the log shows
	// its current name; browser push subscriptions (auth_ct is sealed)
	`ALTER TABLE services ADD COLUMN cred_expires INTEGER NOT NULL DEFAULT 0;
ALTER TABLE agent_keys ADD COLUMN expires INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oauth_grants ADD COLUMN expires INTEGER NOT NULL DEFAULT 0;
ALTER TABLE oauth_grants ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE audit ADD COLUMN agent_id TEXT NOT NULL DEFAULT '';
CREATE TABLE IF NOT EXISTS push_subs (
  id TEXT PRIMARY KEY, owner_id TEXT NOT NULL, endpoint TEXT NOT NULL UNIQUE, p256dh TEXT NOT NULL, auth_ct TEXT NOT NULL,
  label TEXT NOT NULL DEFAULT '', approvals INTEGER NOT NULL DEFAULT 1, suggestions INTEGER NOT NULL DEFAULT 0,
  created INTEGER NOT NULL, last_ok INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS push_subs_owner ON push_subs(owner_id);`,
	// 10: what an agent says it needs a proposed path or service for, and the
	// same text kept on the rule once approved (purpose_by: the agent, '' = the user)
	`ALTER TABLE suggested ADD COLUMN purpose TEXT NOT NULL DEFAULT '';
ALTER TABLE suggested_services ADD COLUMN purpose TEXT NOT NULL DEFAULT '';
ALTER TABLE rules ADD COLUMN purpose TEXT NOT NULL DEFAULT '';
ALTER TABLE rules ADD COLUMN purpose_by TEXT NOT NULL DEFAULT '';`,
	// 11: a service the user switched off (unix ms when, 0 = on): no agent
	// call goes through and agents see it as off; rules and credentials stay
	`ALTER TABLE services ADD COLUMN off INTEGER NOT NULL DEFAULT 0;`,
	// 12: 0.8.0 passkeys that confirm approvals and access changes
	`
CREATE TABLE IF NOT EXISTS passkeys (
  id TEXT PRIMARY KEY, owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  cred_id TEXT NOT NULL UNIQUE, public_key BLOB NOT NULL, alg INTEGER NOT NULL,
  sign_count INTEGER NOT NULL DEFAULT 0, name TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL, last_used INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS passkeys_owner ON passkeys(owner_id);`,
	// 13: short notes on endpoints (what to send), written by agents or the
	// user; last_ok and fails track whether calls they cover still work
	`
CREATE TABLE IF NOT EXISTS path_notes (
  service_id TEXT NOT NULL REFERENCES services(id) ON DELETE CASCADE, method TEXT NOT NULL, path TEXT NOT NULL,
  note TEXT NOT NULL, author TEXT NOT NULL DEFAULT '', edited INTEGER NOT NULL,
  last_ok INTEGER NOT NULL DEFAULT 0, fails INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY(service_id, method, path));`,
	// 14: admin UI sign-ins, so they survive a restart. Only the SHA-256 of
	// the cookie is kept; expires moves forward on use (idle timeout).
	`
CREATE TABLE IF NOT EXISTS ui_sessions (
  hash TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  created INTEGER NOT NULL, last_used INTEGER NOT NULL, expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS ui_sessions_user ON ui_sessions(user_id);
CREATE INDEX IF NOT EXISTS ui_sessions_expires ON ui_sessions(expires);`,
	// 15: sign-up modes. lost: the identity provider no longer lets the
	// user in (found at a recheck); idp_refresh: its refresh token, sealed,
	// for those rechecks; invites: single-use sign-up links (SHA-256 only)
	`
ALTER TABLE users ADD COLUMN lost INTEGER NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN idp_refresh TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN idp_checked INTEGER NOT NULL DEFAULT 0;
CREATE TABLE IF NOT EXISTS invites (
  id TEXT PRIMARY KEY, hash TEXT NOT NULL UNIQUE, created_by TEXT NOT NULL DEFAULT '',
  created INTEGER NOT NULL, expires INTEGER NOT NULL, used_by TEXT NOT NULL DEFAULT '', used_at INTEGER NOT NULL DEFAULT 0);`,
}

// SchemaVersion is the schema this build writes.
var SchemaVersion = len(migrations)

func migrate(db *sql.DB) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v == 0 { // databases made before versioning: find where they stand
		var n int
		db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='audit'`).Scan(&n)
		if n > 0 {
			v = 1
			var c int
			db.QueryRow(`SELECT count(*) FROM pragma_table_info('audit') WHERE name='out_bytes'`).Scan(&c)
			if c > 0 {
				v = 2
			}
			if _, err := db.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, v)); err != nil {
				return err
			}
		}
	}
	if v > len(migrations) {
		return fmt.Errorf("database schema %d is newer than this sparekey (knows up to %d); run a newer release or restore a backup", v, len(migrations))
	}
	for i := v; i < len(migrations); i++ {
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(migrations[i]); err != nil {
			tx.Rollback()
			return fmt.Errorf("schema %d: %w", i+1, err)
		}
		if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version=%d`, i+1)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) GetMeta(k string) (string, error) {
	var v string
	err := s.DB.QueryRow(`SELECT v FROM meta WHERE k=?`, k).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return v, err
}
func (s *Store) SetMeta(k, v string) error {
	_, err := s.DB.Exec(`INSERT INTO meta(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, k, v)
	return err
}

// ---- services ----

type Op struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Summary string `json:"summary,omitempty"`
	Params  string `json:"params,omitempty"` // compact "name(in,req)" list
}

type Service struct {
	ID              string   `json:"id"`
	OwnerID         string   `json:"-"`
	Name            string   `json:"name"`
	Description     string   `json:"description"`
	BaseURL         string   `json:"base_url"`
	AuthType        string   `json:"auth_type"`   // bearer | header | query | basic | oauth2 | none
	AuthName        string   `json:"auth_name"`   // header or query param name
	AuthPrefix      string   `json:"auth_prefix"` // e.g. "token " for header type
	CaseInsensitive bool     `json:"case_insensitive"`
	AllowPrivate    bool     `json:"allow_private"`
	AllowHTTP       bool     `json:"allow_http"`
	CAPEM           string   `json:"ca_pem"`
	ExtraHeaders    []string `json:"extra_headers"`
	DefaultHeaders  []string `json:"default_headers"` // "Name: value", sent when the agent sends none
	FileURLs        bool     `json:"file_urls"`       // agents may send files sparekey fetched from URLs
	FileTypes       string   `json:"file_types"`      // accepted file types, comma separated ("" = any)
	TokenURL        string   `json:"token_url"`       // oauth2: client credentials token endpoint
	TokenScope      string   `json:"token_scope"`     // oauth2: space separated scopes ("" = none sent)
	TokenAuth       string   `json:"token_auth"`      // oauth2: basic (default) | body
	Login           *Login   `json:"login,omitempty"` // session: how to log in and send the session
	Ops             []Op     `json:"-"`
	OpsCount        int      `json:"ops_count"`
	MaxRespKB       int      `json:"max_resp_kb"`
	TimeoutS        int      `json:"timeout_s"`
	Pending         int      `json:"pending,omitempty"` // suggestions waiting for review (list view only)
	Secrets         []string `json:"secrets_set"`       // names of fields that hold a value; never the value
	CredExpires     int64    `json:"cred_expires"`      // unix ms when the credential stops being used; 0 = never
	Off             int64    `json:"off"`               // unix ms when the user switched it off; 0 = on
}

const svcCols = `id,owner_id,name,description,base_url,auth_type,auth_name,auth_prefix,case_insensitive,allow_private,allow_http,ca_pem,extra_headers,ops,max_resp_kb,timeout_s,file_urls,file_types,token_url,token_scope,token_auth,login,default_headers,cred_expires,off`

func scanSvc(sc interface{ Scan(...any) error }) (*Service, error) {
	v := &Service{}
	var eh, ops, login, dh string
	if err := sc.Scan(&v.ID, &v.OwnerID, &v.Name, &v.Description, &v.BaseURL, &v.AuthType, &v.AuthName, &v.AuthPrefix,
		&v.CaseInsensitive, &v.AllowPrivate, &v.AllowHTTP, &v.CAPEM, &eh, &ops, &v.MaxRespKB, &v.TimeoutS, &v.FileURLs, &v.FileTypes, &v.TokenURL, &v.TokenScope, &v.TokenAuth, &login, &dh, &v.CredExpires, &v.Off); err != nil {
		return nil, err
	}
	if login != "" {
		v.Login = &Login{}
		json.Unmarshal([]byte(login), v.Login)
	}
	json.Unmarshal([]byte(eh), &v.ExtraHeaders)
	json.Unmarshal([]byte(dh), &v.DefaultHeaders)
	json.Unmarshal([]byte(ops), &v.Ops)
	v.OpsCount = len(v.Ops)
	return v, nil
}

func (s *Store) Services(owner string) ([]*Service, error) {
	rows, err := s.DB.Query(`SELECT `+svcCols+` FROM services WHERE owner_id=? ORDER BY name`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Service
	for rows.Next() {
		v, err := scanSvc(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	for _, v := range out {
		v.Secrets, _ = s.secretFields(v.ID)
	}
	return out, rows.Err()
}

func (s *Store) Service(owner, idOrName string) (*Service, error) {
	v, err := scanSvc(s.DB.QueryRow(`SELECT `+svcCols+` FROM services WHERE owner_id=? AND (id=? OR name=?)`, owner, idOrName, idOrName))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil {
		v.Secrets, _ = s.secretFields(v.ID)
	}
	return v, err
}

// ErrOriginLocked: a saved service's scheme, host and port never change.
var ErrOriginLocked = errors.New("the base URL's scheme, host and port can't change after the service is created; only the path can. A new address needs a new service")

// Origin is scheme://host[:port] in lower case, without a default port, so
// https://API.example.com:443/v1 and https://api.example.com/v2 match.
func Origin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimSpace(raw))
	}
	scheme, host, port := strings.ToLower(u.Scheme), strings.ToLower(u.Hostname()), u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host
}

func (s *Store) SaveService(v *Service) error {
	eh, _ := json.Marshal(nonNil(v.ExtraHeaders))
	dh, _ := json.Marshal(nonNil(v.DefaultHeaders))
	ops, _ := json.Marshal(v.Ops)
	login := ""
	if v.Login != nil {
		b, _ := json.Marshal(v.Login)
		login = string(b)
	}
	if v.ID == "" {
		v.ID = NewID()
		_, err := s.DB.Exec(`INSERT INTO services(`+svcCols+`,created,updated) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			v.ID, v.OwnerID, v.Name, v.Description, v.BaseURL, v.AuthType, v.AuthName, v.AuthPrefix, v.CaseInsensitive,
			v.AllowPrivate, v.AllowHTTP, v.CAPEM, string(eh), string(ops), v.MaxRespKB, v.TimeoutS, v.FileURLs, v.FileTypes, v.TokenURL, v.TokenScope, v.TokenAuth, login, string(dh), max(v.CredExpires, 0), 0, now(), now())
		return err
	}
	// The origin is fixed at creation, so nobody (a typo, a stolen session)
	// can point a stored credential at another server. Checked here so
	// every caller gets it.
	var oldBase string
	if err := s.DB.QueryRow(`SELECT base_url FROM services WHERE id=? AND owner_id=?`, v.ID, v.OwnerID).Scan(&oldBase); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("no such service")
		}
		return err
	}
	if Origin(oldBase) != Origin(v.BaseURL) {
		return ErrOriginLocked
	}
	// The credential's expiry changes only through SetCredExpires, the
	// switch only through SetServiceOff.
	_, err := s.DB.Exec(`UPDATE services SET name=?,description=?,base_url=?,auth_type=?,auth_name=?,auth_prefix=?,case_insensitive=?,
		allow_private=?,allow_http=?,ca_pem=?,extra_headers=?,ops=?,max_resp_kb=?,timeout_s=?,file_urls=?,file_types=?,token_url=?,token_scope=?,token_auth=?,login=?,default_headers=?,updated=? WHERE id=? AND owner_id=?`,
		v.Name, v.Description, v.BaseURL, v.AuthType, v.AuthName, v.AuthPrefix, v.CaseInsensitive, v.AllowPrivate, v.AllowHTTP,
		v.CAPEM, string(eh), string(ops), v.MaxRespKB, v.TimeoutS, v.FileURLs, v.FileTypes, v.TokenURL, v.TokenScope, v.TokenAuth, login, string(dh), now(), v.ID, v.OwnerID)
	return err
}

// Login describes a session login: sparekey sends the login request with
// the stored username and password, takes the session token from the
// answer and sends it on later calls. No field holds a secret.
type Login struct {
	Method      string   `json:"method"`                  // POST (default) or GET
	Path        string   `json:"path"`                    // below the base URL; agents can never call it
	Query       string   `json:"query,omitempty"`         // query template, e.g. account={{username}}&passwd={{password}}
	Body        string   `json:"body,omitempty"`          // body template with {{username}} and {{password}}
	BodyType    string   `json:"body_type,omitempty"`     // json (default) | form
	Headers     []string `json:"headers,omitempty"`       // "Name: value" lines sent with the login only
	TokenFrom   string   `json:"token_from"`              // json | cookie | header
	TokenKey    string   `json:"token_key"`               // JSON path (a.b.0.c), cookie name or header name
	SendAs      string   `json:"send_as"`                 // header | cookie | query
	SendName    string   `json:"send_name"`               // header, cookie or query parameter name
	SendValue   string   `json:"send_value,omitempty"`    // header value template, default {{token}}
	RenewOn     []int    `json:"renew_on,omitempty"`      // statuses that mean the session ended; default 401
	RenewAfterS int      `json:"renew_after_s,omitempty"` // log in again after this long; 0 = only on renew_on
}

func nonNil(a []string) []string {
	if a == nil {
		return []string{}
	}
	return a
}

// SetServiceOff switches a service off (no agent call goes through) or
// back on. Switching off an already-off service keeps when it went off.
func (s *Store) SetServiceOff(owner, id string, off bool) error {
	if off {
		return one(s.DB.Exec(`UPDATE services SET off=CASE WHEN off=0 THEN ? ELSE off END WHERE id=? AND owner_id=?`, now(), id, owner))("no such service")
	}
	return one(s.DB.Exec(`UPDATE services SET off=0 WHERE id=? AND owner_id=?`, id, owner))("no such service")
}

// SetCredExpires sets when a service's credential stops being used (unix
// ms; 0 = never).
func (s *Store) SetCredExpires(owner, id string, at int64) error {
	return one(s.DB.Exec(`UPDATE services SET cred_expires=? WHERE id=? AND owner_id=?`, max(at, 0), id, owner))("no such service")
}

// one turns an update into an error when it changed no row.
func one(r sql.Result, err error) func(string) error {
	return func(missing string) error {
		if err != nil {
			return err
		}
		if n, _ := r.RowsAffected(); n == 0 {
			return errors.New(missing)
		}
		return nil
	}
}

func (s *Store) DeleteService(owner, id string) error {
	_, err := s.DB.Exec(`DELETE FROM services WHERE id=? AND owner_id=?`, id, owner)
	return err
}

// ---- credentials (values are ciphertext; sealing happens in the caller) ----

func (s *Store) secretFields(svc string) ([]string, error) {
	rows, err := s.DB.Query(`SELECT field FROM credentials WHERE service_id=? ORDER BY field`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var f string
		rows.Scan(&f)
		out = append(out, f)
	}
	return out, nil
}

// CredentialRowID returns the stable row id for (service, field), creating one if needed.
func (s *Store) CredentialRowID(svc, field string) (string, bool, error) {
	var id string
	err := s.DB.QueryRow(`SELECT id FROM credentials WHERE service_id=? AND field=?`, svc, field).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return NewID(), false, nil
	}
	return id, true, err
}

func (s *Store) PutCredential(owner, svc, id, field, ct string) error {
	_, err := s.DB.Exec(`INSERT INTO credentials(id,owner_id,service_id,field,value_ct,updated) VALUES(?,?,?,?,?,?)
		ON CONFLICT(service_id,field) DO UPDATE SET value_ct=excluded.value_ct, updated=excluded.updated`, id, owner, svc, field, ct, now())
	return err
}

type Cred struct{ ID, Field, CT string }

func (s *Store) Credentials(svc string) ([]Cred, error) {
	rows, err := s.DB.Query(`SELECT id,field,value_ct FROM credentials WHERE service_id=?`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Cred
	for rows.Next() {
		var c Cred
		rows.Scan(&c.ID, &c.Field, &c.CT)
		out = append(out, c)
	}
	return out, nil
}

// ---- rules ----

func (s *Store) Rules(svc string) ([]rules.Rule, error) {
	rows, err := s.DB.Query(`SELECT id,method,pattern,effect,purpose,purpose_by FROM rules WHERE service_id=? AND agent_key_id IS NULL ORDER BY pattern,method`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rules.Rule{}
	for rows.Next() {
		var r rules.Rule
		rows.Scan(&r.ID, &r.Method, &r.Pattern, &r.Effect, &r.Purpose, &r.PurposeBy)
		out = append(out, r)
	}
	return out, nil
}

// ReplaceRules swaps the whole rule set for a service atomically.
func (s *Store) ReplaceRules(ctx context.Context, svc string, rs []rules.Rule) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM rules WHERE service_id=? AND agent_key_id IS NULL`, svc); err != nil {
		return err
	}
	for _, r := range rs {
		if _, err := tx.Exec(`INSERT INTO rules(id,service_id,method,pattern,effect,purpose,purpose_by) VALUES(?,?,?,?,?,?,?)`, NewID(), svc, r.Method, r.Pattern, r.Effect, r.Purpose, r.PurposeBy); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---- agent keys ----

type AgentKey struct {
	ID       string `json:"id"`
	OwnerID  string `json:"-"`
	Name     string `json:"name"`
	Hash     string `json:"-"`
	Created  int64  `json:"created"`
	LastUsed *int64 `json:"last_used"`
	Revoked  bool   `json:"revoked"`
	// AllServices is true unless the key is limited to Services.
	AllServices bool     `json:"all_services"`
	Services    []string `json:"services"`
	ReadOnly    bool     `json:"read_only"`
	Expires     int64    `json:"expires"` // unix ms; 0 = never
}

// Expired reports whether an expiry (unix ms, 0 = never) has passed.
func Expired(at int64) bool { return at > 0 && now() >= at }

func (s *Store) AddAgentKey(k *AgentKey) error {
	_, err := s.DB.Exec(`INSERT INTO agent_keys(id,owner_id,name,hash,created,expires) VALUES(?,?,?,?,?,?)`, k.ID, k.OwnerID, k.Name, k.Hash, now(), max(k.Expires, 0))
	return err
}

// SetKeyExpires sets when an agent key stops working (unix ms; 0 = never).
func (s *Store) SetKeyExpires(owner, id string, at int64) error {
	return one(s.DB.Exec(`UPDATE agent_keys SET expires=? WHERE id=? AND owner_id=? AND revoked=0`, max(at, 0), id, owner))("no such key")
}
func (s *Store) AgentKey(id string) (*AgentKey, error) {
	k := &AgentKey{}
	err := s.DB.QueryRow(`SELECT id,owner_id,name,hash,created,last_used,revoked,read_only,expires FROM agent_keys WHERE id=?`, id).
		Scan(&k.ID, &k.OwnerID, &k.Name, &k.Hash, &k.Created, &k.LastUsed, &k.Revoked, &k.ReadOnly, &k.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return k, err
}

// TouchAgentKey records use at most once a minute per key, so busy agents
// don't turn every call into a database write.
func (s *Store) TouchAgentKey(id string) {
	t := now()
	s.DB.Exec(`UPDATE agent_keys SET last_used=? WHERE id=? AND (last_used IS NULL OR last_used < ?)`, t, id, t-60_000)
}
func (s *Store) AgentKeys(owner string) ([]AgentKey, error) {
	rows, err := s.DB.Query(`SELECT id,name,created,last_used,revoked,all_services,read_only,expires FROM agent_keys WHERE owner_id=? ORDER BY created DESC`, owner)
	if err != nil {
		return nil, err
	}
	out := []AgentKey{}
	for rows.Next() {
		var k AgentKey
		rows.Scan(&k.ID, &k.Name, &k.Created, &k.LastUsed, &k.Revoked, &k.AllServices, &k.ReadOnly, &k.Expires)
		out = append(out, k)
	}
	rows.Close()
	for i := range out {
		out[i].Services, _ = s.keyServices(out[i].ID)
	}
	return out, nil
}
func (s *Store) RevokeAgentKey(owner, id string) error {
	_, err := s.DB.Exec(`UPDATE agent_keys SET revoked=1 WHERE id=? AND owner_id=?`, id, owner)
	return err
}

// ---- audit and discovered paths ----

type Audit struct {
	ID         string `json:"id"`
	TS         int64  `json:"ts"`
	OwnerID    string `json:"-"`
	Agent      string `json:"agent"`
	AgentID    string `json:"agent_id"` // the key's id, or "oauth-" + the grant's; '' for the admin and older rows
	Service    string `json:"service"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	Query      string `json:"query"`
	Decision   string `json:"decision"` // allow | deny | error
	Rule       string `json:"rule"`
	Status     int    `json:"status"`
	DurationMS int64  `json:"duration_ms"`
	RespBytes  int    `json:"resp_bytes"`
	Error      string `json:"error"`
}

func (s *Store) AddAudit(a *Audit) error {
	a.ID, a.TS = NewID(), now()
	_, err := s.DB.Exec(`INSERT INTO audit(id,ts,owner_id,agent,agent_id,service,method,path,query,decision,rule,status,duration_ms,resp_bytes,error)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, a.ID, a.TS, a.OwnerID, a.Agent, a.AgentID, a.Service, a.Method, a.Path, a.Query, a.Decision, a.Rule,
		a.Status, a.DurationMS, a.RespBytes, a.Error)
	return err
}

// AddAuditOut adds n to the bytes the agent was sent for an audited call
// (the first result and any later reads of its handle).
func (s *Store) AddAuditOut(id string, n int) {
	if id != "" && n > 0 {
		s.DB.Exec(`UPDATE audit SET out_bytes=out_bytes+? WHERE id=?`, n, id)
	}
}

// PruneAudit deletes audit entries older than age.
func (s *Store) PruneAudit(age time.Duration) (int64, error) {
	r, err := s.DB.Exec(`DELETE FROM audit WHERE ts < ?`, now()-age.Milliseconds())
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

func (s *Store) AuditList(owner, service, decision string, limit int) ([]Audit, error) {
	q := `SELECT id,ts,agent,agent_id,service,method,path,query,decision,rule,status,duration_ms,resp_bytes,error FROM audit WHERE owner_id=?`
	args := []any{owner}
	if service != "" {
		q += ` AND service=?`
		args = append(args, service)
	}
	if decision != "" {
		q += ` AND decision=?`
		args = append(args, decision)
	}
	q += ` ORDER BY ts DESC, id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Audit{}
	for rows.Next() {
		var a Audit
		rows.Scan(&a.ID, &a.TS, &a.Agent, &a.AgentID, &a.Service, &a.Method, &a.Path, &a.Query, &a.Decision, &a.Rule, &a.Status, &a.DurationMS, &a.RespBytes, &a.Error)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	// Show each key's and app's current name, so a rename reaches old rows.
	names := s.AgentNames(owner)
	for i := range out {
		if n, ok := names[out[i].AgentID]; ok {
			out[i].Agent = n
		}
	}
	return out, nil
}

// AgentNames maps each of owner's agent ids (a key's id, or "oauth-" + a
// grant's) to the name calls show for it now, revoked ones included.
func (s *Store) AgentNames(owner string) map[string]string {
	out := map[string]string{}
	if rows, err := s.DB.Query(`SELECT id,name FROM agent_keys WHERE owner_id=?`, owner); err == nil {
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				out[id] = AgentLabel(name, id)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.Query(`SELECT g.id,g.name,c.name FROM oauth_grants g JOIN oauth_clients c ON c.id=g.client_id WHERE g.user_id=?`, owner); err == nil {
		for rows.Next() {
			var id, name, client string
			if rows.Scan(&id, &name, &client) == nil {
				aid := GrantAgentID(id)
				out[aid] = AgentLabel(cmp.Or(name, client), aid)
			}
		}
		rows.Close()
	}
	return out
}

// GrantAgentID is the agent id calls through a connected app carry.
func GrantAgentID(grant string) string { return "oauth-" + strings.ToLower(grant) }

// AgentLabel is how calls name a key or app: its name and the end of its id,
// since names need not be unique.
func AgentLabel(name, id string) string {
	if len(id) > 6 {
		return name + " #" + id[len(id)-6:]
	}
	return name
}

// RenameKey renames one of owner's agent keys.
func (s *Store) RenameKey(owner, id, name string) error {
	return one(s.DB.Exec(`UPDATE agent_keys SET name=? WHERE id=? AND owner_id=? AND revoked=0`, name, id, owner))("no such key")
}

const maxDiscovered = 500

// Discover records a denied canonical path so the UI can offer to allow it.
func (s *Store) Discover(svc, method, path string) {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM discovered WHERE service_id=?`, svc).Scan(&n)
	if n >= maxDiscovered {
		s.DB.Exec(`UPDATE discovered SET hits=hits+1,last_seen=? WHERE service_id=? AND method=? AND path=?`, now(), svc, method, path)
		return
	}
	s.DB.Exec(`INSERT INTO discovered(service_id,method,path,hits,last_seen) VALUES(?,?,?,1,?)
		ON CONFLICT(service_id,method,path) DO UPDATE SET hits=hits+1,last_seen=excluded.last_seen`, svc, method, path, now())
}

type Discovered struct {
	Method   string `json:"method"`
	Path     string `json:"path"`
	Hits     int    `json:"hits"`
	LastSeen int64  `json:"last_seen"`
}

func (s *Store) DiscoveredList(svc string) ([]Discovered, error) {
	rows, err := s.DB.Query(`SELECT method,path,hits,last_seen FROM discovered WHERE service_id=? ORDER BY path`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Discovered{}
	for rows.Next() {
		var d Discovered
		rows.Scan(&d.Method, &d.Path, &d.Hits, &d.LastSeen)
		// Rows from before wildcards were refused in paths could hold one;
		// never offer those as cells to allow.
		if strings.ContainsAny(d.Path, "*{}") {
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

func (s *Store) ClearDiscovered(svc string) error {
	_, err := s.DB.Exec(`DELETE FROM discovered WHERE service_id=?`, svc)
	return err
}

// ---- agent-suggested paths ----
// Suggestions are inert: they never create rules. Only the admin UI turns one into a rule.

const MaxSuggested = 100

type Suggested struct {
	Method  string `json:"method"`
	Path    string `json:"path"`
	Note    string `json:"note"`
	Purpose string `json:"purpose,omitempty"` // what the agent says it needs it for
	Agent   string `json:"agent"`
	KeyID   string `json:"key_id,omitempty"` // the agent key that proposed it
	Created int64  `json:"created"`
}

// AddSuggested inserts new suggestions, keeping existing ones as they are
// (an agent cannot rewrite the note on a suggestion already waiting for review).
// It returns how many were added and whether the per-service cap stopped it.
func (s *Store) AddSuggested(svc, agent, keyID string, in []Suggested) (added int, full bool, err error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM suggested WHERE service_id=?`, svc).Scan(&n); err != nil {
		return 0, false, err
	}
	for _, x := range in {
		if n >= MaxSuggested {
			full = true
			break
		}
		r, err := tx.Exec(`INSERT INTO suggested(service_id,method,path,note,purpose,agent,key_id,created) VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(service_id,method,path) DO NOTHING`, svc, x.Method, x.Path, x.Note, x.Purpose, agent, keyID, now())
		if err != nil {
			return 0, false, err
		}
		if c, _ := r.RowsAffected(); c > 0 {
			added++
			n++
		}
	}
	return added, full, tx.Commit()
}

func (s *Store) SuggestedList(svc string) ([]Suggested, error) {
	rows, err := s.DB.Query(`SELECT method,path,note,purpose,agent,key_id,created FROM suggested WHERE service_id=? ORDER BY path, method`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suggested{}
	for rows.Next() {
		var x Suggested
		rows.Scan(&x.Method, &x.Path, &x.Note, &x.Purpose, &x.Agent, &x.KeyID, &x.Created)
		out = append(out, x)
	}
	return out, nil
}

// ---- agent-suggested services ----
// Like suggested paths, these are inert: the user creates the service, with
// the base URL and credentials they choose, in the admin UI.

const MaxSuggestedServices = 20

type SuggestedService struct {
	ID          string             `json:"id"`
	OwnerID     string             `json:"-"`
	Name        string             `json:"name"`
	Description string             `json:"description,omitempty"`
	BaseURL     string             `json:"base_url"`
	AuthType    string             `json:"auth_type,omitempty"`
	DocsURL     string             `json:"docs_url,omitempty"`
	Note        string             `json:"note,omitempty"`
	Purpose     string             `json:"purpose,omitempty"` // what the agent says it needs the API for
	Paths       []Suggested        `json:"paths"`
	Agent       string             `json:"agent"`
	KeyID       string             `json:"key_id,omitempty"`
	Created     int64              `json:"created"`
	Declined    int64              `json:"declined,omitempty"`
	Settings    *SuggestedSettings `json:"settings,omitempty"`
}

// SuggestedSettings are the non-secret settings an agent proposes with a
// service, so the user's review form arrives filled in. No field holds a
// secret; the user types those.
type SuggestedSettings struct {
	AuthName       string   `json:"auth_name,omitempty"`
	AuthPrefix     string   `json:"auth_prefix,omitempty"`
	TokenURL       string   `json:"token_url,omitempty"`
	TokenScope     string   `json:"token_scope,omitempty"`
	TokenAuth      string   `json:"token_auth,omitempty"`
	DefaultHeaders []string `json:"default_headers,omitempty"`
	SpecURL        string   `json:"spec_url,omitempty"`
	Login          *Login   `json:"login,omitempty"`
	// KeyHelp and KeyURL: where the user gets the credential, as the agent
	// says. Shown next to the credential box; unverified.
	KeyHelp string `json:"key_help,omitempty"`
	KeyURL  string `json:"key_url,omitempty"`
	// TokenURLForeign: the token URL is on another host than the base URL.
	// The client secret goes there, so the UI makes the user confirm it.
	TokenURLForeign bool `json:"token_url_foreign,omitempty"`
}

// AddSuggestedService records a proposed service. It reports "added",
// "pending" (already waiting, left as it was), "declined" (the user said no
// within DeclinedFor) or "full".
func (s *Store) AddSuggestedService(x *SuggestedService) (string, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	t := now()
	tx.Exec(`DELETE FROM suggested_services WHERE declined > 0 AND declined < ?`, t-DeclinedFor)
	var declined int64
	var id string
	switch err := tx.QueryRow(`SELECT id, declined FROM suggested_services WHERE owner_id=? AND name=?`, x.OwnerID, x.Name).Scan(&id, &declined); {
	case err == nil && declined > 0:
		return "declined", nil
	case err == nil:
		x.ID = id
		return "pending", nil
	case !errors.Is(err, sql.ErrNoRows):
		return "", err
	}
	var n int
	if err := tx.QueryRow(`SELECT count(*) FROM suggested_services WHERE owner_id=? AND declined=0`, x.OwnerID).Scan(&n); err != nil {
		return "", err
	}
	if n >= MaxSuggestedServices {
		return "full", nil
	}
	x.ID, x.Created = NewID(), t
	paths, _ := json.Marshal(x.Paths)
	settings := ""
	if x.Settings != nil {
		b, _ := json.Marshal(x.Settings)
		settings = string(b)
	}
	if _, err := tx.Exec(`INSERT INTO suggested_services(id,owner_id,name,description,base_url,auth_type,docs_url,note,purpose,paths,agent,key_id,created,settings)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, x.ID, x.OwnerID, x.Name, x.Description, x.BaseURL, x.AuthType, x.DocsURL, x.Note, x.Purpose, string(paths), x.Agent, x.KeyID, t, settings); err != nil {
		return "", err
	}
	return "added", tx.Commit()
}

const ssCols = `id,owner_id,name,description,base_url,auth_type,docs_url,note,purpose,paths,agent,key_id,created,declined,settings`

func scanSS(sc interface{ Scan(...any) error }) (*SuggestedService, error) {
	var x SuggestedService
	var paths, settings string
	if err := sc.Scan(&x.ID, &x.OwnerID, &x.Name, &x.Description, &x.BaseURL, &x.AuthType, &x.DocsURL, &x.Note, &x.Purpose, &paths, &x.Agent, &x.KeyID, &x.Created, &x.Declined, &settings); err != nil {
		return nil, err
	}
	if settings != "" {
		x.Settings = &SuggestedSettings{}
		json.Unmarshal([]byte(settings), x.Settings)
	}
	json.Unmarshal([]byte(paths), &x.Paths)
	if x.Paths == nil {
		x.Paths = []Suggested{}
	}
	return &x, nil
}

// SuggestedServices lists an owner's proposed services waiting for review.
func (s *Store) SuggestedServices(owner string) ([]*SuggestedService, error) {
	rows, err := s.DB.Query(`SELECT `+ssCols+` FROM suggested_services WHERE owner_id=? AND declined=0 ORDER BY created`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SuggestedService{}
	for rows.Next() {
		x, err := scanSS(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// SuggestedServiceByID returns one of owner's proposals, nil if none.
func (s *Store) SuggestedServiceByID(owner, id string) (*SuggestedService, error) {
	x, err := scanSS(s.DB.QueryRow(`SELECT `+ssCols+` FROM suggested_services WHERE owner_id=? AND id=?`, owner, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return x, err
}

// SuggestedServiceStatus says whether owner's proposal named name is
// waiting ("pending"), was declined recently ("declined"), or neither (""),
// with the proposal's id.
func (s *Store) SuggestedServiceStatus(owner, name string) (string, string) {
	var id string
	var d int64
	if s.DB.QueryRow(`SELECT id, declined FROM suggested_services WHERE owner_id=? AND name=?`, owner, name).Scan(&id, &d) != nil {
		return "", ""
	}
	if d == 0 {
		return "pending", id
	}
	if d >= now()-DeclinedFor {
		return "declined", id
	}
	return "", ""
}

// DeclineSuggestedService keeps the name for DeclinedFor so the agent is told.
func (s *Store) DeclineSuggestedService(owner, id string) error {
	_, err := s.DB.Exec(`UPDATE suggested_services SET declined=? WHERE owner_id=? AND id=?`, now(), owner, id)
	return err
}

// DeclinedServices lists an owner's proposals declined within DeclinedFor.
func (s *Store) DeclinedServices(owner string) ([]*SuggestedService, error) {
	rows, err := s.DB.Query(`SELECT `+ssCols+` FROM suggested_services WHERE owner_id=? AND declined >= ? ORDER BY declined DESC`, owner, now()-DeclinedFor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SuggestedService{}
	for rows.Next() {
		x, err := scanSS(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// RestoreSuggestedService puts a declined proposal back up for review.
func (s *Store) RestoreSuggestedService(owner, id string) error {
	_, err := s.DB.Exec(`UPDATE suggested_services SET declined=0 WHERE owner_id=? AND id=? AND declined > 0`, owner, id)
	return err
}

// DeleteSuggestedService drops a proposal (the user created the service).
func (s *Store) DeleteSuggestedService(owner, id string) error {
	_, err := s.DB.Exec(`DELETE FROM suggested_services WHERE owner_id=? AND id=?`, owner, id)
	return err
}

// DeclinedFor is how long a dismissed suggestion is reported back to agents
// and refused if suggested again.
const DeclinedFor = 7 * 24 * 3600 * 1000 // ms, like now()

// Decline records dismissed suggestions so agents stop waiting for them.
func (s *Store) Decline(svc string, items []Suggested) error {
	if items == nil {
		var err error
		if items, err = s.SuggestedList(svc); err != nil {
			return err
		}
	}
	t := now()
	s.DB.Exec(`DELETE FROM declined WHERE at < ?`, t-DeclinedFor)
	for _, x := range items {
		if _, err := s.DB.Exec(`INSERT INTO declined(service_id,method,path,at) VALUES(?,?,?,?)
			ON CONFLICT(service_id,method,path) DO UPDATE SET at=excluded.at`, svc, x.Method, x.Path, t); err != nil {
			return err
		}
	}
	return nil
}

// Undecline forgets a decline (the user allowed the path after all).
func (s *Store) Undecline(svc, method, path string) {
	s.DB.Exec(`DELETE FROM declined WHERE service_id=? AND method=? AND path=?`, svc, method, path)
}

// DeclinedList returns recent declines, newest first.
func (s *Store) DeclinedList(svc string) ([]Suggested, error) {
	rows, err := s.DB.Query(`SELECT method,path,at FROM declined WHERE service_id=? AND at >= ? ORDER BY at DESC, path`, svc, now()-DeclinedFor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Suggested{}
	for rows.Next() {
		var x Suggested
		rows.Scan(&x.Method, &x.Path, &x.Created)
		out = append(out, x)
	}
	return out, nil
}

// RemoveSuggested deletes the given (method, path) pairs, or all suggestions when items is nil.
func (s *Store) RemoveSuggested(svc string, items []Suggested) error {
	if items == nil {
		_, err := s.DB.Exec(`DELETE FROM suggested WHERE service_id=?`, svc)
		return err
	}
	for _, x := range items {
		if _, err := s.DB.Exec(`DELETE FROM suggested WHERE service_id=? AND method=? AND path=?`, svc, x.Method, x.Path); err != nil {
			return err
		}
	}
	return nil
}

// ---- usage (from the audit log) ----

type UsageBucket struct {
	T     int64 `json:"t"`
	Allow int   `json:"allow"`
	Deny  int   `json:"deny"`
	Error int   `json:"error"`
}

// UsageLast is the latest connection test or upstream call for a service.
type UsageLast struct {
	Kind   string `json:"kind"` // probe | allow | error
	Status int    `json:"status"`
	MS     int64  `json:"ms"`
	TS     int64  `json:"ts"`
	Error  string `json:"error,omitempty"`
}

type UsageService struct {
	Calls  int        `json:"calls"`
	Denied int        `json:"denied"`
	Last   *UsageLast `json:"last,omitempty"`
}

type Usage struct {
	From     int64                    `json:"from"`
	To       int64                    `json:"to"`
	Bucket   int64                    `json:"bucket_ms"`
	Buckets  []UsageBucket            `json:"buckets"`
	Allow    int                      `json:"allow"`
	Deny     int                      `json:"deny"`
	Error    int                      `json:"error"`
	RawBytes int64                    `json:"raw_bytes"` // upstream bodies of calls whose output size is known
	OutBytes int64                    `json:"out_bytes"` // what the agent was sent for those calls
	Services map[string]*UsageService `json:"services"`
	Agents   map[string][]string      `json:"agents"` // agent key name -> services it called
}

// Usage sums the audit log into n buckets of size bucket ending at to.
func (s *Store) Usage(owner string, to, bucket int64, n int) (*Usage, error) {
	from := to - bucket*int64(n)
	u := &Usage{From: from, To: to, Bucket: bucket, Buckets: make([]UsageBucket, n), Services: map[string]*UsageService{}, Agents: map[string][]string{}}
	for i := range u.Buckets {
		u.Buckets[i].T = from + bucket*int64(i)
	}
	svc := func(name string) *UsageService {
		if u.Services[name] == nil {
			u.Services[name] = &UsageService{}
		}
		return u.Services[name]
	}
	rows, err := s.DB.Query(`SELECT (ts-?)/? AS b, decision, COUNT(*) FROM audit
		WHERE owner_id=? AND ts>=? AND ts<? AND decision IN ('allow','deny','error') GROUP BY b, decision`, from, bucket, owner, from, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b int64
		var d string
		var c int
		if rows.Scan(&b, &d, &c) != nil || b < 0 || b >= int64(n) {
			continue
		}
		switch d {
		case "allow":
			u.Buckets[b].Allow += c
			u.Allow += c
		case "deny":
			u.Buckets[b].Deny += c
			u.Deny += c
		default:
			u.Buckets[b].Error += c
			u.Error += c
		}
	}
	rows.Close()
	if err := s.DB.QueryRow(`SELECT COALESCE(SUM(resp_bytes),0), COALESCE(SUM(out_bytes),0) FROM audit
		WHERE owner_id=? AND ts>=? AND ts<? AND decision='allow' AND out_bytes>0`, owner, from, to).Scan(&u.RawBytes, &u.OutBytes); err != nil {
		return nil, err
	}
	rows, err = s.DB.Query(`SELECT agent, service, decision, COUNT(*) FROM audit
		WHERE owner_id=? AND ts>=? AND ts<? AND decision IN ('allow','deny','error') GROUP BY agent, service, decision`, owner, from, to)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for rows.Next() {
		var a, sv, d string
		var c int
		if rows.Scan(&a, &sv, &d, &c) != nil {
			continue
		}
		x := svc(sv)
		x.Calls += c
		if d == "deny" {
			x.Denied += c
		}
		if !seen[a+"\x00"+sv] {
			seen[a+"\x00"+sv] = true
			u.Agents[a] = append(u.Agents[a], sv)
		}
	}
	rows.Close()
	// SQLite returns the other columns from the row that holds MAX(ts).
	rows, err = s.DB.Query(`SELECT service, MAX(ts), decision, status, duration_ms, error FROM audit
		WHERE owner_id=? AND decision IN ('probe','allow','error') GROUP BY service`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var sv string
		l := &UsageLast{}
		if rows.Scan(&sv, &l.TS, &l.Kind, &l.Status, &l.MS, &l.Error) == nil {
			svc(sv).Last = l
		}
	}
	return u, nil
}
