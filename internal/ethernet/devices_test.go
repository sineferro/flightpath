// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

// devices are programs in memory: a card for each port that is open.
type devices struct {
	l       *lab
	names   []string
	changed chan struct{}

	mu   sync.Mutex
	dark map[string]string
	cut  map[fabric.End]string // what Cut was told last
}

func (d *devices) Has(enclosure string) bool { return slices.Contains(d.names, enclosure) }

func (d *devices) Open(e fabric.End) (io.ReadWriteCloser, error) {
	c := &card{make(chan []byte), make(chan []byte, 1<<16), make(chan struct{})}
	d.l.cards[e.Enclosure+"/"+e.Port] = c
	return c, nil
}

func (d *devices) Dark(enclosure string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.dark[enclosure]
}

func (d *devices) Changed() <-chan struct{} { return d.changed }

func (d *devices) is(enclosure, why string) {
	d.mu.Lock()
	d.dark[enclosure] = why
	d.mu.Unlock()
	d.changed <- struct{}{}
	synctest.Wait()
}

// without fails the test unless these are the ends that have no carrier, and why.
func (d *devices) without(what string, want map[string]string) {
	d.l.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	got := map[string]string{}
	for e, why := range d.cut {
		got[e.Enclosure+"/"+e.Port] = why
	}
	if !maps.Equal(got, want) {
		d.l.Errorf("%s: no carrier at %q, want %q", what, got, want)
	}
}

// withDevices is with, where some enclosures are devices. All have in dark why they are dark at the beginning.
func withDevices(t *testing.T, dark string, names, cables []string, test func(*lab, *devices)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		l := newLab(t, cables...)
		d := &devices{l: l, names: names, changed: make(chan struct{}, 1), dark: map[string]string{}}
		for _, name := range names {
			d.dark[name] = dark
		}
		l.f.Devices = d
		l.f.Cut = func(all map[fabric.End]string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.cut = all
		}
		open := l.f.open
		l.f.open = func(e fabric.End) (conn, error) {
			if d.Has(e.Enclosure) {
				return l.f.connect(e)
			}
			return open(e)
		}
		l.serve()
		defer l.stop()
		test(l, d)
	})
}

func TestADeviceHasACarrierOnceItIsReady(t *testing.T) {
	cables := []string{"host-a/eth0 leaf-1/swp1", "leaf-1/swp2 sw/swp1", "host-b/eth0 sw/swp2", "sw/swp3 fw/eth0"}
	withDevices(t, "booting", []string{"sw", "fw"}, cables, func(l *lab, d *devices) {
		dark := func(why string) {
			t.Helper()
			d.without(why, map[string]string{"sw/swp1": why, "sw/swp2": why, "sw/swp3": why})
			for _, port := range []string{"sw/swp1", "sw/swp2", "sw/swp3", "fw/eth0", "host-b/eth0"} {
				if l.open(port) {
					t.Errorf("%s: %s has a link", why, port)
				}
			}
			l.put("host-a/eth0", frame("all", "a", "lost"))
			l.expect(why, nil)
		}
		dark("booting")

		d.is("fw", "")
		d.is("sw", "")
		d.without("ready", map[string]string{})
		if got, want := l.seen("sw/swp1"), "swp2 of leaf-1 to sw/swp1"; got != want {
			t.Errorf("the switch tells %q, want %q", got, want)
		}
		l.put("host-a/eth0", frame("all", "a", "who"))
		l.expect("at a switch's cable", map[string][]string{"sw/swp1": {"who"}})
		l.put("sw/swp2", frame("all", "sw", "to b"))
		l.expect("at a host's cable", map[string][]string{"host-b/eth0": {"to b"}})
		linkOnly := frame("all", "sw", "to fw")
		copy(linkOnly, []byte{0x01, 0x80, 0xc2, 0, 0, 0x02})
		l.put("sw/swp3", linkOnly)
		l.expect("at another device's cable", map[string][]string{"fw/eth0": {"to fw"}})
		l.put("sw/swp1", append(frame("all", "sw", "")[:12], hello("its-own-name", 60)[12:]...))
		if got := l.f.Heard()["leaf-1/swp2"].System; got != "its-own-name" {
			t.Errorf("the switch hears %q", got)
		}

		for _, why := range []string{"halted", "failed"} {
			d.is("sw", why)
			dark(why)
			d.is("sw", "")
		}
		l.put("host-a/eth0", frame("all", "a", "again"))
		l.expect("ready again", map[string][]string{"sw/swp1": {"again"}})
		d.is("fw", "halted")
		d.without("one of two", map[string]string{"fw/eth0": "halted"})
		l.put("host-a/eth0", frame("all", "a", "still"))
		l.expect("the other cables stay", map[string][]string{"sw/swp1": {"still"}})
	})
}

// bridged has a device between two of flightpath's switches, and a host beside a on the first.
var bridged = []string{"host-a/eth0 leaf-1/swp1", "host-c/eth0 leaf-1/swp3", "leaf-1/swp2 sw/swp1",
	"sw/swp2 leaf-2/swp1", "leaf-2/swp2 host-b/eth0"}

func TestAnAddressIsKnownOnBothSidesOfADevice(t *testing.T) {
	withDevices(t, "", []string{"sw"}, bridged, func(l *lab, _ *devices) {
		passed := func(from, to string, b []byte) {
			t.Helper()
			l.put(from, b)
			got := l.raw(to)
			if len(got) == 0 {
				t.Fatalf("nothing from %s came to %s", from, to)
			}
		}
		hello := frame("all", "a", "a is here")
		passed("host-a/eth0", "sw/swp1", hello)
		passed("sw/swp2", "host-b/eth0", hello)
		for _, port := range []string{"host-c/eth0", "sw/swp1"} {
			l.raw(port)
		}
		l.put("host-c/eth0", frame("a", "c", "within"))
		l.expect("a is still beside c", map[string][]string{"host-a/eth0": {"within"}})
		back := frame("a", "b", "back")
		l.put("host-b/eth0", back)
		l.expect("and behind the device for b", map[string][]string{"sw/swp2": {"back"}})
		passed("sw/swp1", "host-a/eth0", back)
	})
}

func TestIslandsJoinAndPart(t *testing.T) {
	cables := []string{"host-a/eth0 leaf-1/swp1", "leaf-1/swp9 spare/swp1", "host-b/eth0 leaf-2/swp1",
		"host-c/eth0 leaf-3/swp1", "leaf-2/swp2 sw/swp1"}
	joined := but(cables, "leaf-1/swp9 spare/swp1 to=leaf-2/swp9")
	withDevices(t, "", []string{"sw"}, cables, func(l *lab, _ *devices) {
		speak := func() {
			t.Helper()
			for _, host := range []string{"a", "b", "c"} {
				l.put("host-"+host+"/eth0", frame("all", host, ""))
			}
		}
		known := func(what string, want int) {
			t.Helper()
			if n := len(l.f.stations); n != want {
				t.Errorf("%s: %d addresses are known, want %d", what, n, want)
			}
		}
		speak()
		known("apart", 3)
		l.site(joined...)
		known("as two islands join", 1)
		speak()
		l.got("host-b/eth0")
		l.put("host-a/eth0", frame("b", "a", "across"))
		if got := l.got("host-b/eth0"); !slices.Equal(got, []string{"across"}) {
			t.Errorf("joined, b got %q", got)
		}
		l.site(but(joined, "leaf-1/swp9 spare/swp1 to=leaf-2/swp9 out")...)
		known("with the cable between them out", 3)
		l.site(cables...)
		known("as they part", 1)
	})
}

// A loop through two devices: each has a port at either leaf, so their spanning tree has to see it and block.
var looped = []string{"host-a/eth0 leaf-1/swp1", "sw-1/swp1 leaf-1/swp2", "sw-1/swp2 leaf-2/swp2", "sw-2/swp1 leaf-1/swp3",
	"sw-2/swp2 leaf-2/swp3", "host-b/eth0 leaf-2/swp1"}

func bpdu(from string) []byte {
	b := frame("all", from, "tree of "+from)
	copy(b, []byte{0x01, 0x80, 0xc2, 0, 0, 0})
	return b
}

func TestADeviceSeesALoopByItsTree(t *testing.T) {
	withDevices(t, "", []string{"sw-1", "sw-2"}, looped, func(l *lab, _ *devices) {
		l.put("sw-1/swp1", bpdu("1"))
		l.expect("the tree at one leaf", map[string][]string{"sw-2/swp1": {"tree of 1"}})
		l.put("sw-1/swp2", bpdu("1"))
		l.expect("at the other", map[string][]string{"sw-2/swp2": {"tree of 1"}})
		// So sw-2 hears sw-1 on both its ports, and blocks the second: what came to that goes no further.
		l.put("host-a/eth0", frame("all", "a", "once"))
		l.expect("a broadcast", map[string][]string{"sw-1/swp1": {"once"}, "sw-2/swp1": {"once"}})
		l.put("sw-1/swp2", frame("all", "a", "once"))
		l.expect("passed on by sw-1", map[string][]string{"host-b/eth0": {"once"}, "sw-2/swp2": {"once"}})
		l.put("host-b/eth0", frame("a", "b", "back"))
		l.expect("the answer", map[string][]string{"sw-1/swp2": {"back"}})
		l.put("sw-1/swp1", frame("a", "b", "back"))
		l.expect("and on to a", map[string][]string{"host-a/eth0": {"back"}})
	})
}

func TestSpanningTreeIsForTheDevicesAtAnIsland(t *testing.T) {
	cables := []string{"host-a/eth0 leaf-1/swp1", "sw-1/swp1 leaf-1/swp2", "leaf-1/swp9 spine/swp1", "leaf-2/swp9 spine/swp2",
		"sw-2/swp1 leaf-2/swp2", "sw-3/swp1 leaf-3/swp1", "sw-1/swp2 leaf-3/swp2"}
	withDevices(t, "", []string{"sw-1", "sw-2", "sw-3"}, cables, func(l *lab, _ *devices) {
		l.put("sw-1/swp1", bpdu("1"))
		l.expect("over the spine, and not to another island", map[string][]string{"sw-2/swp1": {"tree of 1"}})
		l.put("host-a/eth0", bpdu("a"))
		l.expect("from a host", nil)
		other := bpdu("1")
		other[5] = 2
		l.put("sw-1/swp1", other)
		l.expect("another frame for the link alone", nil)
		l.src.mu.Lock()
		l.src.state.Enclosures = map[string]fabric.Enclosure{"leaf-1": {Powered: true}}
		close(l.src.changed)
		l.src.changed = make(chan struct{})
		l.src.mu.Unlock()
		synctest.Wait()
		if err := l.f.Fail(l.Context(), fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf-1"}); err != nil {
			t.Fatal(err)
		}
		l.put("sw-1/swp1", bpdu("1"))
		l.expect("at a switch that stands", nil)
		if err := l.f.Mend(l.Context(), fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf-1"}); err != nil {
			t.Fatal(err)
		}
		// Broadcasts take nothing from the tree, which has a bound of its own.
		pass(time.Second)
		for range maxFlooded + 9 {
			l.put("sw-1/swp1", frame("all", "1", "storm"))
		}
		l.got("sw-2/swp1")
		l.got("host-a/eth0")
		l.put("sw-1/swp1", bpdu("1"))
		l.expect("after a second's broadcasts", map[string][]string{"sw-2/swp1": {"tree of 1"}})
		pass(time.Second)
		for range maxSpanning + 9 {
			l.put("sw-1/swp1", bpdu("1"))
		}
		if n := len(l.got("sw-2/swp1")); n != maxSpanning {
			t.Errorf("%d of a second passed", n)
		}
		if got := strings.Join(l.got("host-a/eth0"), ","); got != "" {
			t.Errorf("a host got %s", got)
		}
	})
}
