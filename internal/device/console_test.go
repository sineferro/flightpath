// SPDX-License-Identifier: Apache-2.0

package device

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/qemu/child"
	"github.com/sineferro/libhootl/qemu/qemutest"
)

// What QEMU says of its guest comes after what the guest wrote before it, also where nobody has read that yet.
func TestTheConsoleIsTakenAheadOfAnEvent(t *testing.T) {
	ours, theirs, err := child.Pair()
	if err != nil {
		t.Fatal(err)
	}
	defer ours.Close()
	defer theirs.Close()
	if _, err := theirs.WriteString("before"); err != nil {
		t.Fatal(err)
	}
	rc, err := ours.(syscall.Conn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	s := serial{rc: rc}
	var got []string
	s.settle(func(b []byte) { got = append(got, string(b)) }, func() { got = append(got, "event") })
	if !slices.Equal(got, []string{"before", "event"}) {
		t.Errorf("%q", got)
	}
}

// viewer is a connection to the console of leaf.
func (b *bench) viewer() net.Conn {
	b.t.Helper()
	st, _ := b.set.Status("leaf")
	c, err := net.Dial("unix", st.Console)
	if err != nil {
		b.t.Fatal(err)
	}
	b.t.Cleanup(func() { c.Close() })
	if err := c.SetDeadline(time.Now().Add(qemutest.Failsafe)); err != nil {
		b.t.Fatal(err)
	}
	return c
}

func reads(t *testing.T, c io.Reader, want string) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(c, got); err != nil || string(got) != want {
		t.Errorf("a viewer reads %q, %v, want %q", got, err, want)
	}
}

func ends(t *testing.T, c io.Reader) {
	t.Helper()
	if _, err := io.Copy(io.Discard, c); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Error("the viewer is not closed")
	}
}

func TestTheConsole(t *testing.T) {
	b := newBench(t)
	s := b.open()
	st, _ := s.Status("leaf")
	if st.Console != filepath.Join(b.c.Consoles, "leaf") {
		t.Errorf("at %q", st.Console)
	}
	if info, err := os.Stat(st.Console); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	early := b.viewer() // before there is a QEMU
	p := b.start()
	p.Write("hello ")
	reads(t, early, "hello ")
	late := b.viewer()
	reads(t, late, "hello ") // what was said before it came
	p.Write("world")
	reads(t, early, "world")
	reads(t, late, "world")
	if _, err := early.Write([]byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	if got := p.Typed(3); got != "ls\n" {
		t.Errorf("typed %q", got)
	}

	// Four at a time, and a place is free again once one has left.
	third, fourth := b.viewer(), b.viewer()
	reads(t, third, "hello world")
	reads(t, fourth, "hello world")
	ends(t, b.viewer())

	// It is the device's, not one QEMU's.
	s.Power("leaf", true, 2)
	p = b.program.Next()
	b.settle()
	p.Write("!")
	reads(t, early, "!")
	if _, err := late.Write([]byte("id\n")); err != nil {
		t.Fatal(err)
	}
	if got := p.Typed(3); got != "id\n" {
		t.Errorf("typed after a restart %q", got)
	}

	if err := s.Close(); err != nil {
		t.Error(err)
	}
	ends(t, early)
	if _, err := os.Stat(st.Console); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the socket is still there: %v", err)
	}
}

// What is typed at a guest that does not read waits, whole, and the one who typed it waits with it.
func TestWhatIsTypedWaitsForTheGuest(t *testing.T) {
	b := newBench(t)
	b.program.Configure(b.program.Path, qemutest.Conf{Deaf: true})
	s := b.open()
	console := s.devices["leaf"].console
	p := b.start()
	text := strings.Repeat("a line of a configuration\n", 40_000) // more than all buffers on the way hold
	typist, other := b.viewer(), b.viewer()
	sent := make(chan error, 1)
	go func() { _, err := typist.Write([]byte(text)); sent <- err }()
	// Nobody else waits: another still sees what the guest says.
	p.Write("busy")
	reads(t, other, "busy")
	p.Listen()
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if got := p.Typed(len(text)); got != text {
		t.Errorf("%d bytes of %d came", len(got), len(text))
	}
	console.mu.Lock()
	defer console.mu.Unlock()
	if len(console.viewers) != 2 {
		t.Errorf("%d viewers", len(console.viewers))
	}
}

// The wait ends with the one who waits, with the run and with the set.
func TestTheWaitOfWhoTypesEnds(t *testing.T) {
	// The stream to QEMU is full before anything is typed, and the guest is deaf: what is typed can go nowhere.
	stuck := func(t *testing.T) (*bench, net.Conn, <-chan struct{}) {
		t.Helper()
		b := newBench(t)
		b.program.Configure(b.program.Path, qemutest.Conf{Deaf: true})
		console := b.open().devices["leaf"].console
		p := b.start()
		typist := b.viewer()
		p.Write("here") // it is a viewer once it reads this
		reads(t, typist, "here")
		var v *viewer
		console.mu.Lock()
		for v = range console.viewers {
		}
		to := console.to
		console.mu.Unlock()
		if err := to.conn.Write(func(fd uintptr) bool {
			for chunk := make([]byte, 4096); ; {
				if _, err := syscall.Write(int(fd), chunk); err != nil {
					return true
				}
			}
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := typist.Write(make([]byte, 4<<10)); err != nil {
			t.Fatal(err)
		}
		return b, typist, v.gone
	}
	wait := func(t *testing.T, done <-chan struct{}) {
		t.Helper()
		select {
		case <-done:
		case <-time.After(qemutest.Failsafe):
			t.Fatal("who types still waits")
		}
	}
	t.Run("it leaves", func(t *testing.T) {
		_, typist, gone := stuck(t)
		_ = typist.Close()
		wait(t, gone)
	})
	t.Run("the power is off", func(t *testing.T) {
		b, typist, _ := stuck(t)
		b.set.Power("leaf", false, 0)
		if _, err := typist.Write(make([]byte, 1<<20)); err != nil {
			t.Error("what is typed with no QEMU is not taken:", err)
		}
	})
	t.Run("the set ends", func(t *testing.T) {
		b, _, gone := stuck(t)
		closed := make(chan struct{})
		go func() {
			defer close(closed)
			_ = b.set.Close()
		}()
		wait(t, closed)
		wait(t, gone)
	})
}

func TestAViewerThatDoesNotRead(t *testing.T) {
	b := newBench(t)
	s := b.open()
	console := s.devices["leaf"].console
	console.say([]byte("x"))
	c := b.viewer()
	reads(t, c, "x")
	viewers := func() int {
		console.mu.Lock()
		defer console.mu.Unlock()
		return len(console.viewers)
	}
	// The sockets take some, and then what waits for it reaches the bound.
	text := bytes.Repeat([]byte("y"), maxHistory/2)
	for i := 0; viewers() > 0; i++ {
		if i == 1000 {
			t.Fatal("it is kept whatever waits for it")
		}
		console.say(text)
	}
	ends(t, c)
	if got := console.history.Text(); len(got) != maxHistory {
		t.Errorf("%d bytes are kept", len(got))
	}
}

func TestANewViewerOfAFullHistoryIsNotBehind(t *testing.T) {
	b := newBench(t)
	console := b.open().devices["leaf"].console
	console.say(bytes.Repeat([]byte("y"), maxHistory))
	ours, theirs := net.Pipe()
	defer theirs.Close()
	v := console.join(ours) // nothing takes what waits for it
	console.say([]byte("more"))
	select {
	case <-v.gone:
		t.Error("it is closed before it could read")
	default:
	}
}

func TestAConsoleThatCannotBeMade(t *testing.T) {
	b := newBench(t)
	consoles := b.c.Consoles
	b.c.Consoles = filepath.Join(consoles, "taken")
	if err := os.MkdirAll(filepath.Join(b.c.Consoles, "leaf", "by this"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(t.Context(), b.c); err == nil || !strings.HasPrefix(err.Error(), "leaf: ") {
		t.Errorf("%v", err)
	}
	b.c.Consoles = consoles
	b.open() // the directory is free
}

// failing is a listener that fails once.
type failing struct {
	net.Listener
	failed bool
}

func (f *failing) Accept() (net.Conn, error) {
	if !f.failed {
		f.failed = true
		return nil, errors.New("too many open files")
	}
	return f.Listener.Accept()
}

func TestAConsoleThatCannotTakeAViewerTriesAgain(t *testing.T) {
	b := newBench(t)
	s := b.open()
	at := filepath.Join(b.program.Root, "other")
	console, err := listenConsole(at)
	if err != nil {
		t.Fatal(err)
	}
	console.socket = &failing{Listener: console.socket}
	console.say([]byte("here"))
	done := make(chan struct{})
	go func() { s.attend(console); close(done) }()
	b.clock.Ring(t, time.Second)
	c, err := net.Dial("unix", at)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	reads(t, c, "here")
	if !strings.Contains(b.log.String(), "too many open files") {
		t.Error(b.log)
	}
	if err := console.close(); err != nil {
		t.Error(err)
	}
	<-done
}
