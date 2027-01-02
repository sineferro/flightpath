// SPDX-License-Identifier: Apache-2.0

package device

import (
	"net"
	"os"
	"sync"
	"syscall"
	"time"
)

const (
	pairSpace = 1 << 20 // the bytes of each buffer of a port's sockets
	maxStale  = 1 << 14 // the most frames that are thrown away as a port is opened: more than its buffer holds
)

// port is a card's socket in this process. Each start of QEMU has a new pair, so that a write to a device that is gone is
// refused and does not wait.
type port struct {
	mu   sync.Mutex
	sock *net.UnixConn // nil while no QEMU runs
	next chan struct{} // closed as sock changes
}

func newPort() *port { return &port{next: make(chan struct{})} }

func (p *port) now() (*net.UnixConn, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sock, p.next
}

// plug puts sock in place of the socket that was there, which is closed. nil is for none.
func (p *port) plug(sock *net.UnixConn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sock != nil {
		p.sock.Close()
	}
	p.sock = sock
	close(p.next)
	p.next = make(chan struct{})
}

// drain throws away what the device sent while nobody read the port, without waiting. It is bounded, as a device that goes
// on sending must not hold up who opens the port.
func (p *port) drain() {
	sock, _ := p.now()
	if sock == nil {
		return
	}
	rc, err := sock.SyscallConn()
	if err != nil {
		return
	}
	_ = rc.Control(func(fd uintptr) {
		var b [1]byte // the rest of a datagram goes with it
		for range maxStale {
			if _, err := syscall.Read(int(fd), b[:]); err != nil && err != syscall.EINTR { //nolint:gosec // a descriptor of ours
				return
			}
		}
	})
}

// pair is a new pair of datagram sockets: ours, and the one for QEMU to inherit.
func pair() (*net.UnixConn, *os.File, error) {
	syscall.ForkLock.RLock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_DGRAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, nil, err
	}
	ours, theirs := os.NewFile(uintptr(fds[0]), "port"), os.NewFile(uintptr(fds[1]), "port")
	defer ours.Close()
	for _, fd := range fds {
		for _, option := range []int{syscall.SO_SNDBUF, syscall.SO_RCVBUF} {
			// A system that allows less gives what it does.
			_ = syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, option, pairSpace)
		}
	}
	conn, err := net.FileConn(ours)
	if err != nil {
		theirs.Close()
		return nil, nil, err
	}
	return conn.(*net.UnixConn), theirs, nil
}

// link is a port that is open: its frames, and its carrier until Close.
type link struct {
	port    *port
	unlink  func()
	over    <-chan struct{} // closed as the set ends
	closed  chan struct{}
	once    sync.Once
	reading sync.Mutex
	writing sync.Mutex
}

// Read gives the next frame that the device sends. It waits through the times in which no QEMU runs, until Close.
func (l *link) Read(b []byte) (int, error) {
	for {
		n, next, err := l.read(b)
		if err == nil {
			return n, nil
		}
		select {
		case <-l.closed:
			return 0, net.ErrClosed
		case <-l.over:
			return 0, net.ErrClosed
		case <-next:
		}
	}
}

func (l *link) read(b []byte) (int, <-chan struct{}, error) {
	l.reading.Lock()
	defer l.reading.Unlock()
	sock, next := l.port.now()
	if sock == nil || l.isClosed() {
		return 0, next, net.ErrClosed
	}
	n, err := sock.Read(b)
	return n, next, err
}

// Write sends a frame to the device. Where no QEMU takes it, it is lost, as on a wire.
func (l *link) Write(b []byte) (int, error) {
	l.writing.Lock()
	defer l.writing.Unlock()
	if l.isClosed() {
		return 0, net.ErrClosed
	}
	if sock, _ := l.port.now(); sock != nil {
		_, _ = sock.Write(b)
	}
	return len(b), nil
}

func (l *link) isClosed() bool {
	select {
	case <-l.closed:
		return true
	default:
		return false
	}
}

// Close takes the carrier, and ends a Read and a Write that wait. The socket stays for the next to open the port.
func (l *link) Close() error {
	err := error(net.ErrClosed)
	l.once.Do(func() {
		err = nil
		close(l.closed)
		// A deadline that has passed ends what waits, and is lifted once that has returned. A socket whose QEMU has gone is
		// closed, which ends it too.
		sock, _ := l.port.now()
		if sock != nil {
			_ = sock.SetDeadline(time.Unix(1, 0))
		}
		l.reading.Lock()
		defer l.reading.Unlock()
		l.writing.Lock()
		defer l.writing.Unlock()
		if sock != nil {
			_ = sock.SetDeadline(time.Time{})
		}
		l.unlink()
	})
	return err
}
