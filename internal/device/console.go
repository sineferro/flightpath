// SPDX-License-Identifier: Apache-2.0

package device

import (
	"bytes"
	"sync"
	"syscall"
)

const (
	readBuffer = 4 << 10
	maxSettle  = 1 << 20 // the most console text taken ahead of an event: a guest that writes without end must not hold it up
)

// serial reads the console of one QEMU.
type serial struct {
	rc      syscall.RawConn
	reading sync.Mutex // held while a read is taken, so that reads are taken in order
	buf     []byte     // of settle, which reading guards
}

// pull waits for text, takes it, and says whether the console goes on.
func (s *serial) pull(buf []byte, take func([]byte)) bool {
	var n int
	var rerr error
	err := s.rc.Read(func(fd uintptr) bool {
		s.reading.Lock()
		defer s.reading.Unlock()
		n, rerr = syscall.Read(int(fd), buf) //nolint:gosec // a descriptor of ours
		switch {
		case rerr == syscall.EINTR || rerr == syscall.EAGAIN:
			return false
		case rerr == nil && n > 0:
			take(buf[:n])
		}
		return true
	})
	return err == nil && rerr == nil && n > 0
}

// settle takes all that the console holds at this moment, as far as the bound, and then calls f with the reads held off, so
// that what f does is after all the text that came before it, and before all that comes after.
func (s *serial) settle(take func([]byte), f func()) {
	s.reading.Lock()
	defer s.reading.Unlock()
	if s.buf == nil {
		s.buf = make([]byte, readBuffer)
	}
	_ = s.rc.Control(func(fd uintptr) {
		for taken := 0; taken < maxSettle; {
			n, err := syscall.Read(int(fd), s.buf) //nolint:gosec // a descriptor of ours
			if err == syscall.EINTR {
				continue
			}
			if n <= 0 || err != nil {
				return
			}
			take(s.buf[:n])
			taken += n
		}
	})
	f()
}

// watchFor finds a text in what comes in pieces.
type watchFor struct {
	text  []byte
	carry []byte // the end of what came, which the text may begin in
}

// in says whether the text is there once b has come.
func (w *watchFor) in(b []byte) bool {
	if len(w.text) == 0 {
		return false
	}
	w.carry = append(w.carry, b...)
	seen := w.carry
	found := bytes.Contains(seen, w.text)
	w.carry = seen[:copy(seen, seen[len(seen)-min(len(seen), len(w.text)-1):])]
	return found
}

func (w *watchFor) forget() { w.carry = w.carry[:0] }
