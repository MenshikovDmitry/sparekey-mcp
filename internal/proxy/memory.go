package proxy

import (
	"bytes"
	"io"
	"sync"
)

// Memory accounts for file bytes held in memory: files kept for agents and
// transfers in progress share one budget, so many large transfers at once
// cannot exhaust it. A nil Memory means no limit (tests, library use).
type Memory interface {
	Begin() (done func(), err error) // one more large transfer; ErrBusy when too many
	Reserve(n int64) error           // ErrBusy when the budget is full
	Release(n int64)
}

// ErrBusy refuses a transfer while the file memory budget is in use.
var ErrBusy = &UpstreamError{Kind: "busy", Retryable: true,
	Hint: "sparekey is moving or holding as many files as its memory budget allows. Try again in a minute, or use smaller files."}

const memStep = 1 << 20

// ReadBody reads up to max bytes from r. The first free bytes are read as
// usual (they fit an ordinary answer); a body larger than that counts as a
// transfer in m, and its bytes are reserved as they arrive, so nothing is
// read that the budget can't hold. release frees what was reserved; calling it again does nothing.
func ReadBody(m Memory, r io.Reader, free, max int64) (data []byte, release func(), err error) {
	nop := func() {}
	if m == nil || free >= max {
		data, err = io.ReadAll(io.LimitReader(r, max))
		return data, nop, err
	}
	head, err := io.ReadAll(io.LimitReader(r, free+1))
	if err != nil || int64(len(head)) <= free {
		return head, nop, err
	}
	done, err := m.Begin()
	if err != nil {
		return nil, nop, err
	}
	held := int64(len(head))
	if err := m.Reserve(held); err != nil {
		done()
		return nil, nop, err
	}
	fail := func(e error) ([]byte, func(), error) {
		m.Release(held)
		done()
		return nil, nop, e
	}
	buf := bytes.NewBuffer(head)
	lr := io.LimitReader(r, max-held)
	for {
		if err := m.Reserve(memStep); err != nil {
			return fail(err)
		}
		held += memStep
		_, e := io.CopyN(buf, lr, memStep)
		if e == io.EOF {
			break
		}
		if e != nil {
			return fail(e)
		}
	}
	n := int64(buf.Len())
	m.Release(held - n)
	held = n
	var once sync.Once
	return buf.Bytes(), func() { once.Do(func() { m.Release(held); done() }) }, nil
}
