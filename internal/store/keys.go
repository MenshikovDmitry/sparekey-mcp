package store

import (
	"context"
	"database/sql"
	"errors"

	"sparekey-mcp/internal/rules"
)

// Per-key limits. A key sees every service of its owner unless it is limited
// to a list. On a service it sees, the key's own rules can only narrow what
// the service rules allow: the service rules are the ceiling.

func (s *Store) keyServices(key string) ([]string, error) {
	rows, err := s.DB.Query(`SELECT service_id FROM key_services WHERE key_id=? ORDER BY service_id`, key)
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
	return out, nil
}

// KeySees reports whether an agent key may see a service.
func (s *Store) KeySees(key, svc string) (bool, error) {
	var all bool
	err := s.DB.QueryRow(`SELECT all_services FROM agent_keys WHERE id=?`, key).Scan(&all)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || all {
		return all, err
	}
	var n int
	err = s.DB.QueryRow(`SELECT count(*) FROM key_services WHERE key_id=? AND service_id=?`, key, svc).Scan(&n)
	return n > 0, err
}

// SetKeyServices limits a key to some of its owner's services, or lifts the limit.
func (s *Store) SetKeyServices(owner, key string, all bool, svcs []string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec(`UPDATE agent_keys SET all_services=? WHERE id=? AND owner_id=?`, all, key, owner)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return errors.New("no such key")
	}
	if _, err := tx.Exec(`DELETE FROM key_services WHERE key_id=?`, key); err != nil {
		return err
	}
	if !all {
		for _, id := range svcs {
			if _, err := tx.Exec(`INSERT OR IGNORE INTO key_services(key_id,service_id) SELECT ?, id FROM services WHERE id=? AND owner_id=?`, key, id, owner); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// KeyRules returns one key's own rules on a service.
func (s *Store) KeyRules(svc, key string) ([]rules.Rule, error) {
	rows, err := s.DB.Query(`SELECT id,method,pattern,effect FROM rules WHERE service_id=? AND agent_key_id=? ORDER BY pattern,method`, svc, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rules.Rule{}
	for rows.Next() {
		var r rules.Rule
		rows.Scan(&r.ID, &r.Method, &r.Pattern, &r.Effect)
		out = append(out, r)
	}
	return out, nil
}

// KeyRuleCounts counts each key's own rules on a service.
func (s *Store) KeyRuleCounts(svc string) (map[string]int, error) {
	rows, err := s.DB.Query(`SELECT agent_key_id, count(*) FROM rules WHERE service_id=? AND agent_key_id IS NOT NULL GROUP BY agent_key_id`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		rows.Scan(&k, &n)
		out[k] = n
	}
	return out, nil
}

// ReplaceKeyRules swaps one key's rule set on a service atomically.
func (s *Store) ReplaceKeyRules(ctx context.Context, svc, key string, rs []rules.Rule) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM rules WHERE service_id=? AND agent_key_id=?`, svc, key); err != nil {
		return err
	}
	for _, r := range rs {
		if _, err := tx.Exec(`INSERT INTO rules(id,service_id,agent_key_id,method,pattern,effect) VALUES(?,?,?,?,?,?)`, NewID(), svc, key, r.Method, r.Pattern, r.Effect); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GrantKeyService lets a key limited to some services use one more. Both
// must belong to owner; a key that sees every service is left as it is.
func (s *Store) GrantKeyService(owner, key, svc string) error {
	_, err := s.DB.Exec(`INSERT OR IGNORE INTO key_services(key_id,service_id)
		SELECT k.id, v.id FROM agent_keys k, services v WHERE k.id=? AND k.owner_id=? AND k.all_services=0 AND v.id=? AND v.owner_id=?`, key, owner, svc, owner)
	return err
}

// SetKeyReadOnly lets a key only read (GET and HEAD), or lifts that.
func (s *Store) SetKeyReadOnly(owner, key string, ro bool) error {
	r, err := s.DB.Exec(`UPDATE agent_keys SET read_only=? WHERE id=? AND owner_id=?`, ro, key, owner)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n == 0 {
		return errors.New("no such key")
	}
	return nil
}
