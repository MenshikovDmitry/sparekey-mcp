package mcpsrv

import (
	"crypto/rand"
	"encoding/hex"
	"sparekey-mcp/internal/proxy"
	"sync"
	"time"
)

// Results too big to show are kept for a few minutes so the agent can read
// them in slices without calling the API again. A handle only works for the
// agent key that made the call. Bodies are stored as sparekey returned them
// (already redacted), in memory only, never on disk.
const (
	handleTTL      = 10 * time.Minute
	handleMaxBytes = 64 << 20
)

type held struct {
	keyID   string
	service string
	method  string
	path    string
	query   map[string]any // the call's query: query-condition rules re-check it
	body    string
	isJSON  bool
	headers map[string]string
	redact  *proxy.Redactor
	auditID string // later reads of this handle add their output size to this audit row
	exp     time.Time
}

type handleStore struct {
	mu    sync.Mutex
	m     map[string]*held
	order []string
	bytes int
}

var handles = &handleStore{m: map[string]*held{}}

func (s *handleStore) put(h *held) string {
	b := make([]byte, 12)
	rand.Read(b)
	id := "r_" + hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gc(len(h.body))
	h.exp = time.Now().Add(handleTTL)
	s.m[id] = h
	s.order = append(s.order, id)
	s.bytes += len(h.body)
	return id
}

func (s *handleStore) get(id, keyID string) *held {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.m[id]
	if h == nil || h.keyID != keyID || time.Now().After(h.exp) {
		return nil
	}
	return h
}

// gc drops expired entries, then the oldest until room is left for need bytes.
func (s *handleStore) gc(need int) {
	now := time.Now()
	keep := s.order[:0]
	for _, id := range s.order {
		h := s.m[id]
		if h == nil {
			continue
		}
		if now.After(h.exp) || s.bytes+need > handleMaxBytes {
			s.bytes -= len(h.body)
			delete(s.m, id)
			continue
		}
		keep = append(keep, id)
	}
	s.order = keep
}
