// SPDX-License-Identifier: Apache-2.0

package device

import (
	"bytes"
	"errors"
	"net"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sineferro/libhootl/net/unixsocket"
	"github.com/sineferro/libhootl/qemu/child"
)

const (
	maxHistory = 64 << 10 // of the console that a viewer gets when it comes, and that may come on top while it has not read it
	maxViewers = 4
	maxTyped   = 4 << 10 // what is typed and the guest has not read, past which what is typed is lost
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

// console is the serial port of a device for people: a socket that gives who connects the newest of what the guest has said
// and all that follows, and takes what they type. It is there through all the device's starts.
type console struct {
	path    string
	socket  net.Listener
	history *child.Tail

	mu      sync.Mutex // guards what follows, and the order of history and the viewers
	viewers map[*viewer]struct{}
	closed  bool
	to      *keyboard // of the QEMU that ran last, nil before the first
}

type viewer struct {
	conn    net.Conn
	waiting []byte        // what it has not been given, console.mu held
	more    chan struct{} // has one where waiting has something
	gone    chan struct{}
}

// keyboard is where what is typed goes in one run.
type keyboard struct {
	conn syscall.RawConn // our end of the stream
	end  *os.File        // QEMU's, by which what it has not read is seen
}

func listenConsole(path string) (*console, error) {
	socket, err := unixsocket.Listen(path)
	if err != nil {
		return nil, err
	}
	return &console{path: path, socket: socket, history: child.NewTail(maxHistory), viewers: map[*viewer]struct{}{}}, nil
}

// say gives text of the guest's to all who look.
func (c *console) say(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _ = c.history.Write(b)
	for v := range c.viewers {
		if len(v.waiting)+len(b) > 2*maxHistory {
			c.drop(v) // it does not read
			continue
		}
		v.waiting = append(v.waiting, b...)
		select {
		case v.more <- struct{}{}:
		default:
		}
	}
}

// drop closes a viewer, c.mu held.
func (c *console) drop(v *viewer) {
	if _, there := c.viewers[v]; there {
		delete(c.viewers, v)
		close(v.gone)
		v.conn.Close()
	}
}

func (c *console) leave(v *viewer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.drop(v)
}

// join takes a connection as a viewer, or nil where there is no place for it.
func (c *console) join(conn net.Conn) *viewer {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || len(c.viewers) == maxViewers {
		conn.Close()
		return nil
	}
	v := &viewer{conn: conn, waiting: c.history.Text(), more: make(chan struct{}, 1), gone: make(chan struct{})}
	if len(v.waiting) > 0 {
		v.more <- struct{}{}
	}
	c.viewers[v] = struct{}{}
	return v
}

// show writes to a viewer until it is gone.
func (c *console) show(v *viewer) {
	defer c.leave(v)
	for {
		select {
		case <-v.more:
		case <-v.gone:
			return
		}
		c.mu.Lock()
		text := slices.Clone(v.waiting)
		v.waiting = v.waiting[:0]
		c.mu.Unlock()
		if _, err := v.conn.Write(text); err != nil {
			return
		}
	}
}

// hear takes what a viewer types until it is gone.
func (c *console) hear(v *viewer) {
	defer c.leave(v)
	buf := make([]byte, 1024)
	for {
		n, err := v.conn.Read(buf)
		if n > 0 {
			c.typed(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// plug has what is typed go to k. Once its QEMU has gone, its streams are closed and what is typed is lost.
func (c *console) plug(k *keyboard) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.to = k
}

// typed gives text to the guest, or none of it where there is no room: nobody waits for a guest that does not read.
func (c *console) typed(b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.to == nil {
		return
	}
	unread := 0
	if end, err := c.to.end.SyscallConn(); err == nil { // it is closed once QEMU has gone
		_ = end.Control(func(fd uintptr) {
			unread, _, _ = unix.Recvfrom(int(fd), make([]byte, maxTyped), unix.MSG_PEEK|unix.MSG_DONTWAIT) //nolint:gosec // ours
		})
	}
	if max(unread, 0)+len(b) > maxTyped {
		return
	}
	// One try: the stream takes this much, but for one that many small writes have filled.
	_ = c.to.conn.Write(func(fd uintptr) bool {
		_, _ = syscall.Write(int(fd), b) //nolint:gosec // a descriptor of ours
		return true
	})
}

// close takes the socket away and closes all who look.
func (c *console) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	for v := range c.viewers {
		c.drop(v)
	}
	return c.socket.Close()
}

// attend takes the viewers of a console, until it is closed.
func (s *Set) attend(c *console) {
	for {
		conn, err := c.socket.Accept()
		switch {
		case errors.Is(err, net.ErrClosed):
			return
		case err != nil: // as with too many open files, which may pass
			s.c.Log.Warn("a console takes no viewer", "path", c.path, "error", err)
			select {
			case <-s.c.Clock.After(time.Second):
				continue
			case <-s.ctx.Done():
				return
			}
		}
		if v := c.join(conn); v != nil {
			s.group.Go(func() { c.show(v) })
			s.group.Go(func() { c.hear(v) })
		}
	}
}
