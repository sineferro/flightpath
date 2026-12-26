// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

var quiet = slog.New(slog.DiscardHandler)

// The test binary stands in for ibsim and OpenSM under their names, and is flightpath under its own. Each stand-in tells the test
// who it is over a socket beside it. Then its input goes to the test, and what the test says is its output, until the test
// hangs up.
func TestMain(m *testing.M) {
	switch filepath.Base(os.Args[0]) {
	case "ibsim", "opensm":
		standIn()
	case "flightpath":
		f, src, err := tried(filepath.Dir(os.Args[0]))
		if err == nil {
			var partitions *partition.Subnet
			if partitions, err = f.Partitions(); err == nil {
				err = f.Serve(context.Background(), src, partitions, quiet, func() { fmt.Println("up") })
			}
		}
		fmt.Println(err)
	default:
		os.Exit(m.Run())
	}
}

func standIn() {
	hangups := make(chan os.Signal, 10)
	signal.Notify(hangups, syscall.SIGHUP)
	c, err := net.Dial("unix", filepath.Join(filepath.Dir(os.Args[0]), "socket"))
	if err != nil {
		os.Exit(1)
	}
	cwd, _ := os.Getwd()
	fmt.Fprintf(c, "%s\n%d\n%s\n%s\n%q\n%s\n", filepath.Base(os.Args[0]), os.Getpid(), cwd, strings.Join(os.Args[1:], " "),
		partitionsRead(),
		strings.Join(slices.DeleteFunc(os.Environ(), func(v string) bool { return strings.Contains(v, "\n") }), "\x00"))
	go io.Copy(c, os.Stdin)
	out := &output{}
	go func() {
		for range hangups {
			fmt.Fprintf(c, "SIGHUP, up %t\n%q\n", out.begun.Load(), partitionsRead())
		}
	}()
	io.Copy(out, c)
	os.Exit(3)
}

// partitionsRead is what OpenSM has of the partitions now.
func partitionsRead() []byte {
	i := slices.Index(os.Args, "-P")
	if i < 0 {
		return nil
	}
	b, err := os.ReadFile(os.Args[i+1])
	if err != nil {
		return []byte(err.Error())
	}
	return b
}

// output is a stand-in's standard output.
type output struct{ begun atomic.Bool }

func (o *output) Write(b []byte) (int, error) {
	o.begun.Store(true)
	return os.Stdout.Write(b)
}

type stand struct {
	net.Conn
	*bufio.Reader
	pid                        int
	cwd, args, partitions, env string
}

func (s *stand) Read(b []byte) (int, error) { return s.Reader.Read(b) }

// looks waits until it is told to look, and gives what it has of the partitions then.
func (s *stand) looks(t *testing.T) string {
	t.Helper()
	if line, err := s.ReadString('\n'); line != "SIGHUP, up true\n" {
		t.Fatalf("%q, %v", line, err)
	}
	line, _ := s.ReadString('\n')
	return strings.TrimSuffix(line, "\n")
}

func (s *stand) say(text string) { io.WriteString(s.Conn, text) }

// gone waits until it has ended.
func (s *stand) gone(t *testing.T) {
	t.Helper()
	if _, err := io.Copy(io.Discard, s.Reader); errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("a program does not end")
	}
}

// site is a fabric.Source.
type site struct {
	mu      sync.Mutex
	state   fabric.State
	changed chan struct{}
	read    chan struct{} // closed once the state was read
}

func (s *site) State() (fabric.State, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !closed(s.read) {
		close(s.read)
	}
	return s.state, s.changed
}

// set takes the cables as cabled does, and the enclosures without power.
func (s *site) set(cables []string, dark ...string) {
	state := fabric.State{Links: cabled(cables...), Enclosures: map[string]fabric.Enclosure{}}
	for _, l := range state.Links {
		for _, name := range []string{l.A.Enclosure, l.B.Enclosure} {
			state.Enclosures[name] = fabric.Enclosure{Powered: !slices.Contains(dark, name)}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = state
	close(s.changed)
	s.changed, s.read = make(chan struct{}), make(chan struct{})
}

var triedCables = []string{"a/hca0 leaf/p1", "b/hca0 leaf/p2", "leaf/p3 spine/p1"}

// tried is a fabric on the stand-ins in dir.
func tried(dir string) (*Fabric, *site, error) {
	src := &site{changed: make(chan struct{})}
	src.set(triedCables)
	f, err := New(Config{Ibsim: filepath.Join(dir, "ibsim"), OpenSM: filepath.Join(dir, "opensm"), Umad2sim: os.DevNull,
		Dir: filepath.Join(dir, "fabric"), Speed: "EDR", Manager: fabric.End{Enclosure: "a", Port: "hca0"},
		Adapter: adapterPorts, SwitchPort: switchPorts}, src.state.Links)
	return f, src, err
}

const hangUp = "ends"

// trial is a fabric that is served, and the test's end of its programs.
type trial struct {
	*testing.T
	dir      string
	stands   chan *stand
	src      *site
	f        *Fabric
	parts    *partition.Subnet
	ibsim    *stand
	commands chan string
	refuse   chan string        // what ibsim says to the next command, in place of nothing, or hangUp
	clients  sync.Map           // by the number of its place, the process of each client of ibsim
	late     bool               // OpenSM is no client by itself
	with     func(*Fabric)      // nil for as it is
	asked    chan struct{}      // ibsim was asked for its clients
	paused   chan time.Duration // how long something is waited with, until again
	again    chan time.Time
	slow     chan time.Time // an OpenSM that runs has not brought the fabric up for long
	slowIn   chan time.Duration
	log      strings.Builder // to be read once it is over
	up       chan struct{}
	over     chan error
	cancel   context.CancelFunc
}

func standIns(t *testing.T) *trial {
	dir, err := os.MkdirTemp("", "ib") // short, for the socket's name
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ibsim", "opensm", "flightpath"} {
		if err := os.Symlink(self, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("unix", filepath.Join(dir, "socket"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	tr := &trial{T: t, dir: dir, stands: make(chan *stand),
		commands: make(chan string, 100), refuse: make(chan string, 1),
		asked: make(chan struct{}, 1), paused: make(chan time.Duration), again: make(chan time.Time), slow: make(chan time.Time),
		slowIn: make(chan time.Duration, 100),
		up:     make(chan struct{}, 2), over: make(chan error, 1)}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(standin.Limit))
			s := &stand{Conn: c, Reader: bufio.NewReader(c)}
			line := func() string { text, _ := s.ReadString('\n'); return strings.TrimSuffix(text, "\n") }
			name := line()
			fmt.Sscan(line(), &s.pid)
			s.cwd, s.args, s.partitions, s.env = line(), line(), line(), line()
			t.Cleanup(func() { c.Close() })
			if name == "ibsim" {
				tr.ibsim = s
				go tr.simulate(s)
				continue
			}
			if !tr.late {
				tr.clients.Store("4", s.pid)
			}
			tr.stands <- s
		}
	}()
	return tr
}

// simulatorGone waits until ibsim has ended.
func (tr *trial) simulatorGone() {
	for range tr.commands {
	}
}

// simulate answers as ibsim does. That it was asked for its clients is not among the commands, as that may be any
// number of times.
func (tr *trial) simulate(s *stand) {
	s.say("Network simulator ready.\n" + prompt)
	for {
		line, err := s.ReadString('\n')
		if err != nil {
			if errors.Is(err, os.ErrDeadlineExceeded) {
				tr.Error("ibsim does not end")
			}
			close(tr.commands)
			return
		}
		line = strings.TrimSpace(line)
		if line == "Attached" {
			tr.clients.Range(func(place, pid any) bool {
				s.say(fmt.Sprintf("Client %s: pid %d connected at \"x\"\n", place, pid))
				return true
			})
			s.say(prompt)
			select {
			case tr.asked <- struct{}{}:
			default:
			}
			continue
		}
		if strings.HasPrefix(line, "Dump ") && len(tr.refuse) == 0 {
			i := slices.IndexFunc(tr.f.topology.nodes, func(n *node) bool { return line == fmt.Sprintf("Dump %q", n.id()) })
			n := tr.f.topology.nodes[i]
			s.say(dumped(n, fmt.Sprintf("\"S\"[1]\t lid %d lmc 0 smlid 1  4x 100G Active/LinkUp", lidOf(n.guid))) + prompt)
			continue
		}
		if place, ok := strings.CutPrefix(line, "X "); ok {
			tr.clients.Delete(place)
		}
		tr.commands <- line
		select {
		case text := <-tr.refuse:
			if text == hangUp {
				s.Close()
				continue
			}
			s.say(text)
		default:
		}
		s.say(prompt)
	}
}

// serve begins with a site.
func serve(t *testing.T, cables []string, dark ...string) *trial {
	return standIns(t).serve(cables, dark...)
}

func (tr *trial) serve(cables []string, dark ...string) *trial {
	t := tr.T
	var err error
	if tr.f, tr.src, err = tried(tr.dir); err != nil {
		t.Fatal(err)
	}
	if tr.with != nil {
		tr.with(tr.f)
	}
	tr.f.after = func(d time.Duration) <-chan time.Time {
		switch d {
		case lookSoon, tellEvery, settleAfter:
			return time.After(d)
		}
		if d >= upIn && d%upIn == 0 {
			tr.slowIn <- d
			return tr.slow
		}
		select {
		case tr.paused <- d:
		case <-t.Context().Done():
		}
		return tr.again
	}
	tr.src.set(cables, dark...)
	tr.parts = partitionsOf(t, tr.f)
	ctx, cancel := context.WithCancel(context.Background())
	tr.cancel = cancel
	over := make(chan struct{})
	go func() {
		defer close(over)
		tr.over <- tr.f.Serve(ctx, tr.src, tr.parts, slog.New(slog.NewTextHandler(&tr.log, nil)), func() { tr.up <- struct{}{} })
	}()
	t.Cleanup(func() { cancel(); standin.Wait(t, "its end", over) })
	tr.told("")
	return tr
}

func partitionsOf(t *testing.T, f *Fabric) *partition.Subnet {
	t.Helper()
	s, err := f.Partitions()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// told waits for commands at ibsim, with node names in place of ids.
func (tr *trial) told(want ...string) {
	tr.Helper()
	for _, w := range want {
		got := standin.Wait(tr, "ibsim is told "+w, tr.commands)
		for _, n := range tr.f.topology.nodes {
			got = strings.ReplaceAll(got, n.id(), n.name)
		}
		if got != w {
			tr.Fatalf("ibsim was told %q; want %q", got, w)
		}
	}
}

func (tr *trial) opensm() *stand {
	tr.Helper()
	select {
	case s := <-tr.stands:
		return s
	case err := <-tr.over:
		tr.over <- nil
		tr.Fatal(err)
	case <-time.After(standin.Limit):
		tr.Fatal("OpenSM is not started")
	}
	return nil
}

func (tr *trial) isUp() {
	tr.Helper()
	select {
	case <-tr.up:
	case err := <-tr.over:
		tr.over <- nil
		tr.Fatal(err)
	case <-time.After(standin.Limit):
		tr.Fatal("the fabric does not come up")
	}
}

// ends waits until the fabric is no more served, and gives the error.
func (tr *trial) ends() error {
	tr.Helper()
	return standin.Wait(tr, "the fabric ends", tr.over)
}

// pauses waits until something is waited with, and gives for how long.
func (tr *trial) pauses() time.Duration {
	tr.Helper()
	return standin.Wait(tr, "a pause", tr.paused)
}

func (tr *trial) notUp() {
	tr.Helper()
	select {
	case <-tr.up:
		tr.Fatal("it said that the fabric is up")
	default:
	}
}

func TestServe(t *testing.T) {
	for _, name := range []string{"IBSIM_SERVER_NAME", "IBSIM_SERVER_PORT", "SIM_SET_ISSM"} {
		t.Setenv(name, "x")
	}
	tr := serve(t, []string{"a/hca0 leaf/p1", "b/hca0 leaf/p2 down", "leaf/p3 spine/p1"})
	tr.told(`Unlink "b/hca0"[1]`)
	sm := tr.opensm()
	tr.notUp()
	id, dir := fmt.Sprintf("%016x", guid("a/hca0")), filepath.Join(tr.dir, "fabric")
	want := fmt.Sprintf("-g 0x%016x -F %s/opensm.conf -P %s/partitions.conf -f stdout", guid("a/hca0")+1, dir, dir)
	if sm.args != want {
		t.Errorf("OpenSM was given %s; want %s", sm.args, want)
	}
	if want := "-s " + dir + "/ibsim.net"; tr.ibsim.args != want {
		t.Errorf("ibsim was given %s; want %s", tr.ibsim.args, want)
	}
	socket := "IBSIM_SOCKNAME=" + tr.f.socket
	for _, v := range []string{socket, "LD_PRELOAD=/dev/null", "SIM_HOST=H-" + id, "OSM_CACHE_DIR=" + dir + "/opensm",
		"OSM_TMP_DIR=" + dir + "/opensm"} {
		if !slices.Contains(strings.Split(sm.env, "\x00"), v) {
			t.Errorf("OpenSM has no %s", v)
		}
	}
	for _, env := range []string{sm.env, tr.ibsim.env} {
		if strings.Contains(env, "IBSIM_SERVER_") || strings.Contains(env, "SIM_SET_ISSM") {
			t.Error("a program has what leads it to another ibsim")
		}
	}
	if !slices.Contains(strings.Split(tr.ibsim.env, "\x00"), socket) {
		t.Errorf("ibsim has no %s", socket)
	}
	tr.keeps("TRUE")
	if b, err := os.ReadFile(dir + "/ibsim.net"); err != nil || string(b) != string(tr.f.topology.file("EDR")) {
		t.Errorf("ibsim's topology is\n%s\n%v", b, err)
	}
	sm.say("SUBNET UP\n")
	tr.isUp()

	// Only what is another state than ibsim's is told, and what goes down first.
	tr.src.set([]string{"a/hca0 leaf/p1", "b/hca0 leaf/p2", "leaf/p3 spine/p1 down"})
	tr.told(`Unlink "leaf"[3]`, `ReLink "b/hca0"[1]`)
	tr.src.set([]string{"a/hca0 leaf/p1", "b/hca0 leaf/p2 leaf/p9", "leaf/p3 spine/p1 down"})
	tr.told(`Unlink "b/hca0"[1]`)
	tr.src.set([]string{"a/hca0 leaf/p1", "b/hca0 leaf/p2", "leaf/p3 spine/p1 down"})
	tr.told(`ReLink "b/hca0"[1]`)
	tr.src.set([]string{"a/hca0 leaf/p1 down", "b/hca0 leaf/p2", "leaf/p3 spine/p1"}, "a")
	sm.gone(t)
	left := filepath.Join(sm.cwd, "sys-1")
	if err := os.WriteFile(left, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	tr.told("X 4", `Unlink "a/hca0"[1]`, `ReLink "leaf"[3]`)
	tr.src.set(triedCables)
	tr.told(`ReLink "a/hca0"[1]`)
	again := tr.opensm()
	if _, err := os.Stat(left); err == nil {
		t.Error("what a killed OpenSM left is still there")
	}
	tr.cancel()
	again.gone(t)
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	for line := range tr.commands {
		t.Errorf("ibsim was told %q", line)
	}
	if len(tr.up) > 0 {
		t.Error("it said twice that the fabric is up")
	}
}

// portOf is the GUID of an adapter's port.
func portOf(name string) partition.GUID { return partition.GUID(guid(name) + 1) }

// lidOf is a LID that the stand-in for ibsim gives an adapter's port.
func lidOf(guid uint64) uint16 { return uint16(guid >> 8) }

// Whoever asks for the ports does so beside the changes, and ibsim has one console.
func TestPorts(t *testing.T) {
	tr := serve(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	want := []Port{}
	for _, name := range []string{"a", "b"} {
		want = append(want, Port{End: fabric.End{Enclosure: name, Port: "hca0"}, GUID: portOf(name + "/hca0"),
			System: partition.GUID(guid(name + "/hca0")), LID: lidOf(guid(name + "/hca0")), State: "Active", LinkUp: true})
	}
	slices.SortFunc(want, func(a, b Port) int { return cmp.Compare(a.GUID, b.GUID) })
	var asking sync.WaitGroup
	for range 10 {
		asking.Go(func() {
			if got, err := tr.f.Ports(t.Context()); err != nil || !slices.Equal(got, want) {
				t.Errorf("%+v, %v; want %+v", got, err, want)
			}
		})
	}
	for range 10 {
		tr.src.set([]string{triedCables[0], triedCables[1] + " down", triedCables[2]})
		tr.told(`Unlink "b/hca0"[1]`)
		tr.src.set(triedCables)
		tr.told(`ReLink "b/hca0"[1]`)
	}
	asking.Wait()

	// An ibsim that is gone ends the fabric, and whoever asked is let go with it.
	ctx, cancel := context.WithCancel(t.Context())
	tr.refuse <- hangUp
	asked := make(chan error)
	go func() { _, err := tr.f.Ports(ctx); asked <- err }()
	if err := tr.ends(); err == nil || !strings.Contains(err.Error(), "ibsim ended by itself") {
		t.Error(err)
	}
	tr.over <- nil
	cancel()
	if err := standin.Wait(t, "whoever asked is let go", asked); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	if _, err := tr.f.Ports(ctx); !errors.Is(err, context.Canceled) {
		t.Error("nobody has the fabric, and", err)
	}
}

func TestPortsLeavesNobodyWaiting(t *testing.T) {
	f := &Fabric{asked: make(chan func(*restarter) error)}
	ctx, cancel := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { f.Ports(ctx); close(over) }()
	asks := <-f.asked
	cancel()
	standin.Wait(t, "whoever asked goes", over)
	done := make(chan error, 1)
	go func() { done <- asks(&restarter{Fabric: f, sim: &simulator{topology: &topology{}}}) }()
	if err := standin.Wait(t, "whoever answers does not wait for one who has gone", done); err != nil {
		t.Error(err)
	}
}

func TestServeForgetsTheKilledManager(t *testing.T) {
	tr := serve(t, triedCables)
	tr.opensm()
	tr.src.set(triedCables, "a")
	tr.told("X 4")
}

// One that is stopped would never connect, and is not waited for.
func TestServeEndsAHangingManagerThatIsNoClient(t *testing.T) {
	tr := standIns(t)
	tr.late = true
	tr.serve(triedCables)
	sm := tr.opensm()
	standin.Wait(t, "ibsim is asked", tr.asked) // for those that are gone, before the start
	tr.fails(hang, nil)
	stopped(t, sm.pid, true)
	tr.src.set(triedCables, "a")
	if err := syscall.Kill(sm.pid, syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	if line, err := sm.ReadString('\n'); !strings.HasPrefix(line, "SIGHUP") {
		t.Fatalf("it does not go on: %q, %v", line, err)
	}
	tr.clients.Store("4", sm.pid)
	sm.gone(t)
	tr.told("X 4")
}

func TestServeEndsWhileTheManagerConnects(t *testing.T) {
	tr := standIns(t)
	tr.late = true
	tr.serve(triedCables)
	tr.opensm()
	standin.Wait(t, "ibsim is asked", tr.asked)
	tr.src.set(triedCables, "a")
	standin.Wait(t, "ibsim is asked", tr.asked)
	began := time.Now()
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	if took := time.Since(began); took >= answerIn/2 {
		t.Errorf("it waits %v for a client that nobody needs", took)
	}
}

// ibsim ends if a program is killed while it connects.
func TestServeLetsTheManagerConnect(t *testing.T) {
	tr := standIns(t)
	tr.late = true
	tr.serve(triedCables)
	sm := tr.opensm()
	standin.Wait(t, "ibsim is asked", tr.asked) // for those that are gone, before the start
	tr.src.set(triedCables, "a")
	for range 3 {
		standin.Wait(t, "ibsim is asked", tr.asked)
	}
	if err := syscall.Kill(sm.pid, 0); err != nil {
		t.Error("it was killed before it was a client")
	}
	tr.clients.Store("4", sm.pid)
	sm.gone(t)
	tr.told("X 4")
}

func TestServeMakesRoomForTheManager(t *testing.T) {
	tr := serve(t, triedCables, "a")
	tr.isUp()
	killed := exec.Command("true")
	if err := killed.Run(); err != nil {
		t.Fatal(err)
	}
	tr.clients.Store("2", killed.Process.Pid)
	tr.clients.Store("3", os.Getpid())
	tr.src.set(triedCables)
	tr.told("X 2")
	tr.opensm()
	if len(tr.commands) > 0 {
		t.Errorf("ibsim was told %q", <-tr.commands)
	}
}

func TestServeHasTheManagerLook(t *testing.T) {
	out := []string{triedCables[0], triedCables[1] + " down", triedCables[2]}
	tr := serve(t, triedCables)
	sm := tr.opensm()
	// It is not told before it is up, which would end it.
	tr.src.set(out)
	tr.told(`Unlink "b/hca0"[1]`)
	tr.src.set(triedCables)
	tr.told(`ReLink "b/hca0"[1]`)
	tr.src.set(out)
	tr.told(`Unlink "b/hca0"[1]`)
	sm.say("SUBNET UP\n")
	sm.looks(t)
	// Nor is it where no link moved.
	for range 3 {
		tr.src.set(out)
		standin.Wait(t, "the site is read", tr.src.read)
	}
	tr.src.set(triedCables)
	sm.looks(t)
	tr.src.set(triedCables, "a")
	if rest, _ := io.ReadAll(sm); len(rest) > 0 {
		t.Errorf("nothing moved, and %q", rest)
	}
}

func TestServeTellsTheManagerOfPartitions(t *testing.T) {
	tr := standIns(t)
	port := func(name string) []partition.Member { return []partition.Member{{GUID: portOf(name), Full: true}} }
	add := func(s *partition.Subnet, key partition.PKey, members []partition.Member) {
		t.Helper()
		if err := s.Add(t.Context(), partition.Keyed{Key: key, Members: members}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(when, got string, keys ...partition.PKey) {
		t.Helper()
		var want []partition.Keyed
		for _, key := range keys {
			want = append(want, partition.Keyed{Key: key, Members: port("b/hca0")})
		}
		if want := fmt.Sprintf("%q", partitionsFile(want)); got != want {
			t.Errorf("%s OpenSM has\n%s\nwant\n%s", when, got, want)
		}
	}
	earlier, _, err := tried(tr.dir)
	if err != nil {
		t.Fatal(err)
	}
	before := partitionsOf(t, earlier)
	add(before, 1, port("b/hca0"))
	snapshot := before.Save()
	before.Close()

	tr.serve(triedCables)
	sm := tr.opensm()
	has("at the start", sm.partitions, 1)
	sm.say("SUBNET UP\n")
	tr.isUp() // it had all at its start, so the next look is that of the next change
	add(tr.parts, 2, port("b/hca0"))
	has("after a change", sm.looks(t), 1, 2)
	if err := tr.parts.Remove(t.Context(), 1, []partition.GUID{portOf("b/hca0")}); err != nil {
		t.Fatal(err)
	}
	has("after another change", sm.looks(t), 2)
	if err := tr.parts.Restore(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	has("after a restore", sm.looks(t), 1)

	// It is not told of what is nothing to it.
	add(tr.parts, 1, port("b/hca0"))
	if err := tr.parts.SetQoS(t.Context(), 1, partition.QoS{MTU: 4}); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		tr.src.set(triedCables)
		standin.Wait(t, "the site is read", tr.src.read)
	}
	tr.src.set(triedCables, "a")
	if rest, _ := io.ReadAll(sm); len(rest) > 0 {
		t.Errorf("nothing changed for it, and %q", rest)
	}
	add(tr.parts, 4, port("b/hca0"))
	tr.src.set(triedCables)
	sm = tr.opensm()
	has("after it was dark", sm.partitions, 1, 4)
	add(tr.parts, 5, port("b/hca0"))
	sm.say("SUBNET UP\n")
	has("once it is up again", sm.looks(t), 1, 4, 5)

	for _, foreign := range []uint64{guid("leaf"), guid("leaf") + 1, guid("b/hca0"), guid("c/hca0") + 1} {
		err := tr.parts.Add(t.Context(), partition.Keyed{Key: 6, Members: []partition.Member{{GUID: partition.GUID(foreign)}}})
		if !errors.Is(err, partition.ErrPort) {
			t.Errorf("0x%x is no adapter's port, and %v", foreign, err)
		}
	}
	for key := partition.PKey(6); ; key++ {
		err := tr.parts.Add(t.Context(), partition.Keyed{Key: key, Members: port("a/hca0")})
		if errors.Is(err, partition.ErrFull) && key == 6+63 {
			break
		}
		if err != nil || key > 6+63 {
			t.Fatalf("at the key %d %v", key, err)
		}
	}
}

// keeps is whether OpenSM is to keep the places of P_Keys, by all that it is told.
func (tr *trial) keeps(want string) {
	tr.Helper()
	const others = "subnet_prefix 0xfe80000000000000\nm_key 0x0000000000000000\n" +
		"sm_key 0x0000000000000001\nsa_key 0x0000000000000001\n" +
		"routing_engine minhop\nqos FALSE\n"
	want = "keep_pkey_indexes " + want + "\n" + others
	if b, err := os.ReadFile(tr.f.optionsPath()); err != nil || string(b) != want {
		tr.Errorf("OpenSM's options are\n%s\n%v, want\n%s", b, err, want)
	}
}

// Each of the partitions takes a place in the table of b's port for good, until an OpenSM gives them new ones.
func TestServeRenewsThePlacesOfKeys(t *testing.T) {
	const wayOut = 1 // of the cables: b's
	cut := slices.Clone(triedCables)
	cut[wayOut] += " down"
	tr := serve(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	port := []partition.Member{{GUID: portOf("b/hca0"), Full: true}}
	one := func(key partition.PKey) string {
		return fmt.Sprintf("%q", partitionsFile([]partition.Keyed{{Key: key, Members: port}}))
	}
	next := partition.PKey(1)
	change := func(sm *stand) {
		t.Helper()
		if err := tr.parts.Add(t.Context(), partition.Keyed{Key: next, Members: port}); err != nil {
			t.Fatal(err)
		}
		if sm != nil {
			sm.looks(t)
		}
	}
	forget := func(sm *stand) {
		t.Helper()
		if err := tr.parts.Remove(t.Context(), next, []partition.GUID{port[0].GUID}); err != nil {
			t.Fatal(err)
		}
		sm.looks(t)
		next++
	}
	// The port loses its way first, and an OpenSM that does not reach it is of no use.
	for range cardKeys - 1 {
		change(sm)
		forget(sm)
	}
	tr.src.set(cut)
	tr.told(`Unlink "b/hca0"[1]`)
	sm.looks(t)
	change(sm)
	tr.src.set(triedCables)
	tr.told(`ReLink "b/hca0"[1]`)
	sm.gone(t)
	tr.told("X 4")

	sm = tr.opensm()
	tr.keeps("FALSE")
	if sm.partitions != one(next) {
		t.Errorf("the one that gives places has\n%s\nwant\n%s", sm.partitions, one(next))
	}
	// It ends before it is done, and so the next one is for the same.
	sm.Close()
	tr.told("X 4")
	tr.pauses()
	tr.again <- time.Time{}
	sm = tr.opensm()
	tr.keeps("FALSE")
	before := next
	next = 1000
	change(nil) // which waits for the next one
	tr.src.set(triedCables)
	standin.Wait(t, "the site is read", tr.src.read)
	if b, err := os.ReadFile(tr.f.partitionsPath()); err != nil || fmt.Sprintf("%q", b) != one(before) {
		t.Errorf("the one that gives places may read\n%s\n%v", b, err)
	}
	sm.say("SUBNET UP\n")
	if rest, _ := io.ReadAll(sm); len(rest) > 0 {
		t.Errorf("the one that gives places is told %q", rest)
	}
	tr.told("X 4")

	sm = tr.opensm()
	tr.keeps("TRUE")
	want := fmt.Sprintf("%q", partitionsFile([]partition.Keyed{{Key: before, Members: port}, {Key: next, Members: port}}))
	if sm.partitions != want {
		t.Errorf("its successor has\n%s\nwant\n%s", sm.partitions, want)
	}
	// All places are free again but for these.
	sm.say("SUBNET UP\n")
	forget(sm)
	for range cardKeys - 4 {
		change(sm)
		forget(sm)
	}
	change(nil)
	sm.looks(t)
	if err := tr.f.Managed(); err != nil {
		t.Error(err)
	}
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
}

func TestServeWritesPartitionsAgain(t *testing.T) {
	tr := serve(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	inTheWay := tr.f.partitionsPath() + ".new"
	if err := os.Mkdir(inTheWay, 0o700); err != nil {
		t.Fatal(err)
	}
	p := partition.Keyed{Key: 1, Members: []partition.Member{{GUID: portOf("b/hca0")}}}
	if err := tr.parts.Add(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	tr.pauses()
	tr.again <- time.Time{}
	tr.pauses()
	if err := os.Remove(inTheWay); err != nil {
		t.Fatal(err)
	}
	tr.again <- time.Time{}
	if got, want := sm.looks(t), fmt.Sprintf("%q", partitionsFile([]partition.Keyed{p})); got != want {
		t.Errorf("OpenSM has\n%s\nwant\n%s", got, want)
	}
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	if said := tr.log.String(); strings.Count(said, "level=ERROR") != 1 || !strings.Contains(said, "partitions.conf.new") {
		t.Errorf("it logged %q", said)
	}
}

func TestServeNeedsPartitionsToBegin(t *testing.T) {
	tr := standIns(t)
	if err := os.MkdirAll(filepath.Join(tr.dir, "fabric", "partitions.conf.new"), 0o700); err != nil {
		t.Fatal(err)
	}
	tr.serve(triedCables)
	if err := tr.ends(); err == nil || !strings.Contains(err.Error(), "partitions.conf.new") {
		t.Error(err)
	}
}

func TestServeIsUp(t *testing.T) {
	for _, c := range []struct {
		name   string
		cables []string
		dark   []string
	}{
		{"with a dark manager", triedCables, []string{"a"}},
		{"with the manager's cable out", []string{"a/hca0 leaf/p1 down", "b/hca0 leaf/p2", "leaf/p3 spine/p1"}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := serve(t, c.cables, c.dark...)
			if c.dark == nil {
				tr.opensm()
			}
			tr.isUp()
		})
	}
}

func TestServeEndsWithAnError(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(tr *trial, sm *stand)
		says string
	}{
		{"ibsim ends", func(tr *trial, _ *stand) { tr.ibsim.Close() }, "ibsim ended by itself, exit status 3: see "},
		{"ibsim ends at a command", func(tr *trial, _ *stand) {
			tr.refuse <- hangUp
			tr.src.set([]string{triedCables[0], triedCables[1] + " down", triedCables[2]})
		}, "ibsim ended by itself, exit status 3: see "},
		{"OpenSM ends before it is up", func(_ *trial, sm *stand) { sm.say("at first\n\nno port\n\n"); sm.Close() },
			`opensm.log, which says "no port"`},
		{"ibsim refuses", func(tr *trial, _ *stand) {
			tr.refuse <- "# no\n"
			tr.src.set([]string{triedCables[0], triedCables[1] + " down", triedCables[2]})
		}, `refused Unlink "H-`},
		{"ibsim tells no port", func(tr *trial, _ *stand) {
			tr.refuse <- "# no\n"
			go tr.f.Ports(tr.Context())
		}, "ibsim tells of no port"},
		{"another site", func(tr *trial, _ *stand) { tr.src.set(triedCables[:2]) }, errChanged.Error()},
		{"another cable", func(tr *trial, _ *stand) {
			tr.src.set([]string{triedCables[0], triedCables[1], "leaf/p4 spine/p1"})
		}, errChanged.Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := serve(t, triedCables)
			sm := tr.opensm()
			c.do(tr, sm)
			if err := tr.ends(); err == nil || !strings.Contains(err.Error(), c.says) {
				t.Error(err)
			}
			tr.over <- nil
			sm.gone(t)
			tr.simulatorGone()
		})
	}
}

// kill ends OpenSM as a crash does.
func (tr *trial) kill(sm *stand) {
	tr.Helper()
	if err := syscall.Kill(sm.pid, syscall.SIGKILL); err != nil {
		tr.Fatal(err)
	}
	sm.gone(tr.T)
}

// managed waits until the fabric has a manager or not.
func (tr *trial) managed(want error) {
	tr.Helper()
	for began := time.Now(); !errors.Is(tr.f.Managed(), want); {
		if time.Since(began) > standin.Limit {
			tr.Fatalf("it says %v of the manager, want %v", tr.f.Managed(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestServeOutlivesTheManager(t *testing.T) {
	tr := serve(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()

	// It ends in the middle of a change, which is done, and is in force with the next one.
	release, err := tr.parts.Hold(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	changed := make(chan error, 1)
	p := partition.Keyed{Key: 1, Members: []partition.Member{{GUID: portOf("b/hca0")}}}
	go func() { changed <- tr.parts.Add(t.Context(), p) }()
	tr.kill(sm)
	tr.told("X 4")
	if d := tr.pauses(); d != firstPause {
		t.Errorf("it is started again after %v", d)
	}
	tr.managed(ErrManager)
	release()
	if err := standin.Wait(t, "the end of the change", changed); err != nil {
		t.Error(err)
	}
	// Meanwhile the links are the site's, and the ports are listed.
	tr.src.set([]string{triedCables[0], triedCables[1] + " down", triedCables[2]})
	tr.told(`Unlink "b/hca0"[1]`)
	if ports, err := tr.f.Ports(t.Context()); err != nil || len(ports) != 2 {
		t.Error(ports, err)
	}
	if len(tr.stands) > 0 {
		t.Error("it is started before the pause is over")
	}
	tr.again <- time.Time{}
	sm = tr.opensm()
	if want := fmt.Sprintf("%q", partitionsFile([]partition.Keyed{p})); sm.partitions != want {
		t.Errorf("the next one has\n%s\nwant\n%s", sm.partitions, want)
	}
	tr.managed(ErrManager) // it is not up yet
	sm.say("SUBNET UP\n")
	tr.managed(nil)

	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	if said := tr.log.String(); strings.Count(said, "level=ERROR") != 1 || !strings.Contains(said, "signal: killed") ||
		strings.Count(said, "runs again") != 1 {
		t.Errorf("it logged %q", said)
	}
	if len(tr.up) > 0 {
		t.Error("it said twice that the fabric is up")
	}
}

func TestServeTellsOfAManagerThatOnlyRuns(t *testing.T) {
	tr := serve(t, triedCables)
	sm := tr.opensm()
	for i := range 3 {
		if d := standin.Wait(t, "how long it is waited for", tr.slowIn); d != upIn<<i {
			t.Errorf("it is told of after %v more, want %v", d, upIn<<i)
		}
		if i < 2 {
			tr.slow <- time.Time{}
		}
	}
	tr.notUp()
	sm.say("SUBNET UP\n")
	tr.isUp()
	// Without its cable nobody expects more of the next one.
	tr.src.set([]string{triedCables[0] + " down", triedCables[1], triedCables[2]})
	tr.told(`Unlink "a/hca0"[1]`)
	sm.Close()
	tr.told("X 4")
	tr.pauses()
	tr.again <- time.Time{}
	tr.opensm()
	tr.slow <- time.Time{}
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	if said := tr.log.String(); strings.Count(said, "has not brought the fabric up yet") != 2 {
		t.Errorf("it logged %s", said)
	}
}

func TestServeWaitsLongerForAManagerThatAlwaysEnds(t *testing.T) {
	tr := serve(t, triedCables)
	sm := tr.opensm()
	sm.say("SUBNET UP\n")
	tr.isUp()
	program := filepath.Join(tr.dir, "opensm")
	for i, want := range []time.Duration{1, 2, 4, 8, 16, 30, 30} {
		if i < 5 {
			sm.Close()
			tr.told("X 4")
		}
		if d := tr.pauses(); d != want*time.Second {
			t.Errorf("pause %d is %v", i, d)
		}
		if i == 4 { // from now on it cannot even be started
			if err := os.Remove(program); err != nil {
				t.Fatal(err)
			}
		}
		if i < 6 {
			tr.again <- time.Time{}
		}
		if i < 4 {
			sm = tr.opensm()
		}
	}
	// Power that goes and comes back starts it at once, and forgets the pauses.
	tr.src.set(triedCables, "a")
	standin.Wait(t, "the site is read", tr.src.read)
	tr.managed(nil)
	if err := os.Symlink(filepath.Join(tr.dir, "ibsim"), program); err != nil {
		t.Fatal(err)
	}
	tr.src.set(triedCables)
	sm = tr.opensm()
	sm.say("SUBNET UP\n")
	sm.Close()
	if d := tr.pauses(); d != firstPause {
		t.Errorf("after the power it is %v", d)
	}
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	// Once for each way that it ended, and once after the power.
	if said := tr.log.String(); strings.Count(said, "level=ERROR") != 3 || !strings.Contains(said, "exit status 3") ||
		!strings.Contains(said, "no such file") {
		t.Errorf("it logged %s", said)
	}
}

// With the manager's cable out nothing says that OpenSM works but that it runs for long.
func TestServeTellsOnceOfAManagerThatOnlyEnds(t *testing.T) {
	tr := serve(t, []string{triedCables[0] + " down", triedCables[1], triedCables[2]})
	tr.told(`Unlink "a/hca0"[1]`)
	sm := tr.opensm()
	tr.isUp()
	for range 3 {
		sm.Close()
		tr.told("X 4")
		tr.pauses()
		tr.again <- time.Time{}
		sm = tr.opensm()
		tr.does(func(f *Fabric) error { return f.Settle(standin.Context(t)) }, nil)
		tr.managed(ErrManager)
	}
	tr.slow <- time.Time{}
	tr.managed(nil)
	tr.cancel()
	if err := tr.ends(); err != nil {
		t.Error(err)
	}
	said := tr.log.String()
	if ends, runs := strings.Count(said, "level=ERROR"), strings.Count(said, "runs again"); ends != 1 || runs != 1 {
		t.Errorf("it says %d times that it ended, and %d times that it runs again", ends, runs)
	}
}

func TestPauseAfter(t *testing.T) {
	for _, c := range []struct{ last, ran, want time.Duration }{
		{0, 0, firstPause},
		{0, time.Hour, firstPause},
		{firstPause, longestPause, 2 * firstPause},
		{longestPause, time.Second, longestPause},
		{longestPause, longestPause + 1, firstPause},
	} {
		if got := pauseAfter(c.last, c.ran); got != c.want {
			t.Errorf("after %v and a run of %v it is %v, want %v", c.last, c.ran, got, c.want)
		}
	}
}

func TestServeStartsNothing(t *testing.T) {
	tr := serve(t, triedCables, "a")
	tr.isUp()
	_, err := tr.f.Partitions()
	if err == nil || !strings.Contains(err.Error(), "another process has the directory "+tr.f.Dir) {
		t.Error(err)
	}
	f, src, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	err = f.Serve(t.Context(), src, partitionsOf(t, f), quiet, nil)
	if err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Error("there is no ibsim, and", err)
	}
	c := f.Config
	c.Umad2sim = "/nowhere/lib.so"
	if _, err := New(c, src.state.Links); err == nil || !strings.Contains(err.Error(), "/nowhere/lib.so") {
		t.Error(err)
	}
	for _, path := range []string{"/a b/lib.so", "/a:b/lib.so"} {
		c.Umad2sim = filepath.Join(t.TempDir(), path)
		if err := os.MkdirAll(c.Umad2sim, 0o700); err != nil {
			t.Fatal(err)
		}
		if _, err := New(c, src.state.Links); err == nil || !strings.Contains(err.Error(), "a space or a colon") {
			t.Error(err)
		}
	}
	for _, port := range []string{"hca1", "p1", "p3"} {
		c := f.Config
		c.Manager = fabric.End{Enclosure: "leaf", Port: port}
		if _, err := New(c, src.state.Links); err == nil || !strings.Contains(err.Error(), "leaf/"+port) {
			t.Error(err)
		}
	}
}

func TestNewFindsAProgramInPATH(t *testing.T) {
	dir := standIns(t).dir
	t.Setenv("PATH", dir)
	f, src, err := tried(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := f.Config
	c.Ibsim, c.OpenSM, c.SAQuery = "ibsim", "opensm", "flightpath"
	f, err = New(c, src.state.Links)
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"ibsim": f.Ibsim, "opensm": f.OpenSM, "flightpath": f.SAQuery} {
		if want := filepath.Join(dir, name); path != want {
			t.Errorf("%s is %s, want %s", name, path, want)
		}
	}
	t.Chdir(dir)
	c.Ibsim = "./ibsim"
	if f, err := New(c, src.state.Links); err != nil || f.Ibsim != filepath.Join(dir, "ibsim") {
		t.Error("a path is of the working directory:", err)
	}
	c.Ibsim = "ibsim"
	t.Setenv("PATH", t.TempDir())
	if _, err := New(c, src.state.Links); !errors.Is(err, exec.ErrNotFound) {
		t.Error("it is in the working directory alone, and", err)
	}
}

func TestNewNeedsASpeedOfIbsims(t *testing.T) {
	f, src, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, speed := range []string{"XDR", "ndr", ""} {
		c := f.Config
		c.Speed = speed
		if _, err := New(c, src.state.Links); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", speed)) {
			t.Errorf("%q: %v", speed, err)
		}
	}
}

// A network that fails is started again and again.
func TestAnIbsimThatIsNotThereLeavesNothingOpen(t *testing.T) {
	f, src, err := tried(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parts := partitionsOf(t, f)
	open := func() (all []string) {
		files, err := os.ReadDir("/proc/self/fd")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			to, err := os.Readlink("/proc/self/fd/" + file.Name())
			if err == nil && (strings.HasPrefix(to, "pipe:") || strings.HasPrefix(to, f.Dir)) {
				all = append(all, to)
			}
		}
		return all
	}
	before := open()
	if err := f.Serve(t.Context(), src, parts, quiet, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	for _, file := range open() {
		if !slices.Contains(before, file) {
			t.Error("it leaves open", file)
		}
	}
}

func TestProgramsEndWithFlightpath(t *testing.T) {
	tr := standIns(t)
	cmd := exec.Command(filepath.Join(tr.dir, "flightpath"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	sm := standin.Wait(t, "OpenSM is started", tr.stands)
	for _, pid := range []int{tr.ibsim.pid, sm.pid} {
		if group, err := syscall.Getpgid(pid); err != nil || group != pid {
			t.Errorf("a Ctrl-C reaches a program itself: group %d of %d, %v", group, pid, err)
		}
	}
	cmd.Process.Kill()
	cmd.Wait()
	sm.gone(t)
	tr.simulatorGone()
}

// The kernel ends a program with the thread that started it, and threads come and go.
func TestProgramsOutliveOtherThreads(t *testing.T) {
	l, err := newLog(filepath.Join(t.TempDir(), "log"), newGroup(t))
	if err != nil {
		t.Fatal(err)
	}
	// A thread ends with a goroutine that is locked to it. So many at once take every idle one.
	churn := func() {
		var together, over sync.WaitGroup
		together.Add(50)
		for range 50 {
			over.Go(func() {
				runtime.LockOSThread()
				together.Done()
				together.Wait()
			})
		}
		over.Wait()
	}
	var programs []*program
	for range 50 {
		var starts sync.WaitGroup
		starts.Go(churn)
		p, err := run(exec.Command("sleep", "1000"), l)
		if err != nil {
			t.Fatal(err)
		}
		defer p.stop()
		programs = append(programs, p)
		starts.Wait()
	}
	churn()
	for _, p := range programs {
		if err := syscall.Kill(p.cmd.Process.Pid, 0); err != nil || closed(p.done) {
			t.Error("a program ended:", p.cmd.Process.Pid, err)
		}
	}
}
