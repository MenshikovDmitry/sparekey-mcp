package store

import (
	"database/sql"
	"errors"
)

// UI sessions: browser sign-ins to the admin UI. The key is the SHA-256 (hex)
// of the cookie value, so a copy of the database can't sign anyone in.
// Times are unix ms.

type UISession struct {
	UserID   string
	LastUsed int64
	Expires  int64
}

// AddUISession stores a new sign-in and drops expired ones.
func (s *Store) AddUISession(hash, user string, expires int64) error {
	t := now()
	if _, err := s.DB.Exec(`DELETE FROM ui_sessions WHERE expires<?`, t); err != nil {
		return err
	}
	_, err := s.DB.Exec(`INSERT INTO ui_sessions(hash,user_id,created,last_used,expires) VALUES(?,?,?,?,?)`, hash, user, t, t, expires)
	return err
}

// UISession returns the sign-in for hash, or nil. An expired one is deleted.
func (s *Store) UISession(hash string) (*UISession, error) {
	var u UISession
	err := s.DB.QueryRow(`SELECT user_id,last_used,expires FROM ui_sessions WHERE hash=?`, hash).Scan(&u.UserID, &u.LastUsed, &u.Expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if u.Expires < now() {
		s.DB.Exec(`DELETE FROM ui_sessions WHERE hash=?`, hash)
		return nil, nil
	}
	return &u, nil
}

// TouchUISession records use and moves the expiry forward.
func (s *Store) TouchUISession(hash string, lastUsed, expires int64) error {
	_, err := s.DB.Exec(`UPDATE ui_sessions SET last_used=?, expires=? WHERE hash=?`, lastUsed, expires, hash)
	return err
}

func (s *Store) DeleteUISession(hash string) error {
	_, err := s.DB.Exec(`DELETE FROM ui_sessions WHERE hash=?`, hash)
	return err
}

// DeleteUserUISessions signs a user out of every browser.
func (s *Store) DeleteUserUISessions(user string) error {
	_, err := s.DB.Exec(`DELETE FROM ui_sessions WHERE user_id=?`, user)
	return err
}
