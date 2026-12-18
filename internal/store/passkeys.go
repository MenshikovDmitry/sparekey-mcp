package store

import (
	"database/sql"
	"errors"
)

// Passkeys: WebAuthn credentials a user adds so that approving a call or
// widening access needs their device, not just a signed-in browser.

type Passkey struct {
	ID        string `json:"id"`
	OwnerID   string `json:"-"`
	CredID    string `json:"cred_id"` // base64url credential id
	PublicKey []byte `json:"-"`       // SPKI DER
	Alg       int    `json:"alg"`     // COSE algorithm
	SignCount uint32 `json:"-"`
	Name      string `json:"name"`
	Created   int64  `json:"created"`
	LastUsed  int64  `json:"last_used"`
}

// MaxPasskeys caps passkeys per user.
const MaxPasskeys = 10

var ErrTooManyPasskeys = errors.New("too many passkeys; remove one first")

func (s *Store) AddPasskey(p *Passkey) error {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM passkeys WHERE owner_id=?`, p.OwnerID).Scan(&n)
	if n >= MaxPasskeys {
		return ErrTooManyPasskeys
	}
	if p.ID == "" {
		p.ID = NewID()
	}
	p.Created = now()
	_, err := s.DB.Exec(`INSERT INTO passkeys(id,owner_id,cred_id,public_key,alg,sign_count,name,created) VALUES(?,?,?,?,?,?,?,?)`,
		p.ID, p.OwnerID, p.CredID, p.PublicKey, p.Alg, p.SignCount, p.Name, p.Created)
	return err
}

func scanPasskeys(rows *sql.Rows, err error) ([]Passkey, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		var p Passkey
		if err := rows.Scan(&p.ID, &p.OwnerID, &p.CredID, &p.PublicKey, &p.Alg, &p.SignCount, &p.Name, &p.Created, &p.LastUsed); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

const passkeyCols = `id,owner_id,cred_id,public_key,alg,sign_count,name,created,last_used`

// Passkeys lists a user's passkeys, oldest first.
func (s *Store) Passkeys(owner string) ([]Passkey, error) {
	return scanPasskeys(s.DB.Query(`SELECT `+passkeyCols+` FROM passkeys WHERE owner_id=? ORDER BY created`, owner))
}

// PasskeyByCred finds one of owner's passkeys by its credential id.
func (s *Store) PasskeyByCred(owner, credID string) (*Passkey, error) {
	v, err := scanPasskeys(s.DB.Query(`SELECT `+passkeyCols+` FROM passkeys WHERE owner_id=? AND cred_id=?`, owner, credID))
	if err != nil || len(v) == 0 {
		return nil, err
	}
	return &v[0], nil
}

// HasPasskeys says whether owner has added any passkey.
func (s *Store) HasPasskeys(owner string) bool {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM passkeys WHERE owner_id=?`, owner).Scan(&n)
	return n > 0
}

// UsePasskey records a verified assertion. The counter only moves forward;
// a counter of 0 means the authenticator doesn't keep one.
func (s *Store) UsePasskey(id string, count uint32) error {
	_, err := s.DB.Exec(`UPDATE passkeys SET sign_count=max(sign_count,?), last_used=? WHERE id=?`, count, now(), id)
	return err
}

func (s *Store) DeletePasskey(owner, id string) error {
	res, err := s.DB.Exec(`DELETE FROM passkeys WHERE owner_id=? AND id=?`, owner, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errors.New("no such passkey")
	}
	return nil
}

// ResetPasskeys removes every passkey of the user with this name or id, for
// recovery from the command line. It returns how many it removed.
func (s *Store) ResetPasskeys(user string) (int64, error) {
	res, err := s.DB.Exec(`DELETE FROM passkeys WHERE owner_id IN (SELECT id FROM users WHERE id=? OR name=?)`, user, user)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
