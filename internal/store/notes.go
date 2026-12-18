package store

import (
	"database/sql"
	"errors"
)

// PathNote is a short note on one endpoint of a service, for APIs whose
// spec doesn't say how to call it. Agents write them without approval (a
// note never changes what is allowed); the user can edit or clear them.
// There is no history: a new note replaces the old one.
type PathNote struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Note   string `json:"note"`
	By     string `json:"by"` // agent name, '' = the user
	Edited int64  `json:"edited"`
	LastOK int64  `json:"last_ok,omitempty"` // last 2xx answer for a call it covers
	Fails  int    `json:"fails,omitempty"`   // 400, 415 or 422 answers in a row since then
}

// MaxPathNotes caps notes per service; MaxNoteLen is in runes.
const (
	MaxPathNotes = 500
	MaxNoteLen   = 400
	// StaleAfter failures in a row mark a note as possibly out of date.
	StaleAfter = 3
)

// Stale reports whether calls the note covers keep failing with answers
// that point at a wrong request (bad params, type or body).
func (n PathNote) Stale() bool { return n.Fails >= StaleAfter }

var ErrTooManyNotes = errors.New("too many path notes on this service")

// SetPathNote writes, replaces or (with an empty note) deletes a note. A
// new text starts its drift count afresh.
func (s *Store) SetPathNote(svc, method, path, note, by string) error {
	if note == "" {
		_, err := s.DB.Exec(`DELETE FROM path_notes WHERE service_id=? AND method=? AND path=?`, svc, method, path)
		return err
	}
	var n int
	s.DB.QueryRow(`SELECT count(*) FROM path_notes WHERE service_id=? AND NOT (method=? AND path=?)`, svc, method, path).Scan(&n)
	if n >= MaxPathNotes {
		return ErrTooManyNotes
	}
	_, err := s.DB.Exec(`INSERT INTO path_notes(service_id,method,path,note,author,edited) VALUES(?,?,?,?,?,?)
		ON CONFLICT(service_id,method,path) DO UPDATE SET note=excluded.note, author=excluded.author, edited=excluded.edited, fails=0`,
		svc, method, path, note, by, now())
	return err
}

// PathNotes lists a service's notes by path.
func (s *Store) PathNotes(svc string) ([]PathNote, error) {
	rows, err := s.DB.Query(`SELECT method,path,note,author,edited,last_ok,fails FROM path_notes WHERE service_id=? ORDER BY path, method`, svc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PathNote{}
	for rows.Next() {
		var x PathNote
		if err := rows.Scan(&x.Method, &x.Path, &x.Note, &x.By, &x.Edited, &x.LastOK, &x.Fails); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// PathNote returns one note, or nil.
func (s *Store) PathNote(svc, method, path string) (*PathNote, error) {
	x := PathNote{Method: method, Path: path}
	err := s.DB.QueryRow(`SELECT note,author,edited,last_ok,fails FROM path_notes WHERE service_id=? AND method=? AND path=?`, svc, method, path).
		Scan(&x.Note, &x.By, &x.Edited, &x.LastOK, &x.Fails)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &x, nil
}

// NoteWorked records a 2xx answer for a call the note covers; NoteFailed a
// 400, 415 or 422. Writes are skipped when nothing would change much.
func (s *Store) NoteWorked(svc, method, path string, prev PathNote) {
	if prev.Fails == 0 && now()-prev.LastOK < 3600_000 {
		return
	}
	s.DB.Exec(`UPDATE path_notes SET last_ok=?, fails=0 WHERE service_id=? AND method=? AND path=?`, now(), svc, method, path)
}

func (s *Store) NoteFailed(svc, method, path string) {
	s.DB.Exec(`UPDATE path_notes SET fails=fails+1 WHERE service_id=? AND method=? AND path=?`, svc, method, path)
}
