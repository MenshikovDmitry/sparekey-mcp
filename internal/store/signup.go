package store

import (
	"errors"
	"time"
)

// ---- invites: single-use sign-up links ----

type Invite struct {
	ID        string `json:"id"`
	CreatedBy string `json:"created_by"`
	Created   int64  `json:"created"`
	Expires   int64  `json:"expires"`
	UsedBy    string `json:"used_by"` // the user it made
	UsedAt    int64  `json:"used_at"`
}

// ErrInviteUsed: the link was already used, expired or removed.
var ErrInviteUsed = errors.New("this invite link was already used or has expired; ask the admin for a new one")

const maxInvites = 100

// AddInvite saves an invite by the SHA-256 of its token.
func (s *Store) AddInvite(hash, by string, ttl time.Duration) (*Invite, error) {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM invites WHERE used_at=0 AND expires>?`, now()).Scan(&n)
	if n >= maxInvites {
		return nil, errors.New("too many open invites; remove some first")
	}
	inv := &Invite{ID: NewID(), CreatedBy: by, Created: now()}
	inv.Expires = inv.Created + ttl.Milliseconds()
	_, err := s.DB.Exec(`INSERT INTO invites(id,hash,created_by,created,expires) VALUES(?,?,?,?,?)`, inv.ID, hash, by, inv.Created, inv.Expires)
	return inv, err
}

// Invites lists open invites and ones used or expired in the last week.
func (s *Store) Invites() ([]Invite, error) {
	s.DB.Exec(`DELETE FROM invites WHERE expires < ?`, now()-7*24*time.Hour.Milliseconds())
	rows, err := s.DB.Query(`SELECT id,created_by,created,expires,used_by,used_at FROM invites ORDER BY created DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Invite{}
	for rows.Next() {
		var x Invite
		rows.Scan(&x.ID, &x.CreatedBy, &x.Created, &x.Expires, &x.UsedBy, &x.UsedAt)
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) DeleteInvite(id string) error {
	_, err := s.DB.Exec(`DELETE FROM invites WHERE id=?`, id)
	return err
}

// InviteOK says whether an invite (by token hash) can still be used.
func (s *Store) InviteOK(hash string) bool {
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM invites WHERE hash=? AND used_at=0 AND expires>?`, hash, now()).Scan(&n)
	return n > 0
}

// UseInvite takes an invite for user: it works once, so two sign-ups
// racing on one link can't both get in.
func (s *Store) UseInvite(hash, user string) error {
	r, err := s.DB.Exec(`UPDATE invites SET used_by=?, used_at=? WHERE hash=? AND used_at=0 AND expires>?`, user, now(), hash, now())
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return ErrInviteUsed
	}
	return nil
}
