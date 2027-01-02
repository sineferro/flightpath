// SPDX-License-Identifier: Apache-2.0

package device

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/clocktest"
	"github.com/sineferro/libhootl/net/unixsocket"
	"github.com/sineferro/libhootl/qemu/child"
	"github.com/sineferro/libhootl/qemu/qemutest"
	"github.com/sineferro/libhootl/qemu/qmp"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

// The test binary is also qemu-img, by the name "img", and QEMU, by the name "fake".
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "img" {
		os.Exit(playImg(os.Args[1:]))
	}
	qemutest.Main(func(f *qemutest.Fake, conf json.RawMessage) qemutest.Player {
		p := &player{f: f}
		_ = json.Unmarshal(conf, &p.conf)
		for i := range p.conf.Echo {
			go echo(i)
		}
		return p
	})
	os.Exit(m.Run())
}

// playImg writes a disk that names its arguments, fails for an image that says "bad", and hangs for one that says "slow".
func playImg(args []string) int {
	image, disk := args[len(args)-2], args[len(args)-1]
	text, err := os.ReadFile(image)
	switch {
	case err != nil || bytes.Contains(text, []byte("bad")):
		_, _ = os.Stderr.WriteString("the image is bad\n")
		return 1
	case bytes.Contains(text, []byte("slow")):
		time.Sleep(time.Hour)
	}
	if os.WriteFile(disk, []byte("QFI\xfb"+strings.Join(args, " ")), 0o600) != nil {
		return 1
	}
	return 0
}

type playerConf struct {
	Echo     int    // how many ports send back what they get, after their number
	Stubborn bool   // quit does not end it
	Hold     string // the first command of this name waits for the test to say "answer"
	Runs     string // the accelerator that it says it uses
	Old      string // "kvm" or "none": it knows only query-kvm, which says so
}

type player struct {
	f    *qemutest.Fake
	conf playerConf

	mu   sync.Mutex
	held *qemutest.Command
}

func (p *player) Answer(c qemutest.Command) bool {
	if p.hold(c) || p.runs(c) {
		return true
	}
	if c.Execute != "quit" || p.conf.Stubborn {
		return false
	}
	p.f.Saw(c)
	p.f.Return(c, struct{}{})
	os.Exit(0)
	return true
}

// runs answers what is asked of the accelerator.
func (p *player) runs(c qemutest.Command) bool {
	switch {
	case c.Execute == "query-accelerators" && p.conf.Runs != "":
		p.f.Saw(c)
		p.f.Return(c, map[string]any{"enabled": p.conf.Runs, "present": []string{"kvm", "tcg"}})
	case c.Execute == "query-accelerators" && p.conf.Old != "":
		p.f.Saw(c)
		p.f.Refuse(c)
	case c.Execute == "query-kvm" && p.conf.Old != "":
		p.f.Saw(c)
		p.f.Return(c, map[string]any{"enabled": p.conf.Old == "kvm", "present": true})
	default:
		return false
	}
	return true
}

// hold keeps the first command for the test to answer, where it is to.
func (p *player) hold(c qemutest.Command) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if c.Execute != p.conf.Hold {
		return false
	}
	p.conf.Hold, p.held = "", &c
	p.f.Saw(c)
	return true
}

func (p *player) Told(line json.RawMessage) bool {
	var m struct {
		Answer  bool
		Frames  []string // that the first port sends
		Endless bool     // the first port sends without end
	}
	if json.Unmarshal(line, &m) != nil || !m.Answer && m.Frames == nil && !m.Endless {
		return false
	}
	for _, f := range m.Frames {
		send([]byte(f))
	}
	if m.Endless {
		send([]byte("more"))
		go func() {
			for {
				send([]byte("more"))
			}
		}()
	}
	if !m.Answer {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.f.Return(*p.held, struct{}{})
	return true
}

func (*player) Reset() {}

// send has the first port send a frame, and waits while there is no room for it.
func send(frame []byte) {
	for {
		_, err := syscall.Write(child.FilesFD, frame)
		if err == nil {
			return
		}
		if !errors.Is(err, syscall.EAGAIN) && !errors.Is(err, syscall.ENOBUFS) {
			return
		}
		runtime.Gosched()
	}
}

func echo(i int) {
	fd := child.FilesFD + i
	if syscall.SetNonblock(fd, true) != nil {
		os.Exit(9)
	}
	sock := os.NewFile(uintptr(fd), "port")
	buf := make([]byte, 2048)
	for {
		n, err := sock.Read(buf)
		if err != nil {
			return
		}
		_, _ = sock.Write(append([]byte{byte('0' + i)}, buf[:n]...))
	}
}

// logged is the log of a Set.
type logged struct {
	mu   sync.Mutex
	text bytes.Buffer
}

func (l *logged) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(b)
}

func (l *logged) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// bench is a fake QEMU and what a Set of one device, "leaf", is made of.
type bench struct {
	t       *testing.T
	program *qemutest.Program
	clock   *clocktest.ByHand
	log     *logged
	c       Config
	set     *Set
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t, program: qemutest.NewProgram(t, qemutest.Options{}), clock: clocktest.NewByHand(time.Unix(0, 0)),
		log: new(logged)}
	dir := put(t, map[string][]byte{"image": []byte("QFI\xfb"), "vars": []byte("variables")})
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(self, filepath.Join(dir, "img")); err != nil {
		t.Fatal(err)
	}
	file, err := Read(strings.NewReader("apiVersion: flightpath/v0\nkind: Device\n" +
		"memory: 1GiB\ndisk: {image: x}\nmanagement: none\n"))
	if err != nil {
		t.Fatal(err)
	}
	file.Disk.Image = filepath.Join(dir, "image")
	b.c = Config{Dir: filepath.Join(dir, "devices"), Consoles: filepath.Join(b.program.Root, "console"),
		Clock: b.clock, Log: slog.New(slog.NewTextHandler(b.log, nil)),
		Tools: Tools{QEMU: b.program.Path, Img: filepath.Join(dir, "img"), Accelerator: "tcg", Code: "code",
			Vars: filepath.Join(dir, "vars")},
		Machines: []Machine{{File: file, Enclosure: "leaf", Ports: []string{"swp1", "swp2"}}}}
	return b
}

func (b *bench) open() *Set {
	b.t.Helper()
	set, err := New(b.t.Context(), b.c)
	if err != nil {
		b.t.Fatal(err)
	}
	b.set = set
	b.t.Cleanup(func() {
		if err := set.Close(); err != nil && !errors.Is(err, held.ErrPanic) {
			b.t.Error(err)
		}
	})
	return set
}

// start gives leaf power and returns its QEMU once its guest runs.
func (b *bench) start() *qemutest.Proc {
	b.t.Helper()
	b.set.Power("leaf", true, 1)
	p := b.program.Next()
	b.settle()
	return p
}

func (b *bench) settle() {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(b.t.Context(), qemutest.Failsafe)
	defer cancel()
	if err := b.set.Settle(ctx); err != nil {
		b.t.Fatal(err)
	}
}

// await returns once leaf is as wanted.
func (b *bench) await(what string, want func(Status) bool) Status {
	b.t.Helper()
	failsafe := time.After(qemutest.Failsafe)
	for {
		s := b.set
		s.mu.Lock()
		status, moved := s.devices["leaf"].status, s.moved
		s.mu.Unlock()
		if want(status) {
			return status
		}
		select {
		case <-moved:
		case <-failsafe:
			b.t.Fatalf("leaf is not %s but %+v; log:\n%s", what, status, b.log)
		}
	}
}

func (b *bench) state(want State) Status {
	b.t.Helper()
	return b.await(string(want), func(s Status) bool { return s.State == want })
}

// gone returns once no process of p is left.
func gone(t *testing.T, p *qemutest.Proc) {
	t.Helper()
	select {
	case <-p.Gone:
	case <-time.After(qemutest.Failsafe):
		t.Fatal("the QEMU is still there")
	}
}

// commands is what p was asked, each with its arguments, but for the greeting's answer and what runs the guest.
func commands(p *qemutest.Proc) []string {
	return slices.DeleteFunc(p.SyncFull(), func(c string) bool {
		return strings.HasPrefix(c, "qmp_capabilities") || strings.HasPrefix(c, "query-")
	})
}

const (
	down0 = `set_link {"name":"port0","up":false}`
	down1 = `set_link {"name":"port1","up":false}`
	up0   = `set_link {"name":"port0","up":true}`
	cont  = "cont"
)

func check(t *testing.T, got []string, want ...string) {
	t.Helper()
	for i := range got {
		got[i] = strings.TrimSpace(got[i])
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestADeviceStartsIsReadyAndStops(t *testing.T) {
	b := newBench(t)
	s := b.open()
	if st, is := s.Status("leaf"); !is || st.State != Off || st.Accelerator != "" {
		t.Fatalf("at first: %+v", st)
	}
	if !s.Has("leaf") || s.Has("spine") || s.Dark("leaf") != "booting" {
		t.Fatalf("leaf is dark for %q", s.Dark("leaf"))
	}
	image := b.c.Machines[0].File.Disk.Image
	before, _ := os.Stat(image)

	p := b.start()
	m := b.c.Machines[0]
	m.Accelerator, m.Disk = "tcg", filepath.Join(b.c.Dir, "leaf", "disk.qcow2")
	if !slices.Equal(p.Args, m.Args()) || p.Dir != filepath.Join(b.c.Dir, "leaf") {
		t.Errorf("in %s with %q", p.Dir, p.Args)
	}
	check(t, commands(p), down0, down1, cont)
	if s.Dark("leaf") != "booting" {
		t.Errorf("dark for %q before it is ready", s.Dark("leaf"))
	}
	<-s.Changed()
	p.Write("boot log\nleaf log")
	p.Write("in: ")
	b.state(Ready)
	if s.Dark("leaf") != "" {
		t.Errorf("dark for %q", s.Dark("leaf"))
	}
	select {
	case <-s.Changed():
	case <-time.After(qemutest.Failsafe):
		t.Error("nothing says that it is ready")
	}

	s.Power("leaf", false, 1)
	if b.state(Off); s.Dark("leaf") != "booting" {
		t.Errorf("off, and dark for %q", s.Dark("leaf"))
	}
	gone(t, p)
	if after, _ := os.Stat(image); !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Error("the image was written to")
	}
	if strings.Contains(b.log.String(), "failed") {
		t.Error(b.log)
	}
}

// What runs a guest is what its QEMU says, and not what it was asked to try.
func TestWhatRunsTheGuest(t *testing.T) {
	for _, c := range []struct {
		name, choice string
		conf         playerConf
		want         string
	}{
		{"KVM", "kvm:tcg", playerConf{Runs: "kvm"}, "kvm"},
		{"KVM did not start", "kvm:tcg", playerConf{Runs: "tcg"}, "tcg"},
		{"an older QEMU with KVM", "kvm:tcg", playerConf{Old: "kvm"}, "kvm"},
		{"an older QEMU without", "kvm:tcg", playerConf{Old: "none"}, "tcg"},
		{"an older QEMU that may have HVF", "hvf:tcg", playerConf{Old: "none"}, ""},
		{"no word of it", "kvm:tcg", playerConf{}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t)
			b.c.Tools.Accelerator = c.choice
			conf, _ := json.Marshal(c.conf)
			b.program.Configure(b.program.Path, qemutest.Conf{Player: conf})
			s := b.open()
			b.start()
			if st, _ := s.Status("leaf"); st.Accelerator != c.want {
				t.Errorf("%q, want %q", st.Accelerator, c.want)
			}
			s.Power("leaf", false, 0)
			if st, _ := s.Status("leaf"); st.Accelerator != "" {
				t.Errorf("off, and %q", st.Accelerator)
			}
		})
	}
}

func TestPowerThatIsAnotherStartsAnew(t *testing.T) {
	b := newBench(t)
	s := b.open()
	first := b.start()
	first.Write("login:")
	b.state(Ready)
	s.Power("leaf", true, 1) // as it is
	s.Power("spine", true, 1)
	if st, _ := s.Status("leaf"); st.State != Ready {
		t.Fatalf("the same power: %+v", st)
	}
	s.Power("leaf", true, 2) // off and on between two looks
	if st, _ := s.Status("leaf"); st.State != Booting {
		t.Fatalf("at once: %+v", st)
	}
	second := b.program.Next()
	b.settle()
	gone(t, first)
	check(t, commands(second), down0, down1, cont)
}

func TestLinksAndFrames(t *testing.T) {
	b := newBench(t)
	conf, _ := json.Marshal(playerConf{Echo: 2})
	b.program.Configure(b.program.Path, qemutest.Conf{Player: conf})
	s := b.open()
	at := func(port string) fabric.End { return fabric.End{Enclosure: "leaf", Port: port} }
	second, err := s.Open(at("swp2"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Open(at("swp3")); err == nil {
		t.Error("a port without a card is opened")
	}
	if _, err := s.Open(fabric.End{Enclosure: "spine", Port: "swp1"}); err == nil {
		t.Error("a port of no device is opened")
	}
	if n, err := second.Write([]byte("lost")); n != 4 || err != nil {
		t.Errorf("with no QEMU: %d, %v", n, err)
	}

	frames := make(chan string)
	read := func(c io.Reader) {
		buf := make([]byte, 2048)
		for {
			n, err := c.Read(buf)
			if err != nil {
				frames <- err.Error()
				return
			}
			frames <- string(buf[:n])
		}
	}
	next := func(want string) {
		t.Helper()
		select {
		case got := <-frames:
			if got != want {
				t.Errorf("read %q, want %q", got, want)
			}
		case <-time.After(qemutest.Failsafe):
			t.Fatalf("no %q", want)
		}
	}
	go read(second)
	p := b.start()
	check(t, commands(p), down0, cont) // swp2 has its carrier from the start
	_, _ = second.Write([]byte("ping"))
	next("1ping")

	first, err := s.Open(at("swp1"))
	if err != nil {
		t.Fatal(err)
	}
	check(t, commands(p), up0)
	_, _ = first.Write(bytes.Repeat([]byte("x"), 1000))
	buf := make([]byte, 2048)
	if n, err := first.Read(buf); n != 1001 || buf[0] != '0' || err != nil {
		t.Errorf("%d, %v", n, err)
	}

	// A Read that waits is ended by Close, and the port is there for the next.
	go func() { _, err := first.Read(buf); frames <- err.Error() }()
	for reading := &first.(*link).reading; reading.TryLock(); runtime.Gosched() {
		reading.Unlock() // until the Read holds it
	}
	if err := first.Close(); err != nil {
		t.Error(err)
	}
	next(net.ErrClosed.Error())
	check(t, commands(p), down0)
	if err := first.Close(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("closed twice: %v", err)
	}
	if _, err := first.Write(buf[:1]); !errors.Is(err, net.ErrClosed) {
		t.Errorf("written once closed: %v", err)
	}
	again, err := s.Open(at("swp1"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = again.Write([]byte("again"))
	if n, err := again.Read(buf); string(buf[:n]) != "0again" || err != nil {
		t.Errorf("%q, %v", buf[:n], err)
	}

	// The link of an open port outlives a QEMU, and its reader does not notice.
	s.Power("leaf", false, 1)
	gone(t, p)
	_, _ = second.Write([]byte("lost"))
	s.Power("leaf", true, 2)
	p = b.program.Next()
	b.settle()
	check(t, commands(p), cont)
	_, _ = second.Write([]byte("pong"))
	next("1pong")

	if err := s.Close(); err != nil {
		t.Error(err)
	}
	next(net.ErrClosed.Error())
	gone(t, p)
}

// What a device sent while its port had no cable is not what the next cable gets, and a device that goes on sending does not
// hold up who plugs one in.
func TestACableGetsNothingThatWasSentBeforeIt(t *testing.T) {
	b := newBench(t)
	s := b.open()
	p := b.start()
	old := make([]string, 20)
	for i := range old {
		old[i] = "old " + strconv.Itoa(i)
	}
	swp1 := fabric.End{Enclosure: "leaf", Port: "swp1"}
	buf := make([]byte, 2048)
	for range 2 { // the first cable, and one that is plugged in again
		p.Tell(map[string]any{"frames": old})
		p.Heard()
		l, err := s.Open(swp1)
		if err != nil {
			t.Fatal(err)
		}
		p.Tell(map[string]any{"frames": []string{"new"}})
		p.Heard()
		if n, err := l.Read(buf); string(buf[:n]) != "new" || err != nil {
			t.Fatalf("read %q, %v", buf[:n], err)
		}
		if err := l.Close(); err != nil {
			t.Fatal(err)
		}
	}
	p.Tell(map[string]any{"endless": true})
	p.Heard()
	l, err := s.Open(swp1)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := l.Read(buf); string(buf[:n]) != "more" || err != nil {
		t.Errorf("read %q, %v", buf[:n], err)
	}
}

func TestAResetAndAShutdown(t *testing.T) {
	b := newBench(t)
	s := b.open()
	p := b.start()
	boots := func(n uint64) {
		t.Helper()
		b.await("reset", func(Status) bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.devices["leaf"].resets == n
		})
	}
	// What the guest said before its reset does not count for the boot after it, and half a text neither.
	p.Write("login: log")
	p.GuestReset()
	boots(1)
	p.Write("in:")
	p.Event("SHUTDOWN", `{"guest": false, "reason": "host-qmp-quit"}`)
	p.Event("STOP", `{}`)
	p.Heard()
	if st, _ := s.Status("leaf"); st.State != Booting {
		t.Fatalf("after the reset: %+v", st)
	}
	p.GuestShutdown()
	b.state(Halted)
	if s.Dark("leaf") != "halted" {
		t.Errorf("dark for %q", s.Dark("leaf"))
	}
	p.Write("login:") // a halted guest says nothing that counts
	p.GuestReset()
	boots(2)
	b.state(Booting)
	p.Write("login:")
	b.state(Ready)
	p.GuestReset()
	boots(3)
	b.state(Booting)
}

func TestWhatCountsForNothing(t *testing.T) {
	b := newBench(t)
	s := b.open()
	b.start()
	d := s.devices["leaf"]
	s.mu.Lock()
	old := d.run
	s.mu.Unlock()
	is := func(what string, want State) {
		t.Helper()
		if st, _ := s.Status("leaf"); st.State != want {
			t.Errorf("%s: %+v", what, st)
		}
	}
	shutdown := func(r *run, guest string) {
		s.event(d, r, qmp.Event{Name: "SHUTDOWN", Data: []byte(`{"guest":` + guest + `}`)})
	}
	shutdown(old, "false")
	is("a shutdown that is not the guest's", Booting)
	shutdown(old, "true")
	s.output(d, old, []byte("login:"))
	is("a text of a halted guest", Halted)

	s.Power("leaf", true, 2)
	b.program.Next()
	b.settle()
	// What the QEMU before says comes late.
	shutdown(old, "true")
	is("its shutdown", Booting)
	s.output(d, old, []byte("login:"))
	is("its console", Booting)
	s.fail(d, old, "late", nil)
	is("its end", Booting)
}

func TestAReadyThatIsEmpty(t *testing.T) {
	b := newBench(t)
	b.c.Machines[0].File.Ready = ""
	s := b.open()
	p := b.start()
	b.state(Ready)
	p.GuestReset()
	b.await("reset", func(Status) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.devices["leaf"].resets == 1
	})
	if st, _ := s.Status("leaf"); st.State != Ready {
		t.Errorf("%+v", st)
	}
}

func TestNotReadyInTime(t *testing.T) {
	b := newBench(t)
	b.c.Machines[0].File.ReadyWithin.Duration = time.Hour
	s := b.open()
	p := b.start()
	late := func(s Status) bool { return s.Late }
	b.clock.Ring(t, time.Hour)
	if st := b.await("late", late); st.State != Booting {
		t.Errorf("%+v", st)
	}
	if !strings.Contains(b.log.String(), "not ready in time") || !strings.Contains(b.log.String(), "login:") {
		t.Error(b.log)
	}
	p.Write("login:")
	if st := b.state(Ready); st.Late {
		t.Errorf("%+v", st)
	}
	// Each boot has the whole time.
	p.GuestReset()
	b.state(Booting)
	b.clock.AwaitArms(t, time.Hour, 2)
	if st, _ := s.Status("leaf"); st.Late {
		t.Errorf("%+v", st)
	}
	b.clock.Ring(t, time.Hour)
	b.await("late again", late)
}

// timed counts the timers of one length that were made.
type timed struct {
	clock.Clock
	of   time.Duration
	made atomic.Int64
}

func (c *timed) NewTimer(d time.Duration) clock.Timer {
	if d == c.of {
		c.made.Add(1)
	}
	return c.Clock.NewTimer(d)
}

// looked returns once leaf's goroutine has gone on all that was so at the call.
func (b *bench) looked() {
	s := b.set
	d := s.devices["leaf"]
	for range 2 { // it takes the second only once it is done with what it saw at the first
		s.mu.Lock()
		s.signal(d)
		s.mu.Unlock()
		for len(d.wake) > 0 {
			runtime.Gosched()
		}
	}
}

// A guest that restarts again and again before it is ready has one time to be ready in, and not one for each start.
func TestADeviceThatResetsBeforeItIsReadyIsTold(t *testing.T) {
	b := newBench(t)
	b.c.Machines[0].File.ReadyWithin.Duration = time.Hour
	timers := &timed{Clock: b.clock, of: time.Hour}
	b.c.Clock = timers
	s := b.open()
	p := b.start()
	reset := func(n uint64) {
		t.Helper()
		p.GuestReset()
		b.await("reset", func(Status) bool {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.devices["leaf"].resets == n
		})
		b.looked()
	}
	b.clock.AwaitArms(t, time.Hour, 1)
	reset(1)
	if n := timers.made.Load(); n != 1 {
		t.Fatalf("the time began %d times", n)
	}
	b.clock.Ring(t, time.Hour)
	late := func(s Status) bool { return s.Late }
	b.await("late", late)
	reset(2)
	if st, _ := s.Status("leaf"); !st.Late || timers.made.Load() != 1 {
		t.Errorf("after another reset: %+v, %d times", st, timers.made.Load())
	}
	// Power that is another is a device that begins.
	s.Power("leaf", true, 2)
	b.program.Next()
	b.clock.AwaitArms(t, time.Hour, 2)
}

// A QEMU that does not answer holds up who has a cable for a short while and once, and is told of as failed.
func TestAFrozenQEMUDoesNotHoldUpTheCables(t *testing.T) {
	b := newBench(t)
	b.program.Configure(b.program.Path, qemutest.Conf{Hang: "set_link"})
	s := b.open()
	s.devices["leaf"].open = []bool{true, true} // so that none is set at the start
	p := b.start()
	opened := make(chan struct{})
	open := func(port string) {
		l, err := s.Open(fabric.End{Enclosure: "leaf", Port: port})
		if err != nil {
			t.Error(err)
		} else {
			t.Cleanup(func() { _ = l.Close() })
		}
		opened <- struct{}{}
	}
	await := func() {
		t.Helper()
		select {
		case <-opened:
		case <-time.After(qemutest.Failsafe):
			t.Fatal("who plugs a cable in still waits")
		}
	}
	go open("swp1")
	p.Await("set_link")
	b.clock.Ring(t, linkTime)
	await()
	go open("swp2") // nothing more is asked of it
	await()
	if st := b.state(Failed); st.Why != "its QEMU did not answer in time" {
		t.Errorf("%+v", st)
	}
	gone(t, p)
}

// A cable does not wait for a QEMU that is starting, which gets its links all the same.
func TestACableDoesNotWaitForAStart(t *testing.T) {
	b := newBench(t)
	conf, _ := json.Marshal(playerConf{Hold: "cont"})
	b.program.Configure(b.program.Path, qemutest.Conf{Player: conf})
	s := b.open()
	s.Power("leaf", true, 1)
	p := b.program.Next()
	p.Await("cont")
	opened := make(chan io.Closer)
	go func() {
		l, err := s.Open(fabric.End{Enclosure: "leaf", Port: "swp1"})
		if err != nil {
			t.Error(err)
		}
		opened <- l
	}()
	select {
	case l := <-opened:
		t.Cleanup(func() { _ = l.Close() })
	case <-time.After(qemutest.Failsafe):
		t.Fatal("who plugs a cable in waits for the start")
	}
	p.Tell(map[string]any{"answer": true})
	b.settle()
	check(t, commands(p), down0, down1, cont, up0)
}

func TestAQEMUThatFails(t *testing.T) {
	const answer = 10*time.Second - 200*time.Millisecond
	rings := func(ds ...time.Duration) func(*bench) {
		return func(b *bench) {
			for _, d := range ds {
				b.clock.Ring(b.t, d)
			}
		}
	}
	for _, c := range []struct {
		name string
		conf qemutest.Conf
		then func(*bench)
		why  string
	}{
		{name: "dies at once", conf: qemutest.Conf{Die: "no such machine"}, why: "its QEMU ended before it greeted"},
		{name: "never greets", conf: qemutest.Conf{Hang: "greeting"}, then: rings(time.Minute),
			why: "its QEMU did not greet in time"},
		{name: "refuses a link", conf: qemutest.Conf{Refuse: "set_link"}, why: "its QEMU refused set_link"},
		{name: "refuses to run", conf: qemutest.Conf{Refuse: "cont"}, why: "its QEMU refused cont"},
		{name: "answers no more", conf: qemutest.Conf{Hang: "cont"}, then: rings(answer, 200*time.Millisecond),
			why: "its QEMU did not answer in time"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t)
			b.program.Configure(b.program.Path, c.conf)
			s := b.open()
			s.Power("leaf", true, 1)
			var p *qemutest.Proc
			if c.conf.Die == "" {
				p = b.program.Next()
			}
			if c.conf.Hang == "cont" {
				p.Await("cont") // the commands before it have timers of the same length
			}
			if c.then != nil {
				c.then(b)
			}
			if st := b.state(Failed); st.Why != c.why || s.Dark("leaf") != "failed" {
				t.Errorf("%+v, dark for %q", st, s.Dark("leaf"))
			}
			if err := s.Settle(t.Context()); err == nil || err.Error() != "leaf: "+c.why {
				t.Errorf("settle: %v", err)
			}
			if p != nil {
				gone(t, p)
			}
			log := b.log.String()
			if strings.Count(log, "a device failed") != 1 || !strings.Contains(log, c.conf.Die) {
				t.Error(log)
			}
		})
	}
}

func TestAQEMUThatCannotBeRun(t *testing.T) {
	b := newBench(t)
	b.c.Tools.QEMU += "-is-not-there"
	s := b.open()
	s.Power("leaf", true, 1)
	if st := b.state(Failed); st.Why != "its QEMU could not be run" {
		t.Errorf("%+v", st)
	}
	// Off it is no fault any more.
	s.Power("leaf", false, 1)
	b.settle()
	b.state(Off)
}

func TestAFailureWhileItRuns(t *testing.T) {
	for _, c := range []struct {
		name string
		conf qemutest.Conf
		then func(*bench, *qemutest.Proc)
		why  string
	}{
		{name: "dies", then: func(_ *bench, p *qemutest.Proc) { p.Die() }, why: "its QEMU ended"},
		{name: "refuses a link", conf: qemutest.Conf{Refuse: "set_link"}, why: "its QEMU refused set_link",
			then: func(b *bench, _ *qemutest.Proc) {
				l, err := b.set.Open(fabric.End{Enclosure: "leaf", Port: "swp1"})
				if err != nil {
					b.t.Fatal("who opens is not to fail:", err)
				}
				b.t.Cleanup(func() { _ = l.Close() })
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t)
			b.program.Configure(b.program.Path, c.conf)
			// With both ports open, none is set at the start.
			s := b.open()
			if c.conf.Refuse != "" {
				s.devices["leaf"].open = []bool{true, true}
			}
			p := b.start()
			p.Write("login:")
			b.state(Ready)
			c.then(b, p)
			if st := b.state(Failed); st.Why != c.why {
				t.Errorf("%+v", st)
			}
			gone(t, p)
			// It is not started again by itself, and is by power off and on.
			b.program.Configure(b.program.Path, qemutest.Conf{})
			s.Power("leaf", true, 2)
			b.program.Next()
			b.settle()
			b.state(Booting)
		})
	}
}

func TestPowerOffEndsAStart(t *testing.T) {
	for _, hang := range []string{"greeting", "cont"} {
		b := newBench(t)
		b.program.Configure(b.program.Path, qemutest.Conf{Hang: hang})
		s := b.open()
		s.Power("leaf", true, 1)
		p := b.program.Next()
		if hang == "cont" {
			p.Await("cont")
		}
		s.Power("leaf", false, 0)
		if hang == "cont" {
			b.clock.Ring(t, quitTime) // it answers nothing, and so not quit either
		}
		gone(t, p)
		b.state(Off)
		if strings.Contains(b.log.String(), "failed") {
			t.Error(b.log)
		}
	}
}

func TestAQEMUThatDoesNotQuitIsKilled(t *testing.T) {
	b := newBench(t)
	conf, _ := json.Marshal(playerConf{Stubborn: true})
	b.program.Configure(b.program.Path, qemutest.Conf{Player: conf})
	s := b.open()
	p := b.start()
	commands(p)
	s.Power("leaf", false, 0)
	p.Await("quit")
	if !p.Alive() {
		t.Error("it was killed without the time to quit")
	}
	b.clock.Ring(t, quitTime)
	gone(t, p)
}

func TestCloseEndsEveryDevice(t *testing.T) {
	b := newBench(t)
	second := b.c.Machines[0]
	second.Enclosure = "spine"
	b.c.Machines = append(b.c.Machines, second)
	s := b.open()
	s.Power("leaf", true, 1)
	s.Power("spine", true, 1)
	procs := []*qemutest.Proc{b.program.Next(), b.program.Next()}
	b.settle()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range procs {
		if !slices.Contains(p.Sync(), "quit") {
			t.Error("not asked to quit")
		}
		gone(t, p)
	}
	if err := s.Settle(t.Context()); err == nil {
		t.Error("a closed set settles")
	}
}

type panics struct{ slog.Handler }

func (panics) Enabled(context.Context, slog.Level) bool  { return true }
func (panics) Handle(context.Context, slog.Record) error { panic("the log") }

func TestAPanicEndsTheSetAndNotTheProgram(t *testing.T) {
	b := newBench(t)
	b.c.Log = slog.New(panics{})
	s := b.open()
	p := b.start()
	p.Die()
	select {
	case <-s.ctx.Done():
	case <-time.After(qemutest.Failsafe):
		t.Fatal("the set goes on")
	}
	if err := s.Close(); !errors.Is(err, held.ErrPanic) {
		t.Error(err)
	}
}

func TestWhatIsTooMuch(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"too many", func(c *Config) {
			for i := range MaxDevices {
				m := c.Machines[0]
				m.Enclosure = "d" + strconv.Itoa(i)
				c.Machines = append(c.Machines, m)
			}
		}, "33 devices"},
		{"memory", func(c *Config) { c.Tools.Memory = 1<<30 - 1 }, "1024 MiB of memory"},
		{"twice", func(c *Config) { c.Machines = append(c.Machines, c.Machines[0]) }, "twice"},
		{"name", func(c *Config) { c.Machines[0].Enclosure = "a/b" }, "directory"},
		{"above", func(c *Config) { c.Machines[0].Enclosure = ".." }, "directory"},
		{"ports", func(c *Config) { c.Machines[0].Ports = make([]string, maxPorts+1) }, "129 ports"},
		{"e1000", func(c *Config) {
			c.Machines[0].File.Ports.Model, c.Machines[0].Ports = "e1000", make([]string, maxE1000+1)
		}, "113 e1000 port cards"},
		{"a long path", func(c *Config) { c.Consoles = "/" + strings.Repeat("s", unixsocket.MaxPath) },
			"leaf: the console's socket"},
		{"tools", func(c *Config) { c.Machines[0].File.Nested = true }, "leaf: nested"},
	} {
		b := newBench(t)
		c.edit(&b.c)
		for _, err := range []error{b.c.Check(), func() error { _, err := New(t.Context(), b.c); return err }()} {
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: %v", c.name, err)
			}
		}
		if _, err := os.Stat(b.c.Dir); err == nil {
			t.Errorf("%s: a directory was made", c.name)
		}
	}
	b := newBench(t)
	b.c.Tools.Memory = 1 << 30
	b.open()
	if _, err := New(t.Context(), b.c); err == nil || !strings.Contains(err.Error(), b.c.Dir) {
		t.Errorf("the directory twice: %v", err)
	}
}

// A device that failed does not end the wait for one whose QEMU has yet to run its guest.
func TestSettleWaitsForTheOthersOfOneThatFailed(t *testing.T) {
	s := &Set{moved: make(chan struct{}), devices: map[string]*device{
		"a": {on: true, status: Status{State: Failed, Why: "its QEMU ended"}}, "b": {on: true, status: Status{State: Booting}}}}
	if _, waiting, err := s.unsettled(); !waiting || err == nil || err.Error() != "a: its QEMU ended" {
		t.Errorf("waiting %v, %v", waiting, err)
	}
	s.devices["b"].greeted = true
	if _, waiting, _ := s.unsettled(); waiting {
		t.Error("it still waits")
	}
}
