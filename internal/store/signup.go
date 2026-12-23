package store

import (
	"errors"
	"time"
)

// SetUserLost marks a user the identity provider no longer lets in (found
// at a recheck), or clears it. Lost ends their sign-ins and connected apps
// at once; agent keys stop until the provider lets them in again.
func (s *Store) SetUserLost(id string, lost bool) error {
	if _, err := s.DB.Exec(`UPDATE users SET lost=?, idp_checked=? WHERE id=?`, lost, now(), id); err != nil {
		return err
	}
	if lost {
		return s.cutAccess(id)
	}
	return nil
}

// SetIDPRefresh keeps the identity provider's refresh token (sealed by the
// caller) for rechecks; "" forgets it.
func (s *Store) SetIDPRefresh(id, ct string) error {
	_, err := s.DB.Exec(`UPDATE users SET idp_refresh=?, idp_checked=? WHERE id=?`, ct, now(), id)
	return err
}

// IDPRefresh returns a user's sealed provider refresh token and when the
// provider last confirmed them (unix ms).
func (s *Store) IDPRefresh(id string) (ct string, checked int64, err error) {
	err = s.DB.QueryRow(`SELECT idp_refresh, idp_checked FROM users WHERE id=?`, id).Scan(&ct, &checked)
	return
}

// SetIDPChecked records that the provider confirmed the user now, with
// their current email and role.
func (s *Store) SetIDPChecked(id, email, role string) error {
	_, err := s.DB.Exec(`UPDATE users SET email=?, role=?, idp_checked=? WHERE id=?`, email, role, now(), id)
	return err
}

// RecheckDue lists active single sign-on users with a provider refresh
// token whose last check is older than age.
func (s *Store) RecheckDue(age time.Duration) ([]string, error) {
	rows, err := s.DB.Query(`SELECT id FROM users WHERE idp_refresh!='' AND disabled=0 AND lost=0 AND idp_checked < ?`, now()-age.Milliseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		rows.Scan(&id)
		out = append(out, id)
	}
	return out, rows.Err()
}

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
