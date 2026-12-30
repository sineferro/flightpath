// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
)

// network is what is between racks and flightpath, in memory.
type network struct {
	mu   sync.Mutex
	to   *Fabric // nil while none runs
	at   map[netip.AddrPort]*path
	next uint16
	lose func([]byte) bool
}

// path is a rack's socket.
type path struct {
	net.Conn // nil: the rest of it is not for here
	n        *network
	from     netip.AddrPort
	in       chan []byte
	over     chan struct{}
}

func (p *path) Read(b []byte) (int, error) {
	select {
	case d := <-p.in:
		return copy(b, d), nil
	case <-p.over:
		return 0, net.ErrClosed
	}
}

func (p *path) Write(b []byte) (int, error) {
	p.n.mu.Lock()
	to, from := p.n.to, p.from
	passes := to != nil && p.n.at[from] == p && !p.n.lose(b)
	p.n.mu.Unlock()
	if passes {
		to.desk.take(b, from)
	}
	return len(b), nil
}

func (p *path) Close() error { close(p.over); return nil }

// serves has racks come to a fabric from now on, or to none.
func (n *network) serves(f *Fabric) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.to = f; f != nil {
		f.desk.send = func(b []byte, to netip.AddrPort) {
			n.mu.Lock()
			defer n.mu.Unlock()
			if p := n.at[to]; p != nil && !n.lose(b) {
				p.in <- bytes.Clone(b)
			}
		}
	}
}

// moved gives a rack's socket another address, as a NAT does.
func (n *network) moved(p *path) {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.at, p.from)
	n.next++
	p.from = netip.AddrPortFrom(netip.MustParseAddr("192.0.2.1"), n.next)
	n.at[p.from] = p
}

// rack is a Carrier that is served in a bubble.
type rack struct {
	c     *Carrier
	log   await.Output
	paths []*path
	none  atomic.Bool // no port can be opened
	fresh chan func() // each has a card that was opened be one of the lab's
	stop  func()
	slow  atomic.Int64 // what it takes to open a port
}

// fresh has the lab know the cards that racks have opened.
func (l *lab) fresh() {
	for _, r := range l.racks {
		for len(r.fresh) > 0 {
			(<-r.fresh)()
		}
	}
}

// loses says from now on which datagrams are lost.
func (n *network) loses(lose func([]byte) bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.lose = lose
}

func (r *rack) path() *path { return r.paths[len(r.paths)-1] }

func (l *lab) network() *network {
	n := &network{at: map[netip.AddrPort]*path{}, lose: func([]byte) bool { return false }}
	n.serves(l.f)
	return n
}

// rack starts one. Its hosts are among the lab's cards, each by its port with the prefix.
func (l *lab) rack(n *network, prefix string, names ...string) *rack {
	l.Helper()
	r := &rack{fresh: make(chan func(), 99)}
	l.racks = append(l.racks, r)
	var ports []Port
	for _, name := range names {
		ports = append(ports, Port{At: end(name)})
	}
	var err error
	if r.c, err = NewCarrier("", ports, slog.New(slog.NewTextHandler(&r.log, nil))); err != nil {
		l.Fatal(err)
	}
	r.c.dial = func(context.Context) (net.Conn, error) {
		p := &path{n: n, in: make(chan []byte, 1<<12), over: make(chan struct{})}
		n.moved(p)
		r.paths = append(r.paths, p)
		return p, nil
	}
	for _, p := range r.c.ports {
		p.open = func() (conn, error) {
			time.Sleep(time.Duration(r.slow.Load()))
			if r.none.Load() {
				return nil, io.ErrUnexpectedEOF
			}
			c := &card{make(chan []byte), make(chan []byte, 1<<16), make(chan struct{})}
			r.fresh <- func() { l.cards[prefix+p.name] = c }
			return c, nil
		}
	}
	ctx, cancel := context.WithCancel(l.Context())
	over := make(chan error, 1)
	go func() { over <- r.c.Serve(ctx, func() {}) }()
	r.stop = func() {
		if cancel(); <-over != nil {
			l.Error("a rack ends with an error")
		}
	}
	synctest.Wait()
	return r
}

func (l *lab) logged(log *await.Output, text string, times int) {
	l.Helper()
	if got := strings.Count(log.String(), text); got != times {
		l.Errorf("the log has %q %d times, not %d:\n%s", text, got, times, log)
	}
}

const r1, r2 = "rack-1/eth0", "rack-2/eth0"

var twoRacks = []string{"rack-1/eth0 leaf-1/swp1", "leaf-1/swp9 leaf-2/swp9", "rack-2/eth0 leaf-2/swp1",
	"host-c/eth0 leaf-1/swp3"}

// hears fails the test unless a broadcast from one port is all that comes to the other.
func (l *lab) hears(what, from, to string) {
	l.Helper()
	l.got(to)
	l.put(from, frame("all", from[:4]+from[5:6], what))
	if got := l.got(to); !reflect.DeepEqual(got, []string{what}) {
		l.Errorf("%s: %s got %q", what, to, got)
	}
}

func TestRemotePorts(t *testing.T) {
	with(t, twoRacks, func(l *lab) {
		if n := l.neighbours(); n["leaf-1/swp1"].Remote != "not heard yet" || n["leaf-1/swp3"].Remote != "" {
			t.Errorf("before any rack the neighbours are %v", n)
		}
		l.put(c, frame("all", "c", "nobody"))
		n := l.network()
		one := l.rack(n, "", r1)
		defer func() { one.stop() }()
		two := l.rack(n, "", r2)
		defer two.stop()
		pass(time.Second)
		if n := l.neighbours(); n["leaf-1/swp1"] != (Neighbour{}) || n["leaf-2/swp1"] != (Neighbour{}) {
			t.Errorf("with both racks the neighbours are %v", n)
		}
		if got := l.seen(r1); got != "swp1 of leaf-1 to rack-1/eth0" {
			t.Errorf("a rack's host sees %q", got)
		}
		l.expect("what was for nobody", nil)
		l.put(r1, frame("all", "1", "who"))
		l.expect("a broadcast", map[string][]string{r2: {"who"}, c: {"who"}})
		large := strings.Repeat("j", maxFrame-header)
		l.put(r2, frame("1", "2", large))
		l.expect("the longest frame", map[string][]string{r1: {large}})
		l.put(r2, frame("1", "2", large+"j"))
		l.put(r2, frame("1", "2", "")[:header-1])
		l.expect("frames too long and too short", nil)
		l.put(r1, hello("node", 120))
		pass(time.Second)
		if got := l.neighbours()["leaf-1/swp1"].System; got != "node" {
			t.Errorf("the neighbour is %q", got)
		}

		l.site(but(twoRacks, "rack-1/eth0 leaf-1/swp1 out")...)
		if l.open(r1) || !l.open(r2) {
			t.Error("a rack's host sees another link than its own")
		}
		l.put(r1, frame("all", "1", "out"))
		l.put(r2, frame("1", "2", "out"))
		l.expect("with its cable out", map[string][]string{c: {"out"}}) // as nobody knows where 1 is
		one.stop()                                                      // and started anew
		one = l.rack(n, "", r1)
		if pass(time.Second); l.open(r1) {
			t.Error("a rack that is started has a link by a cable that is out")
		}
		l.site(but(twoRacks, "rack-1/eth0 leaf-1/swp1 loss=1")...)
		if !l.open(r1) {
			t.Error("a rack's host does not see that its cable is in")
		}
		l.put(r1, frame("all", "1", "lost"))
		l.put(c, frame("1", "c", "lost"))
		l.expect("with a cable that loses all", map[string][]string{r2: {"lost"}})
		l.site(but(twoRacks, "rack-1/eth0 leaf-1/swp1 delay=2s")...)
		l.put(r1, frame("all", "1", "late"))
		l.expect("at once by a slow cable", nil)
		pass(2 * time.Second)
		l.expect("later", map[string][]string{r2: {"late"}, c: {"late"}})
		l.site(but(twoRacks, "rack-1/eth0 leaf-1/swp1 to=leaf-2/swp7")...)
		if got := l.seen(r1); got != "swp7 of leaf-2 to rack-1/eth0" {
			t.Errorf("with its cable in another port a rack's host sees %q", got)
		}
		l.hears("by another port", r1, c)
	})
}

// A rack that is killed says nothing more, and may be back at another address before anybody has seen that it is gone.
func TestARackThatIsKilled(t *testing.T) {
	with(t, twoRacks, func(l *lab) {
		n := l.network()
		old := l.rack(n, "old ", r1)
		l.hears("from the first", "old "+r1, c)
		old.stop()
		next := l.rack(n, "", r1)
		l.hears("from the next", r1, c)
		l.hears("to the next", c, r1)
		l.put(r1, hello("node", 120))
		l.logged(&l.log, "a port of another computer is joined", 2)
		l.logged(&l.log, "two have the same port", 0)

		next.stop()
		pass(silence * time.Second)
		l.logged(&l.log, "is silent", 0)
		pass(2 * time.Second)
		if got := l.neighbours()["leaf-1/swp1"]; got.Remote != "silent" || got.System != "node" {
			t.Errorf("a rack that is gone is %+v", got)
		}
		n.loses(func([]byte) bool { t.Error("something is sent to a rack that is gone"); return true })
		l.put(c, frame("all", "c", "nobody"))
		n.loses(func([]byte) bool { return false })
		pass(time.Minute)
		l.logged(&l.log, "a port of another computer is silent", 1)
		last := l.rack(n, "", r1)
		defer last.stop()
		l.hears("to the last", c, r1)
		pass(time.Second)
		if got := l.neighbours()["leaf-1/swp1"].Remote; got != "" {
			t.Errorf("a rack that is back is %q", got)
		}
		l.logged(&l.log, "is heard again", 0)
	})
}

func TestARackThatIsNotHeardForAWhile(t *testing.T) {
	with(t, twoRacks, func(l *lab) {
		n := l.network()
		r := l.rack(n, "", r1)
		defer r.stop()
		n.moved(r.path()) // by a NAT, which nobody is told
		pass(time.Second)
		l.hears("after a NAT", c, r1)
		l.logged(&l.log, "is joined", 1)

		n.loses(func([]byte) bool { return true })
		pass(10 * time.Second)
		l.logged(&l.log, "is silent", 1)
		l.logged(&r.log, "flightpath is silent", 1)
		if l.open(r1) {
			t.Error("there is a link to a flightpath that is silent")
		}
		pass(time.Minute)
		if len(r.paths) < 5 || len(r.paths) > 12 {
			t.Errorf("it looked for flightpath %d times", len(r.paths))
		}
		l.logged(&r.log, "flightpath is silent", 1)
		n.loses(func([]byte) bool { return false })
		pass(silence * time.Second)
		l.hears("after the silence", c, r1)
		l.logged(&l.log, "is heard again", 1)
		l.logged(&l.log, "is joined", 1)
		l.logged(&r.log, "flightpath answers", 2)
	})
}

func TestTwoRacksWithOnePort(t *testing.T) {
	with(t, twoRacks, func(l *lab) {
		n := l.network()
		first := l.rack(n, "first ", r1)
		defer first.stop()
		second := l.rack(n, "", r1)
		pass(30 * time.Second)
		l.hears("from the second", r1, c)
		l.hears("to the second", c, r1)
		n.loses(func(b []byte) bool {
			if tunnel.Kind(b[3]) == tunnel.Part {
				t.Error("a rack sends frames of a port that it was refused")
			}
			return false
		})
		if l.open("first " + r1) {
			t.Error("a port that is another's has a link")
		}
		l.put("first "+r1, frame("all", "f", "refused"))
		n.loses(func([]byte) bool { return false })
		l.expect("from the first", nil)
		l.logged(&l.log, "two have the same port", 1)
		l.logged(&first.log, "as another that came later has it", 1)
		l.logged(&second.log, "refuses", 0)
		second.stop()
		pass(10 * time.Second)
		l.hears("when the second is gone", "first "+r1, c)
	})
}

func TestFlightpathIsStartedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, twoRacks...)
		n := l.network()
		n.serves(nil)
		r := l.rack(n, "", r1, r2) // which is before any flightpath
		defer r.stop()
		pass(20 * time.Second)
		l.logged(&r.log, "flightpath is silent", 1)
		n.serves(l.f)
		l.serve()
		pass(silence * time.Second)
		l.hears("a rack that was first", r1, r2)
		l.stop()
		n.serves(nil)

		again := newLab(t, twoRacks...)
		again.cards, again.racks = l.cards, l.racks
		n.serves(again.f)
		again.serve()
		defer again.stop()
		pass(time.Second)
		again.hears("the next flightpath", r1, r2)
		l.logged(&r.log, "a port is joined", 2)
	})
}

func TestAPortThatNoCableEndsAt(t *testing.T) {
	with(t, twoRacks[1:], func(l *lab) {
		r := l.rack(l.network(), "", r1)
		defer r.stop()
		pass(10 * time.Second)
		l.logged(&l.log, "a port of another computer is refused", 1)
		l.logged(&r.log, "flightpath refuses a port, as no cable ends at it", 1)
		l.site(twoRacks...)
		pass(time.Second)
		l.hears("with a cable", r1, c)
		l.logged(&r.log, "a port is joined", 1)
	})
}

func TestADatagramIsLost(t *testing.T) {
	with(t, twoRacks, func(l *lab) {
		n := l.network()
		r := l.rack(n, "", r1)
		defer r.stop()
		for _, ports := range [][2]string{{r1, c}, {c, r1}} {
			left := 2
			n.loses(func(b []byte) bool {
				if tunnel.Kind(b[3]) == tunnel.Part {
					left--
				}
				return left == 0
			})
			l.put(ports[0], frame("all", "x", strings.Repeat("l", 9000)))
			l.expect("a frame that lost a part", nil)
			l.hears("the next", ports[0], ports[1])
		}
	})
}

func TestATapThatIsRemoved(t *testing.T) {
	with(t, twoRacks, func(l *lab) {
		n := l.network()
		r := l.rack(n, "", r1, r2)
		defer r.stop()
		l.fresh()
		r.none.Store(true)
		close(l.cards[r1].in)
		delete(l.cards, r1)
		pass(10 * time.Second)
		l.logged(&r.log, "no more frames come from a host's port", 1)
		l.logged(&r.log, "a host's port cannot be opened", 1)
		if n := l.neighbours(); n["leaf-1/swp1"].Remote != "silent" || n["leaf-2/swp1"].Remote != "" {
			t.Errorf("the neighbours are %v", n)
		}
		r.none.Store(false)
		pass(time.Second)
		l.hears("a tap that is back", c, r1)
	})
	with(t, twoRacks, func(l *lab) { // with no other port the rack hears nothing from flightpath, as it says no hello
		r := l.rack(l.network(), "", r1)
		defer r.stop()
		l.fresh()
		r.none.Store(true)
		close(l.cards[r1].in)
		delete(l.cards, r1)
		pass(20 * time.Second)
		l.logged(&r.log, "a host's port cannot be opened", 1)
		r.none.Store(false)
		pass(2 * time.Second)
		l.hears("the only tap, back", c, r1)
	})
}

// Whoever reads that a port is joined may send at once.
func TestAPortIsJoinedOnceItIsOpen(t *testing.T) {
	with(t, but(twoRacks, "rack-1/eth0 leaf-1/swp1 out"), func(l *lab) {
		n := l.network()
		n.loses(func([]byte) bool { return true })
		r := l.rack(n, "", r1)
		defer r.stop()
		r.slow.Store(int64(300 * time.Millisecond))
		l.site(twoRacks...)
		n.loses(func([]byte) bool { return false })
		pass(1100 * time.Millisecond)
		if l.open(r1) {
			t.Fatal("the port is open already")
		}
		l.logged(&r.log, "a port is joined", 0)
		pass(time.Second)
		l.logged(&r.log, "a port is joined", 1)
		l.hears("a port that is joined", c, r1)
	})
}

func TestACarrierWithoutItsPort(t *testing.T) {
	ports := []Port{{At: end("a/x"), Tap: "no-tap"}, {At: end("b/x"), Sockets: strings.Repeat("s", 200)}}
	c, err := NewCarrier("192.0.2.1:9", ports, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	err = c.Serve(t.Context(), func() { t.Error("it began") })
	if err == nil || !strings.Contains(err.Error(), "a/x: ") || !strings.Contains(err.Error(), "b/x: ") {
		t.Errorf("got %v", err)
	}
	if _, err := NewCarrier("", []Port{{At: end("a/x")}, {At: end("a/x")}}, nil); err == nil {
		t.Error("it took a port twice")
	}
}

func TestParsePort(t *testing.T) {
	if at, name, err := ParsePort("node-1/a/b=x=y"); err != nil || at != end("node-1/a/b") || name != "x=y" {
		t.Errorf("got %v, %q, %v", at, name, err)
	}
	for text, want := range map[string]string{"a=x": "is not", "/b=x": "is not", "a/=x": "is not", "a/b": "is not",
		"node-%n/b=x": "only one port", strings.Repeat("n", tunnel.MaxName) + "/b=x": "bytes at most"} {
		if _, _, err := ParsePort(text); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%.20s: %v", text, err)
		}
	}
	for _, text := range []string{"a", "a/b=c", "a-%n/b%n"} {
		if _, err := ParseRemote(text); err == nil {
			t.Errorf("%s names ports of other computers", text)
		}
	}
}

// What claims is kept is bounded, whoever comes.
func TestClaimsAreBounded(t *testing.T) {
	var c claim[int]
	for i := range 10 * maxLost {
		if has, isNew := c.of(i, 0); !has || !isNew || len(c.lost) > maxLost {
			t.Fatalf("%d has it: %v, %v, with %d that lost it", i, has, isNew, len(c.lost))
		}
	}
}

func TestPlainPort(t *testing.T) {
	var log await.Output
	f := New(Config{UDP: patterns(t, "host-%n/eth0=127.0.0.%n:0")}, slog.New(slog.NewTextHandler(&log, nil)))
	at, err := f.connect(end("host-1/eth0"))
	if err != nil {
		t.Fatal(err)
	}
	defer at.Close()
	if n, err := at.Write(frame("a", "b", "nobody")); err != nil || n == 0 {
		t.Errorf("a frame for nobody: %d, %v", n, err)
	}
	came := make(chan string)
	go func() {
		for b := make([]byte, maxFrame+1); ; {
			n, err := at.Read(b)
			if err != nil {
				return
			}
			came <- string(b[header:n])
		}
	}()
	var guests []*net.UDPConn
	for i := range 2 {
		g, err := net.DialUDP("udp", nil, at.(*plain).LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		guests = append(guests, g)
		large := strings.Repeat(strconv.Itoa(i), maxFrame-header)
		for _, b := range [][]byte{[]byte("short"), frame("a", "b", large)} {
			if _, err := g.Write(b); err != nil {
				t.Fatal(err)
			}
		}
		if got := await.Within(t, came, "a frame"); got != large {
			t.Errorf("a frame of %d bytes came", len(got))
		}
		to := frame("b", "a", "to "+large)
		if _, err := at.Write(to); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 2*maxFrame)
		if n, err := g.Read(b); err != nil || !bytes.Equal(b[:n], to) {
			t.Errorf("%d bytes and %v came to the guest", n, err)
		}
	}
	for _, g := range []*net.UDPConn{guests[0], guests[0], guests[1]} {
		if _, err := g.Write(frame("a", "b", "from "+g.LocalAddr().String())); err != nil {
			t.Fatal(err)
		}
	}
	if got := await.Within(t, came, "a frame"); got != "from "+guests[1].LocalAddr().String() {
		t.Errorf("it is not the last that has the port: %s", got)
	}
	f.real.Store(silence + 1)
	if _, err := guests[0].Write(frame("a", "b", "again")); err != nil || await.Within(t, came, "a frame") != "again" {
		t.Error("the first does not have it again")
	}
	if got := strings.Count(log.String(), "two have the same port"); got != 1 {
		t.Errorf("the log says %d times that there are two:\n%s", got, &log)
	}
	if _, err := f.connect(end("host-x/eth0")); err == nil {
		t.Error("it is at no address")
	}
}

// halves are the two datagrams of a frame that is all the same letter.
func halves(run uint64, letter string) (all [][]byte) {
	frame := []byte(strings.Repeat(letter, 2000))
	tunnel.Split(frame, tunnel.ID(r1), run, 7, func(b []byte) { all = append(all, bytes.Clone(b)) })
	return all
}

func TestOnlyWhoHasThePortIsHeard(t *testing.T) {
	var log await.Output
	f := New(Config{}, slog.New(slog.NewTextHandler(&log, nil)))
	port := f.desk.open(end(r1)).(*remote)
	var from netip.AddrPort
	take := func(want int, datagrams ...[]byte) {
		t.Helper()
		for _, b := range datagrams {
			f.desk.take(b, from)
		}
		if got := len(port.frames); got != want {
			t.Errorf("%d frames came, not %d", got, want)
		}
	}
	take(0, halves(1, "a")...)
	take(0, tunnel.SayHello(r1, 1), halves(1, "a")[0], tunnel.SayHello(r1, 2), halves(2, "b")[1])
	take(0, halves(1, "a")...)
	take(1, halves(2, "b")...)
	for range 2 * maxWaiting { // which nobody reads
		f.desk.take(halves(2, "b")[0], from)
		f.desk.take(halves(2, "b")[1], from)
	}
	take(maxWaiting)
	for i := range 2 * maxRefused {
		f.desk.take(tunnel.SayHello("x/"+strconv.Itoa(i), 1), from)
	}
	if got := strings.Count(log.String(), "is refused"); got != maxRefused {
		t.Errorf("%d names that nobody knows are logged", got)
	}
}

func TestOnlyTheLastFlightpathIsHeard(t *testing.T) {
	c, err := NewCarrier("", []Port{{At: end(r1)}}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	id := tunnel.ID(r1)
	p := c.known[id]
	p.wire = &wire{out: make(chan []byte, 9)}
	take := func(want int, datagrams ...[]byte) {
		t.Helper()
		for _, b := range datagrams {
			c.take(b)
		}
		if got := len(p.wire.out); got != want {
			t.Errorf("%d frames came, not %d", got, want)
		}
	}
	take(0, tunnel.SayAnswer(1, 1, tunnel.Joined), tunnel.SayHello(r1, 1))
	take(0, halves(1, "a")...)
	take(0, tunnel.SayAnswer(id, 1, tunnel.Joined), halves(1, "a")[0], tunnel.SayAnswer(id, 2, tunnel.Joined), halves(2, "b")[1])
	take(0, halves(1, "a")...)
	take(1, halves(2, "b")...)
}

func TestAnotherVersionIsLoggedOnce(t *testing.T) {
	var here, there await.Output
	f := New(Config{}, slog.New(slog.NewTextHandler(&here, nil)))
	c, err := NewCarrier("", []Port{{At: end(r1)}}, slog.New(slog.NewTextHandler(&there, nil)))
	if err != nil {
		t.Fatal(err)
	}
	other := tunnel.SayHello(r1, 1)
	other[2]++
	for range 3 {
		f.desk.take([]byte("noise"), netip.MustParseAddrPort("192.0.2.8:7"))
		c.take([]byte("noise"))
	}
	if here.String()+there.String() != "" {
		t.Errorf("noise is logged: %s%s", &here, &there)
	}
	for range 3 {
		f.desk.take(other, netip.MustParseAddrPort("192.0.2.9:7"))
		c.take(other)
	}
	for _, log := range []*await.Output{&here, &there} {
		if got := strings.Count(log.String(), "another version"); got != 1 {
			t.Errorf("it is logged %d times: %s", got, log)
		}
	}
	if !strings.Contains(here.String(), "from=192.0.2.9:7") {
		t.Errorf("it does not say from where: %s", &here)
	}
}

func TestUnmapped(t *testing.T) {
	if got := unmapped(netip.MustParseAddrPort("[::ffff:192.0.2.1]:7")).String(); got != "192.0.2.1:7" {
		t.Error(got)
	}
}

func FuzzDatagram(f *testing.F) {
	const name = "rack-1/eth0"
	f.Add(tunnel.SayHello(name, 1), tunnel.SayAnswer(tunnel.ID(name), 1, tunnel.Joined))
	tunnel.Split(make([]byte, 1500), tunnel.ID(name), 1, 1, func(b []byte) { f.Add(tunnel.SayHello(name, 1), bytes.Clone(b)) })
	f.Fuzz(func(_ *testing.T, one, other []byte) {
		f := New(Config{}, slog.New(slog.DiscardHandler))
		f.desk.open(end(name))
		c, err := NewCarrier("", []Port{{At: end(name)}}, slog.New(slog.DiscardHandler))
		if err != nil {
			panic(err)
		}
		f.desk.send = func(b []byte, _ netip.AddrPort) { c.take(b) }
		for _, b := range [][]byte{one, other, one} {
			f.desk.take(b, netip.AddrPort{})
			c.take(b)
		}
	})
}
