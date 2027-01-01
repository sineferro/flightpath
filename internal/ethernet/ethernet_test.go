// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

// twoSpines has a and b on two leaves, and c beside a.
var twoSpines = []string{"host-a/eth0 leaf-1/swp1", "host-b/eth0 leaf-2/swp1", "leaf-1/swp2 host-c/eth0",
	"leaf-1/swp49 spine-1/swp1", "leaf-2/swp49 spine-1/swp2", "leaf-1/swp50 spine-2/swp1", "leaf-2/swp50 spine-2/swp2"}

// but is the cables with some that are written in another way.
func but(cables []string, others ...string) []string {
	cables = slices.Clone(cables)
	for _, o := range others {
		words := strings.Fields(o)
		i := slices.IndexFunc(cables, func(c string) bool { return strings.HasPrefix(c, words[0]+" "+words[1]) })
		cables[i] = o
	}
	return cables
}

const a, b, c = "host-a/eth0", "host-b/eth0", "host-c/eth0"

func TestFramesGoWhereTheyBelong(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		l.put(a, frame("all", "a", "who"))
		l.expect("a broadcast", map[string][]string{b: {"who"}, c: {"who"}})
		l.put(b, frame("a", "b", "I"))
		l.expect("an answer", map[string][]string{a: {"I"}})
		l.put(c, frame("b", "c", "hello"))
		l.expect("a frame to a known station", map[string][]string{b: {"hello"}})
		l.put(a, frame("x", "a", "x?"))
		l.expect("a frame to an unknown one", map[string][]string{b: {"x?"}, c: {"x?"}})
		l.put(a, frame("a", "a2", "within"))
		l.expect("a frame to its own port", nil)

		tagged := slices.Concat(address("a"), address("b"), []byte{0x81, 0, 0x20, 7, 8, 0}, bytes.Repeat([]byte("j"), 9216))
		l.put(b, tagged)
		if got := l.raw(a); !reflect.DeepEqual(got, [][]byte{tagged}) {
			t.Error("a large frame with a tag does not come as it is")
		}
		longest := frame("a", "b", strings.Repeat("j", maxFrame-header))
		l.put(b, longest)
		l.put(b, append(longest, 'j'))
		l.put(b, longest[:header-1])
		if got := l.raw(a); !reflect.DeepEqual(got, [][]byte{longest}) {
			t.Errorf("of frames too long and too short %d came", len(got))
		}
		l.put(b, append(slices.Concat(address("a"), address("all")), 8, 0))
		l.expect("a frame from a group", nil)
	})
}

func TestNothingForTheLinkAloneIsPassedOn(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		for _, last := range []byte{0x00, 0x02, 0x03, 0x0e, 0x0f} {
			b := frame("all", "a", "link-local")
			copy(b, []byte{0x01, 0x80, 0xc2, 0, 0, last})
			l.put(a, b)
		}
		lldp := frame("all", "a", "")
		lldp[12], lldp[13] = 0x88, 0xcc
		l.put(a, lldp)
		for port := range l.cards {
			for _, b := range l.raw(port) {
				if bytes.Equal(b[6:12], address("a")) {
					t.Errorf("%s got %x", port, b)
				}
			}
		}
		further := frame("all", "a", "further")
		copy(further, []byte{0x01, 0x80, 0xc2, 0, 0, 0x10})
		l.put(a, further)
		l.expect("the first group that is passed on", map[string][]string{b: {"further"}, c: {"further"}})
	})
}

func TestCablesAreFollowed(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		ping := func(what string, passes bool) {
			t.Helper()
			var there, back []string
			if passes {
				there, back = []string{"ping"}, []string{"pong"}
			}
			l.put(a, frame("b", "a", "ping"))
			if got := l.got(b); !slices.Equal(got, there) {
				t.Errorf("%s: b got %q", what, got)
			}
			l.put(b, frame("a", "b", "pong"))
			if got := l.got(a); !slices.Equal(got, back) {
				t.Errorf("%s: a got %q", what, got)
			}
		}
		sees := func(port, want string) {
			t.Helper()
			if got := l.seen(port); got != want {
				t.Errorf("%s sees %q, want %q", port, got, want)
			}
		}
		sees(a, "swp1 of leaf-1 to host-a/eth0")
		sees(b, "swp1 of leaf-2 to host-b/eth0")
		ping("at the start", true)
		first := but(twoSpines, "leaf-1/swp49 spine-1/swp1 out", "leaf-2/swp49 spine-1/swp2 out")
		l.site(first...)
		ping("spine-1 off", true)
		l.site(but(first, "leaf-1/swp50 spine-2/swp1 out")...)
		ping("no way", false)
		l.site(but(twoSpines, "leaf-1/swp49 spine-1/swp1 out", "leaf-2/swp50 spine-2/swp2 out")...)
		ping("each spine with one leaf", false)
		l.site(but(twoSpines, "leaf-1/swp50 spine-2/swp1 out", "leaf-2/swp50 spine-2/swp2 out")...)
		ping("spine-2 off", true)

		l.raw(a)
		out := but(twoSpines, "host-a/eth0 leaf-1/swp1 out")
		l.site(out...)
		ping("a's cable out", false)
		pass(time.Minute)
		sees(a, "")
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 to=leaf-2/swp7")...)
		sees(a, "swp7 of leaf-2 to host-a/eth0")
		ping("a's cable in another leaf", true)
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 to=leaf-1/swp2", "leaf-1/swp2 host-c/eth0 out")...)
		sees(a, "swp2 of leaf-1 to host-a/eth0")
		ping("a's cable in c's port", true)
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 to=leaf-1/mgmt0")...)
		sees(a, "")
		ping("a's cable in a port that is no Ethernet's", false)

		l.site(but(twoSpines, "leaf-1/swp2 host-c/eth0 to=host-a/eth0")...)
		sees(a, "swp1 of leaf-1 to host-a/eth0")
		ping("a second cable in a's port", true)

		// The plug that is moved may be the host's.
		l.site(but(twoSpines, "leaf-1/swp2 host-c/eth0 to=host-c/eth1")...)
		sees("host-c/eth1", "swp2 of leaf-1 to host-c/eth1")
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 to=host-c/eth1")...)
		l.got(c)
		l.put(a, frame("all", "a", "straight"))
		l.expect("a cable from host to host", map[string][]string{"host-c/eth1": {"straight"}})
	})
}

func TestStationsAreForgotten(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		known := func(what string, want bool) {
			t.Helper()
			l.put(b, frame("a", "b", "x"))
			if l.got(a); (len(l.got(c)) == 0) != want {
				t.Errorf("%s: a is known: %t, want %t", what, !want, want)
			}
		}
		speak := func() { t.Helper(); l.put(a, frame("all", "a", "")); l.got(b); l.got(c) }
		known("before a spoke", false)
		speak()
		known("after that", true)
		pass(stationLife*time.Second - time.Second)
		speak()
		pass(stationLife * time.Second)
		known("for as long as it holds", true)
		pass(time.Second)
		known("later", false)
		speak()
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 out")...)
		l.site(twoSpines...)
		known("with the cable out and in", false)
		speak()
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 loss=0.0001")...)
		known("with another loss", true)

		// A guest with many addresses takes nobody's place.
		for i := range maxStations + 9 {
			if i%maxFlooded == maxFlooded-1 {
				pass(time.Second)
			}
			l.put(c, frame("a", fmt.Sprintf("%05d", i), ""))
		}
		if n := len(l.f.stations); n != maxStations+2 {
			t.Errorf("%d addresses are known", n)
		}
		known("beside a guest of many addresses", true)
		l.put(c, frame("all", "a", ""))
		l.put(a, frame("all", "a", ""))
		if n := l.f.now.Load().lines[end("leaf-1/swp2")].stations; n != maxStations {
			t.Errorf("a port has %d", n)
		}
		l.site(but(twoSpines, "leaf-1/swp2 host-c/eth0 out")...)
		if n := len(l.f.stations); n != 2 {
			t.Errorf("%d addresses are known without its cable", n)
		}
	})
}

func TestAFloodIsBounded(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		l.put(b, frame("all", "b", ""))
		l.got(a)
		l.got(c)
		pass(time.Second)
		for range 3 * maxFlooded {
			l.put(a, frame("all", "a", "flood"))
		}
		if n := len(l.got(b)); n != maxFlooded {
			t.Errorf("%d of a flood came", n)
		}
		l.got(c)
		l.put(a, frame("b", "a", "to one"))
		l.expect("a frame to a known station beside it", map[string][]string{b: {"to one"}})
		l.put(c, frame("all", "c", "another's"))
		l.expect("another's broadcast", map[string][]string{a: {"another's"}, b: {"another's"}})
		pass(time.Second)
		l.put(a, frame("all", "a", "again"))
		l.expect("a second later", map[string][]string{b: {"again"}, c: {"again"}})
	})
}

func TestAHostThatHangsStopsNobody(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, twoSpines...)
		l.f.open = func(open func(fabric.End) (conn, error)) func(fabric.End) (conn, error) {
			return func(e fabric.End) (conn, error) {
				w, err := open(e)
				if e == end(b) {
					l.cards[b].out = make(chan []byte)
				}
				return w, err
			}
		}(l.f.open)
		l.serve()
		defer l.stop()
		for range 3 * maxFlooded {
			l.put(a, frame("b", "a", "x"))
			l.got(c)
		}
		pass(time.Second)
		l.put(b, frame("all", "b", ""))
		l.put(a, frame("b", "a", "x"))
		l.put(a, frame("c", "a", "y"))
		if got := l.got(c); !slices.Contains(got, "y") {
			t.Errorf("c got %q", got)
		}
		if n := len(l.f.wires[end(b)].out); n != maxWaiting {
			t.Errorf("%d frames wait for a host that hangs", n)
		}
	})
}

// A card sees the link of its port by whether the port is open.
func TestAPortIsOpenWhileItHasALink(t *testing.T) {
	with(t, but(twoSpines, "host-a/eth0 leaf-1/swp1 out"), func(l *lab) {
		if l.open(a) {
			t.Error("a port whose cable is out at the start is open")
		}
		for _, on := range []struct {
			what, cable string
			open        bool
		}{
			{"the cable is in", "host-a/eth0 leaf-1/swp1", true},
			{"it is pulled", "host-a/eth0 leaf-1/swp1 out", false},
			{"it is in another port", "host-a/eth0 leaf-1/swp1 to=leaf-2/swp7", true},
			{"it is in a port that is no Ethernet's", "host-a/eth0 leaf-1/swp1 to=leaf-1/mgmt0", false},
			{"it loses all", "host-a/eth0 leaf-1/swp1 loss=1", true},
			{"it is slow", "host-a/eth0 leaf-1/swp1 delay=2s", true},
			{"it is in again", "host-a/eth0 leaf-1/swp1", true},
		} {
			l.site(but(twoSpines, on.cable)...)
			if l.open(a) != on.open || !l.open(b) {
				t.Errorf("%s: its port is open %t, and that of another host %t", on.what, l.open(a), l.open(b))
			}
		}
		card := l.cards[a]
		l.site(but(twoSpines, "leaf-1/swp49 spine-1/swp1 out", "leaf-1/swp50 spine-2/swp1 out")...)
		if l.cards[a] != card || !l.open(a) {
			t.Error("a port was opened anew as cables between switches were pulled")
		}
		l.site(but(twoSpines, "leaf-1/swp2 host-c/eth0 to=host-c/eth1")...)
		if l.open(c) || !l.open("host-c/eth1") {
			t.Error("a plug in another port of the host leaves the link where it was")
		}
		l.site("host-z/x leaf-9/swp1") // which is no cable of the fabric's
		if l.open(a) || l.open(b) {
			t.Error("ports are open without any cable")
		}
	})
	with(t, but(twoRacks, "rack-1/eth0 leaf-1/swp1 out"), func(l *lab) {
		if w := l.f.wires[end(r1)]; w == nil {
			t.Error("a port of another computer is not there while its cable is out, and its host is refused")
		}
	})
	synctest.Test(t, func(t *testing.T) { // the address that a port on UDP has learned is kept with it
		const guest = "guest-1/eth0"
		l := newLab(t, "host-a/eth0 leaf-1/swp1", guest+" leaf-1/swp2")
		l.f.UDP = patterns(t, "guest-%n/eth0=:900%n")
		l.serve()
		defer l.stop()
		first := l.cards[guest]
		l.site("host-a/eth0 leaf-1/swp1", guest+" leaf-1/swp2 out")
		if !l.open(guest) {
			t.Error("a port on UDP is closed while its cable is out")
		}
		l.put(a, frame("all", "a", "out"))
		l.site("host-a/eth0 leaf-1/swp1", guest+" leaf-1/swp2")
		l.put(a, frame("all", "a", "in"))
		if got := l.got(guest); l.cards[guest] != first || !slices.Equal(got, []string{"in"}) {
			t.Errorf("a port on UDP got %q, and is the same: %t", got, l.cards[guest] == first)
		}
	})
}

func TestATapThatIsRemovedHere(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		close(l.cards[a].in)
		synctest.Wait()
		l.logged(&l.log, "no more frames come from a host's port", 1)
		l.trouble("a tap that is gone", "host-a/eth0 gives no more frames: EOF")
		l.site(but(twoSpines, "leaf-1/swp2 host-c/eth0 out")...)
		l.trouble("a change elsewhere")
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 out")...)
		l.trouble("its cable is out", "")
		l.site(twoSpines...)
		l.got(b)
		l.put(a, frame("all", "a", "back"))
		l.expect("a tap that is there again, once its cable was out", map[string][]string{b: {"back"}, c: {"back"}})
	})
}

func TestUplink(t *testing.T) {
	const out = "outside the site/up"
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, twoSpines...)
		var err error
		if l.f.Uplink, err = ParseUplink("leaf-1/swp64=up"); err != nil {
			t.Fatal(err)
		}
		// Whoever knows the ports from a site does not know this one, as no cable of the site is there.
		l.f.SwitchPort = func(e fabric.End) bool { return cabledSwitch.MatchString(e.Port) && e.Port != "swp64" }
		power := func(on bool) map[string]fabric.Enclosure { return map[string]fabric.Enclosure{"leaf-1": {Powered: on}} }
		l.src.state.Enclosures = power(true)
		l.serve()
		defer l.stop()
		if got := l.seen(out); got != "swp64 of leaf-1 to "+out {
			t.Errorf("outside is told %q", got)
		}
		l.put(b, frame("all", "b", "who"))
		l.expect("a broadcast", map[string][]string{a: {"who"}, c: {"who"}, out: {"who"}})
		l.put(out, frame("b", "x", "I"))
		l.expect("an answer from outside", map[string][]string{b: {"I"}})
		l.put(b, frame("x", "b", "hello"))
		l.expect("a frame to outside", map[string][]string{out: {"hello"}})
		l.put(out, frame("all", "b", "who"))
		l.expect("a host's own frame that comes back", nil)
		l.put(a, frame("b", "a", "still there"))
		l.expect("a frame to that host", map[string][]string{b: {"still there"}})

		for _, on := range []bool{false, true} {
			l.src.mu.Lock()
			l.src.state.Enclosures = power(on)
			close(l.src.changed)
			l.src.changed = make(chan struct{})
			l.src.mu.Unlock()
			synctest.Wait()
			if l.open(out) != on {
				t.Errorf("the uplink is open %t with the switch's power %t", l.open(out), on)
			}
			l.put(b, frame("x", "b", "again"))
			want := map[string][]string{}
			if on {
				want = map[string][]string{a: {"again"}, c: {"again"}, out: {"again"}}
			}
			if !on {
				l.got(a)
				l.got(c)
			}
			l.expect(fmt.Sprintf("with the switch's power %t", on), want)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, twoSpines...)
		l.f.Uplink = Uplink{end("leaf-9/swp64"), "up"}
		if err := l.f.Serve(t.Context(), l.src, func(string) {}); err == nil || !strings.Contains(err.Error(), "leaf-9") {
			t.Errorf("at a switch that is not there: %v", err)
		}
	})
}

func TestAnUplinkInAPortWithACable(t *testing.T) {
	const out, taken = "outside the site/up", "the uplink is at leaf-1/swp64, and a cable of the site is in that port"
	powered := map[string]fabric.Enclosure{"leaf-1": {Powered: true}}
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, append(twoSpines, "host-d/eth0 leaf-1/swp64")...)
		l.f.Uplink = Uplink{end("leaf-1/swp64"), "up"}
		l.src.state.Enclosures = powered
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		defer cancel()
		if err := l.f.Serve(ctx, l.src, func(string) { t.Error("it began") }); err == nil || err.Error() != taken {
			t.Errorf("at the start: %v", err)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, twoSpines...)
		l.f.Uplink = Uplink{end("leaf-1/swp64"), "up"}
		l.src.state.Enclosures = powered
		l.serve()
		defer l.stop()
		site := func(cables ...string) {
			l.src.mu.Lock()
			l.src.state = fabric.State{Links: cabled(cables...), Enclosures: powered}
			close(l.src.changed)
			l.src.changed = make(chan struct{})
			l.src.mu.Unlock()
			synctest.Wait()
		}
		moved := but(twoSpines, "host-a/eth0 leaf-1/swp1 to=leaf-1/swp64")
		site(moved...)
		l.trouble("a plug in its port", taken)
		if l.open(out) || !l.open(a) {
			t.Errorf("the uplink is open %t, and the host's port %t", l.open(out), l.open(a))
		}
		card := l.cards[out]
		site(but(moved, "leaf-1/swp2 host-c/eth0 out")...)
		if l.trouble("a change elsewhere"); l.cards[out] != card {
			t.Error("the tap was opened, though the port is taken")
		}
		site(twoSpines...)
		if l.trouble("the plug is where it was", ""); !l.open(out) {
			t.Error("the uplink is not open again")
		}
	})
}

func TestLoss(t *testing.T) {
	lost := func(seed uint64, loss string) (came, back string) {
		synctest.Test(t, func(t *testing.T) {
			l := newLab(t, "host-a/eth0 leaf-1/swp1 loss="+loss, "leaf-1/swp2 host-b/eth0")
			l.f.Seed = seed
			l.serve()
			defer l.stop()
			for range 1000 {
				l.put(a, frame("all", "a", "x"))
				came += fmt.Sprint(len(l.got(b)))
			}
			pass(time.Second)
			l.raw(a)
			for range 1000 {
				l.put(b, frame("a", "b", "x"))
				back += fmt.Sprint(len(l.got(a)))
			}
		})
		return came, back
	}
	there, back := lost(1, "0.25")
	for _, came := range []string{there, back} {
		if n := strings.Count(came, "1"); n < 700 || n > 800 {
			t.Errorf("%d of 1000 came", n)
		}
	}
	f, ways := New(Config{}, nil), [2]*line{{from: end(a)}, {from: end(b)}}
	var draws [2]string
	for i, l := range ways {
		f.impair(l, 0.5, 0)
		for range 100 {
			draws[i] += fmt.Sprint(l.fault.Load().loses())
		}
	}
	if draws[0] == draws[1] {
		t.Error("two cables lose the same")
	}
	if again, _ := lost(1, "0.25"); again != there {
		t.Error("a seed does not repeat what is lost")
	}
	if other, _ := lost(2, "0.25"); other == there {
		t.Error("another seed loses the same")
	}
	if there, back = lost(1, "1"); strings.Contains(there+back, "1") {
		t.Error("something came")
	}
}

func TestDelay(t *testing.T) {
	slow := but(twoSpines, "host-a/eth0 leaf-1/swp1 delay=2s", "host-b/eth0 leaf-2/swp1 delay=1s")
	with(t, slow, func(l *lab) {
		pass(500 * time.Millisecond)
		l.put(a, frame("all", "a", "1"))
		l.put(a, frame("all", "a", "2"))
		pass(2*time.Second - 1)
		l.expect("before", nil)
		pass(1)
		l.expect("after its own cable", map[string][]string{c: {"1", "2"}})
		pass(time.Second - 1)
		l.expect("before the other's", nil)
		pass(1)
		l.expect("after both", map[string][]string{b: {"1", "2"}})
		l.put(b, frame("a", "b", "back"))
		pass(3 * time.Second)
		l.expect("the way back", map[string][]string{a: {"back"}})

		for range maxLate + 9 {
			l.put(a, frame("b", "a", "many"))
			pass(time.Microsecond) // so that they do not all come at once
		}
		pass(3 * time.Second)
		// The first is out of the queue and waits for its time.
		if n := len(l.got(b)); n != maxLate+1 {
			t.Errorf("%d came of more than a delay holds", n)
		}
		l.put(a, frame("b", "a", "in the cable"))
		pass(time.Second)
		l.site(but(slow, "host-a/eth0 leaf-1/swp1 out")...)
		l.site(slow...)
		pass(3 * time.Second)
		l.expect("a cable that was pulled", nil)
		l.put(a, frame("b", "a", "on its way"))
		pass(time.Second)
		l.site(but(slow, "leaf-1/swp2 host-c/eth0 out")...)
		pass(2 * time.Second)
		if got := l.got(b); !slices.Equal(got, []string{"on its way"}) {
			t.Errorf("with a change elsewhere b got %q", got)
		}
		up := but(twoSpines, "leaf-1/swp49 spine-1/swp1 delay=2s", "leaf-1/swp50 spine-2/swp1 delay=2s")
		l.site(up...)
		l.put(c, frame("all", "c", ""))
		pass(2 * time.Second)
		l.expect("a broadcast over slow cables", map[string][]string{a: {""}, b: {""}})
		l.put(b, frame("c", "b", "to a cable that is pulled"))
		l.site(but(up, "leaf-1/swp2 host-c/eth0 out")...)
		pass(2 * time.Second)
		l.expect("nobody", nil)
		l.site(twoSpines...)
		l.put(b, frame("all", "b", ""))
		l.put(a, frame("b", "a", "at once"))
		if got := l.got(b); !slices.Equal(got, []string{"at once"}) {
			t.Errorf("without a delay b got %q", got)
		}
	})
}

// hello is LLDP of a host.
func hello(system string, hold byte) []byte {
	b := announcement(end(system+"/swp1"), end("x/y"))
	at := bytes.Index(b, []byte{partHold << 1, 2, 0, lldpHold})
	b[at+3] = hold
	return b
}

func TestLLDP(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		counts := func(what string, want int) {
			t.Helper()
			if n := len(l.raw(a)); n != want {
				t.Errorf("%s: a was told %d times, not %d", what, n, want)
			}
		}
		counts("at once", 1)
		pass(3 * time.Second)
		counts("in the first seconds", 3)
		pass((lldpEvery - 4) * time.Second)
		counts("then", 0)
		pass(time.Second)
		counts("as always", 1)
		pass(time.Second)

		uplink := l.neighbours()["spine-1/swp2"]
		if uplink.System != "leaf-2" || uplink.Port != "swp49" || uplink.PortDescription != "spine-1/swp2" ||
			len(l.neighbours()) != 8 {
			t.Errorf("the switches see %+v", l.neighbours())
		}
		l.put(a, hello("a", 90))
		counts("a neighbour that is new", 1)
		pass(time.Second)
		want := Neighbour{Chassis: "02:ca:97:81:12:ca", Port: "swp1", PortDescription: "x/y", System: "a"}
		if got := l.neighbours()["leaf-1/swp1"]; got != want {
			t.Errorf("leaf-1 sees %+v", got)
		}
		pass(2 * time.Second)
		counts("after that", 3)
		l.put(a, hello("a", 90))
		counts("one that is known", 0)
		info, err := os.Stat(l.f.Neighbours())
		if err != nil {
			t.Fatal(err)
		}
		pass(2 * time.Second)
		if again, err := os.Stat(l.f.Neighbours()); err != nil || !os.SameFile(info, again) {
			t.Error("the file is written again with nothing new", err)
		}
		l.put(a, []byte("\x01\x80\xc2\x00\x00\x0eaaaaaa\x88\xcc\x02\xffbroken"))
		pass(86 * time.Second)
		if l.neighbours()["leaf-1/swp1"] != want {
			t.Error("a neighbour is gone before its time")
		}
		pass(2 * time.Second)
		if n, ok := l.neighbours()["leaf-1/swp1"]; ok {
			t.Errorf("after its time there is %+v", n)
		}
		l.put(a, hello("a", 90))
		l.put(a, hello("a", 0))
		pass(time.Second)
		if n, ok := l.neighbours()["leaf-1/swp1"]; ok {
			t.Errorf("one that took leave is still there: %+v", n)
		}
		l.put(a, hello("a", 90))
		pass(time.Second)
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 out")...)
		if n, ok := l.neighbours()["leaf-1/swp1"]; ok {
			t.Errorf("with the cable out there is %+v", n)
		}
	})
}

func TestWhatWasHeardIsKeptAtTheEnd(t *testing.T) {
	with(t, append(twoSpines, "rack-1/eth0 leaf-1/swp3"), func(l *lab) {
		l.put(a, hello("a", 90)) // which the file does not have yet
		before := l.f.Heard()
		l.stop()
		if before["leaf-1/swp1"].System != "a" || before["leaf-1/swp3"].Remote != notYet {
			t.Fatalf("before the end it has %v", before)
		}
		if got := l.f.Heard(); !maps.Equal(got, before) {
			t.Errorf("after the end it has %v, not %v", got, before)
		}
		if got := l.neighbours(); !maps.Equal(got, before) {
			t.Errorf("the file has %v, not %v", got, before)
		}
	})
}

// Any fabric, with any cables out: a broadcast is at each edge that can be reached once, and a frame to a station goes by a
// shortest way of cables that are up.
func TestAnyFabric(t *testing.T) {
	for seed := range uint64(150) {
		r := rand.New(rand.NewPCG(seed, 0))
		switches, hosts := 1+r.IntN(7), 2+r.IntN(5)
		var cables []string
		near := map[string][]string{}
		cable := func(a, b string) {
			if r.IntN(4) == 0 {
				cables = append(cables, a+" "+b+" out")
				return
			}
			cables = append(cables, a+" "+b)
			a, b = end(a).Enclosure, end(b).Enclosure
			near[a], near[b] = append(near[a], b), append(near[b], a)
		}
		at := map[int]string{}
		for h := range hosts {
			at[h] = fmt.Sprintf("s%d", r.IntN(switches))
			cable(fmt.Sprintf("host-%d/eth0", h), fmt.Sprintf("%s/swp%d", at[h], h))
		}
		for i := range r.IntN(3 * switches) {
			cable(fmt.Sprintf("s%d/swp%d", r.IntN(switches), 100+2*i), fmt.Sprintf("s%d/swp%d", r.IntN(switches), 101+2*i))
		}
		far := func(from string) map[string]int { // by cables that are up
			far := map[string]int{from: 0}
			for queue := []string{from}; len(queue) > 0; queue = queue[1:] {
				for _, n := range near[queue[0]] {
					if _, seen := far[n]; !seen {
						far[n] = far[queue[0]] + 1
						queue = append(queue, n)
					}
				}
			}
			return far
		}
		with(t, cables, func(l *lab) {
			port := func(h int) string { return fmt.Sprintf("host-%d/eth0", h) }
			name := func(h int) string { return fmt.Sprintf("h%d", h) }
			for h := range hosts {
				reached, want := far(fmt.Sprintf("host-%d", h)), map[string][]string{}
				for o := range hosts {
					if _, ok := reached[fmt.Sprintf("host-%d", o)]; ok && o != h {
						want[port(o)] = []string{"all"}
					}
				}
				l.put(port(h), frame("all", name(h), "all"))
				l.expect(fmt.Sprintf("seed %d, %v, a broadcast of %d", seed, cables, h), want)
			}
			topology := l.f.now.Load()
			for h := range hosts {
				for o := range hosts {
					reached := far(fmt.Sprintf("host-%d", h))
					hops, ok := reached[fmt.Sprintf("host-%d", o)]
					if h == o || !ok {
						continue
					}
					b := frame(name(o), name(h), "one")
					l.put(port(h), b)
					l.expect(fmt.Sprintf("seed %d, %v, %d to %d", seed, cables, h, o), map[string][]string{port(o): {"one"}})
					last := topology.lines[fabric.End{Enclosure: at[o], Port: fmt.Sprintf("swp%d", o)}]
					n := 1
					for at := at[h]; ; n++ {
						line := topology.way(at, trip{to: last}, b)
						i := slices.IndexFunc(cabled(cables...), func(c fabric.Link) bool {
							return c.Up && (c.A == line.from && c.B == line.to || c.B == line.from && c.A == line.to)
						})
						if i < 0 || line.from.Enclosure != at || n > hops {
							t.Fatalf("seed %d, %v: %d to %d goes by %v to %v", seed, cables, h, o, line.from, line.to)
						}
						if line == last {
							break
						}
						at = line.to.Enclosure
					}
					if n+1 != hops {
						t.Errorf("seed %d, %v: %d to %d takes %d cables, not %d", seed, cables, h, o, n+1, hops)
					}
				}
			}
		})
	}
}

func TestFlowsTakeEveryWay(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		topology := l.f.now.Load()
		spines := map[string]int{}
		for i := range 100 {
			way := topology.way("leaf-1", trip{to: topology.lines[end("leaf-2/swp1")]}, frame("b", fmt.Sprint(i), ""))
			spines[way.to.Enclosure]++
		}
		if spines["spine-1"] < 25 || spines["spine-2"] < 25 {
			t.Errorf("of 100 flows go %v", spines)
		}
	})
}

// A switch that is reached by the choice of another has to choose anew, or some ways are never taken.
func TestFlowsTakeEveryWayOfThreeTiers(t *testing.T) {
	cables := []string{"spare-1/swp1 leaf-1/swp20"} // the first, so all others count anew without it
	for pod := 1; pod <= 2; pod++ {
		cables = append(cables, fmt.Sprintf("host-%d/eth0 leaf-%d/swp1", pod, pod))
		for row := 1; row <= 2; row++ {
			cables = append(cables, fmt.Sprintf("leaf-%d/swp%d row-%d-%d/swp1", pod, 10+row, pod, row))
			for core := 1; core <= 2; core++ {
				cables = append(cables, fmt.Sprintf("row-%d-%d/swp%d core-%d-%d/swp%d", pod, row, 10+core, row, core, pod))
			}
		}
	}
	with(t, cables, func(l *lab) {
		const flows = 1000
		taken := func() (cores [flows]string) {
			topology := l.f.now.Load()
			last := topology.lines[end("leaf-2/swp1")]
			for i := range flows {
				for at := "leaf-1"; at != "leaf-2"; {
					at = topology.way(at, trip{to: last}, frame("b", fmt.Sprint(i), "")).to.Enclosure
					if strings.HasPrefix(at, "core") {
						cores[i] = at
					}
				}
			}
			return cores
		}
		before, count := taken(), map[string]int{}
		for _, core := range before {
			count[core]++
		}
		for _, core := range []string{"core-1-1", "core-1-2", "core-2-1", "core-2-2"} {
			if n := count[core]; n < flows/8 {
				t.Errorf("%d of %d flows go by %s", n, flows, core)
			}
		}
		l.site(cables[1:]...)
		if taken() != before {
			t.Error("flows go another way as a cable that is on no way of theirs was pulled")
		}
	})
}

func TestWaysStayWhileTheCablesBetweenSwitchesDo(t *testing.T) {
	with(t, twoSpines, func(l *lab) {
		before := l.f.now.Load().ways
		l.site(but(twoSpines, "host-a/eth0 leaf-1/swp1 out")...)
		if l.f.now.Load().ways != before {
			t.Error("a host's cable changes them")
		}
		l.site(but(twoSpines, "leaf-1/swp49 spine-1/swp1 out")...)
		if l.f.now.Load().ways == before {
			t.Error("a cable between switches does not")
		}
	})
}

func TestWhichCables(t *testing.T) {
	for _, c := range []struct{ cables, want string }{
		{"spine/swp1 core/swp1,host-1/eth0 leaf/swp1,leaf/swp2 spine/swp2,gpu/nv0 nvsw/swp1,leaf/mgmt0 x/swp1,x/swp2 y/swp1",
			"spine/swp1 core/swp1,host-1/eth0 leaf/swp1,leaf/swp2 spine/swp2"},
		{"host-1/eth0 leaf/swp1 to=spare/swp3,spare/swp1 other/swp1", "host-1/eth0 spare/swp3,spare/swp1 other/swp1"},
		{"gpu/nv0 nvsw/swp1", errNoCables.Error()},
		{"host-1/eth0 leaf/swp1,tray/nic0 leaf/swp2", "host-1/eth0 leaf/swp1,tray/nic0 leaf/swp2"}, // tray's leads nowhere
	} {
		got, err := newLab(t).f.cables(cabled(strings.Split(c.cables, ",")...))
		text := fmt.Sprint(err)
		if err == nil {
			var all []string
			for _, l := range got {
				all = append(all, l.A.Enclosure+"/"+l.A.Port+" "+l.B.Enclosure+"/"+l.B.Port)
			}
			text = strings.Join(all, ",")
		}
		if text != c.want {
			t.Errorf("%s: %s", c.cables, text)
		}
	}
}

// Whoever cannot have the directory is told of another process only where there is one.
func TestADirectoryThatCannotBeLocked(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root may read every directory")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o300); err != nil {
		t.Fatal(err)
	}
	f := New(Config{Dir: dir}, slog.New(slog.DiscardHandler))
	if _, err := f.lock(); !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "another process") {
		t.Error(err)
	}
}

func TestWhatIsMissing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, but(twoSpines, "host-a/eth0 leaf-1/swp1 out")...)
		l.none[a], l.none[c] = true, true
		err := l.f.Serve(t.Context(), l.src, func(string) { t.Error("it began") })
		if want := "host-a/eth0: unexpected EOF\nhost-c/eth0: unexpected EOF"; fmt.Sprint(err) != want {
			t.Errorf("without two hosts' ports: %v", err)
		}
		l.src.state.Links = cabled(twoSpines...)
		l.f.wires, l.none = map[fabric.End]*wire{}, map[string]bool{"host-c/eth1": true}
		l.serve()
		defer l.stop()
		other := func() error { return New(l.f.Config, l.f.log).Serve(t.Context(), l.src, func(string) {}) }
		if err := other(); err == nil || !strings.Contains(err.Error(), "another process has the directory") {
			t.Errorf("a second one: %v", err)
		}
		moved := but(twoSpines, "leaf-1/swp2 host-c/eth0 to=host-c/eth1")
		l.site(moved...)
		l.site(but(moved, "leaf-1/swp50 spine-2/swp1 out")...)
		if n := strings.Count(l.log.String(), "host-c/eth1: unexpected EOF"); n != 1 {
			t.Errorf("it was logged %d times that a port is missing: %s", n, l.log.String())
		}
		l.put(a, frame("all", "a", "x"))
		l.expect("the rest goes on", map[string][]string{b: {"x"}})
		l.none = nil
		moved = append(moved, "tray/nic0 leaf-1/swp7", "host-9/eth0 leaf-1/p8")
		l.site(moved...)
		l.site(but(moved, "leaf-1/swp50 spine-2/swp1 out")...)
		if said := l.log.String(); strings.Count(said, `ports="tray/nic0 leaf-1/p8"`) != 1 {
			t.Errorf("of ports that nothing names it logged %s", said)
		}
		l.put(a, frame("all", "a", "x"))
		l.expect("it is there", map[string][]string{b: {"x"}, "host-c/eth1": {"x"}})
	})
}

func TestAPortThatIsMissingIsTriedAgain(t *testing.T) {
	with(t, twoSpines[1:], func(l *lab) {
		l.none = map[string]bool{a: true}
		l.site(twoSpines...)
		l.none = nil
		if err := l.f.Settle(l.Context()); err != nil { // so Serve sees that
			t.Error(err)
		}
		time.Sleep(retryEvery * time.Second)
		synctest.Wait()
		l.put(b, frame("all", "b", "x"))
		l.expect("it is there", map[string][]string{a: {"x"}, c: {"x"}})
	})
}

func FuzzFrame(f *testing.F) {
	f.Add(frame("all", "a", "x"))
	f.Add(hello("a", 1))
	f.Add([]byte{1})
	f.Fuzz(func(t *testing.T, b []byte) {
		with(t, twoSpines, func(l *lab) {
			for _, port := range []string{"host-b/eth0", c} {
				l.raw(port)
			}
			sent := slices.Clone(b)
			l.put(a, b)
			for _, port := range []string{"host-b/eth0", c} {
				if got := l.raw(port); len(got) > 1 || len(got) == 1 && !bytes.Equal(got[0], sent) {
					t.Errorf("%s got %q of %q", port, got, sent)
				}
			}
		})
	})
}
