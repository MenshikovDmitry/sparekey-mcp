package proxy

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

type testMem struct {
	mu            sync.Mutex
	limit, held   int64
	peak          int64
	slots, active int
	begins        int
}

func (m *testMem) Begin() (func(), error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active >= m.slots {
		return nil, ErrBusy
	}
	m.active++
	m.begins++
	return func() { m.mu.Lock(); m.active--; m.mu.Unlock() }, nil
}

func (m *testMem) Reserve(n int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.held+n > m.limit {
		return ErrBusy
	}
	m.held += n
	m.peak = max(m.peak, m.held)
	return nil
}

func (m *testMem) Release(n int64) { m.mu.Lock(); m.held -= n; m.mu.Unlock() }

func TestReadBodyBudget(t *testing.T) {
	m := &testMem{limit: 8 << 20, slots: 1}
	// Small bodies are not transfers.
	data, rel, err := ReadBody(m, strings.NewReader("hello"), 1024, 10<<20)
	rel()
	if err != nil || string(data) != "hello" || m.begins != 0 || m.held != 0 {
		t.Fatalf("small: %q %v begins=%d held=%d", data, err, m.begins, m.held)
	}
	// A large body is counted while held, and released once.
	big := bytes.Repeat([]byte("x"), 3<<20+7)
	data, rel, err = ReadBody(m, bytes.NewReader(big), 1024, 10<<20)
	if err != nil || !bytes.Equal(data, big) || m.held != int64(len(big)) || m.active != 1 {
		t.Fatalf("large: %v held=%d active=%d", err, m.held, m.active)
	}
	// The one transfer slot is taken.
	if _, _, err := ReadBody(m, bytes.NewReader(big), 1024, 10<<20); !errors.Is(err, ErrBusy) {
		t.Fatalf("second transfer: %v", err)
	}
	rel()
	rel()
	if m.held != 0 || m.active != 0 {
		t.Fatalf("after release: held=%d active=%d", m.held, m.active)
	}
	// Over the budget: refused part way, nothing left reserved, and never
	// more read than the budget allows.
	m.peak = 0
	huge := io.LimitReader(zeros{}, 20<<20)
	if _, _, err := ReadBody(m, huge, 0, 30<<20); !errors.Is(err, ErrBusy) {
		t.Fatalf("over budget: %v", err)
	}
	if m.held != 0 || m.active != 0 || m.peak > m.limit {
		t.Fatalf("after refusal: held=%d active=%d peak=%d", m.held, m.active, m.peak)
	}
	// No budget: plain read up to max.
	data, _, err = ReadBody(nil, strings.NewReader("abcdef"), 0, 3)
	if err != nil || string(data) != "abc" {
		t.Fatalf("nil memory: %q %v", data, err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }
