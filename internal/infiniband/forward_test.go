// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/libhootl/net/iblink"
)

// managed is a fabric as a subnet manager would leave it: every link active, a LID for each adapter's port, and a way to it from
// each switch. The adapters' LIDs are those of their names: a is 10, b is 11.
type managed struct {
	topology *topology
	links    []fabric.Link
	tables   map[uint64]*nodeTables
	tallies  map[port]*tally
	full     bool // there is room for nothing
}

const aGroup = iblink.Multicast + 37

func newManaged(t testing.TB, cables ...string) *managed {
	t.Helper()
	m := &managed{links: cabled(cables...), tables: map[uint64]*nodeTables{}, tallies: map[port]*tally{}}
	var err error
	if m.topology, err = newTopology(m.links, adapterPorts, switchPorts); err != nil {
		t.Fatal(err)
	}
	for _, n := range m.topology.nodes {
		of := &nodeTables{masks: 1, ports: make([]portTables, n.size()+1)}
		if n.isSwitch {
			of.unicast, of.groups = bytes.Repeat([]byte{0xff}, 40), make([]byte, allGroups*2)
		} else {
			of.masks = 0
		}
		for i := range of.ports {
			p := &of.ports[i]
			if p.keys = binary.BigEndian.AppendUint16(nil, 0xffff); i > 0 || n.isSwitch {
				p.info[32], p.info[33] = stateActive, linkUp<<4
			} else {
				p.keys = nil
			}
		}
		if !n.isSwitch {
			binary.BigEndian.PutUint16(of.ports[1].info[16:], lidNamed(n.name))
		}
		m.tables[n.guid] = of
	}
	for _, to := range m.topology.adapters() {
		// Away from the adapter, by the shortest way and the lowest port.
		for from, seen := []port{to.ports[1]}, map[*node]bool{to: true}; len(from) > 0; from = from[1:] {
			at := from[0]
			if at.isSwitch && !seen[at.node] {
				seen[at.node] = true
				m.tables[at.guid].unicast[lidNamed(to.name)] = byte(at.number)
				for _, number := range slices.Sorted(maps.Keys(at.ports)) {
					from = append(from, at.ports[number])
				}
			}
		}
	}
	return m
}

func lidNamed(name string) uint16 { return uint16(name[0]-'a') + 10 }

func (m *managed) node(name string) *node {
	return m.topology.nodes[slices.IndexFunc(m.topology.nodes, func(n *node) bool { return n.name == name })]
}

func (m *managed) of(name string) *nodeTables { return m.tables[m.node(name).guid] }

// join has a switch send a group's packets out at ports.
func (m *managed) join(name string, ports ...int) {
	const at = (aGroup - iblink.Multicast) * 2 // there is one mask
	groups := m.of(name).groups
	for _, p := range ports {
		binary.BigEndian.PutUint16(groups[at:], binary.BigEndian.Uint16(groups[at:])|1<<p)
	}
}

// send gives where a packet arrives, as NAME by LAST/PORT after DELAY.
func (m *managed) send(from string, p iblink.Packet) []string {
	all := []string{}
	m.topology.newPlan(m.tables, m.links, m.tallies)[port{m.node(from), 1}].send(p, func(at *end, delay time.Duration) bool {
		last := at.other
		if at.name == from {
			last = at
		}
		all = append(all, fmt.Sprintf("%s by %s/%d after %v", at.name, last.name, last.number, delay))
		return !m.full
	})
	return all
}

// counts gives what is not 0, by enclosure/port, and forgets it.
func (m *managed) counts() map[string]count {
	all := map[string]count{}
	for at, t := range m.tallies {
		if t.count != (count{}) {
			all[fmt.Sprintf("%s/%d", at.name, at.number)] = t.count
			t.count = count{}
		}
	}
	return all
}

var twoLeaves = []string{"a/hca0 leaf-1/p1", "b/hca0 leaf-1/p2", "c/hca0 leaf-2/p1", "leaf-1/p3 spine-1/p1",
	"leaf-2/p3 spine-1/p2", "leaf-1/p4 spine-2/p1", "leaf-2/p4 spine-2/p2", "d/hca0 leaf-1/p6"}

func TestSend(t *testing.T) {
	const words = 100
	out, in := count{sentWords: words, sent: 1}, count{gotWords: words, got: 1}
	outGroup, inGroup := count{sentWords: words, sent: 1, sentGroup: 1}, count{gotWords: words, got: 1, gotGroup: 1}
	with := func(c count, change func(*count)) count { change(&c); return c }
	toSpine := map[string]count{"a/hca0/1": out, "leaf-1/1": in, "leaf-1/3": out, "spine-1/1": in}
	and := func(m map[string]count, more map[string]count) map[string]count {
		m = maps.Clone(m)
		maps.Copy(m, more)
		return m
	}
	allTheWay := and(toSpine, map[string]count{"spine-1/2": out, "leaf-2/3": in, "leaf-2/1": out, "c/hca0/1": in})
	for _, c := range []struct {
		name    string
		change  func(m *managed)
		to, key uint16
		arrives string
		counts  map[string]count
	}{
		{"by the spine", nil, 12, 0xffff, "c/hca0 by leaf-2/1 after 0s", allTheWay},
		{"in one leaf", nil, 11, 0xffff, "b/hca0 by leaf-1/2 after 0s",
			map[string]count{"a/hca0/1": out, "leaf-1/1": in, "leaf-1/2": out, "b/hca0/1": in}},
		{"by the other spine, as the table has it", func(m *managed) { m.of("leaf-1").unicast[12] = 4 }, 12, 0xffff,
			"c/hca0 by leaf-2/1 after 0s", map[string]count{"a/hca0/1": out, "leaf-1/1": in, "leaf-1/4": out, "spine-2/1": in,
				"spine-2/2": out, "leaf-2/4": in, "leaf-2/1": out, "c/hca0/1": in}},
		{"a wrong table is a wrong way", func(m *managed) { m.of("leaf-1").unicast[12] = 2 }, 12, 0xffff,
			"b/hca0 by leaf-1/2 after 0s", map[string]count{"a/hca0/1": out, "leaf-1/1": in, "leaf-1/2": out, "b/hca0/1": in}},
		{"to itself", nil, 10, 0xffff, "a/hca0 by a/hca0/1 after 0s", nil},
		{"to one of its own LIDs", func(m *managed) { m.of("a/hca0").ports[1].info[34] = 2 }, 13, 0xffff,
			"a/hca0 by a/hca0/1 after 0s", nil},
		{"to a LID that the table does not have", func(m *managed) { m.of("spine-1").unicast[12] = 0xff }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/1": with(in, func(c *count) { c.relayErrors = 1 })})},
		{"to a LID above the table", func(m *managed) { m.of("spine-1").unicast = m.of("spine-1").unicast[:12] }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/1": with(in, func(c *count) { c.relayErrors = 1 })})},
		{"back to where it came from", func(m *managed) { m.of("spine-1").unicast[12] = 1 }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/1": with(in, func(c *count) { c.relayErrors = 1 })})},
		{"to a switch itself", func(m *managed) { m.of("spine-1").unicast[12] = 0 }, 12, 0xffff, "", toSpine},
		{"a port on the way is armed", func(m *managed) { m.of("spine-1").ports[2].info[32] = stateArmed }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/2": {discards: 1}})},
		{"its other end is", func(m *managed) { m.of("leaf-2").ports[3].info[32] = stateInit }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/2": {discards: 1}})},
		{"a cable on the way is out, and ibsim not told yet", func(m *managed) { m.links[4].Up = false }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/2": {discards: 1}})},
		{"a plug is in a wrong port", func(m *managed) { m.links[4].To = fabric.End{Enclosure: "x", Port: "p9"} }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/2": {discards: 1}})},
		{"the sender is not active", func(m *managed) { m.of("a/hca0").ports[1].info[32] = stateArmed }, 12, 0xffff, "", nil},
		{"a port without a cable", func(m *managed) { m.of("leaf-1").unicast[12] = 5 }, 12, 0xffff, "",
			map[string]count{"a/hca0/1": out, "leaf-1/1": in, "leaf-1/5": {discards: 1}}},
		{"all of it is lost", func(m *managed) { m.links[4].Loss = 1 }, 12, 0xffff, "",
			and(toSpine, map[string]count{"spine-1/2": out, "leaf-2/3": {errors: 1}})},
		{"no room for it at flightpath", func(m *managed) { m.full = true }, 12, 0xffff, "c/hca0 by leaf-2/1 after 0s",
			and(toSpine, map[string]count{"spine-1/2": out, "leaf-2/3": in, "leaf-2/1": {discards: 1}})},
		{"delays add up", func(m *managed) {
			m.links[0].Delay, m.links[4].Delay = time.Millisecond, 2*time.Millisecond
		}, 12, 0xffff, "c/hca0 by leaf-2/1 after 3ms", allTheWay},
		{"a P_Key that the first switch does not let in", func(m *managed) { m.of("leaf-1").ports[1].info[43] = 8 }, 12, 0x8005,
			"", map[string]count{"a/hca0/1": out, "leaf-1/1": with(in, func(c *count) { c.gotConstraints = 1 })}},
		{"one that the last does not let out", func(m *managed) { m.of("leaf-2").ports[1].info[43] = 4 }, 12, 0x8005, "",
			and(allTheWay, map[string]count{"leaf-2/1": {sentConstraints: 1}, "c/hca0/1": {}})},
		{"one that nobody looks at", nil, 12, 0x8005, "c/hca0 by leaf-2/1 after 0s", allTheWay},
		{"one that both let pass", func(m *managed) {
			m.of("leaf-1").ports[1].info[43], m.of("leaf-2").ports[1].info[43] = 0xc, 0xc
			m.of("leaf-1").ports[1].keys, m.of("leaf-2").ports[1].keys = []byte{0xff, 0xff, 0x80, 5}, []byte{0, 0, 0, 5}
		}, 12, 0x8005, "c/hca0 by leaf-2/1 after 0s", allTheWay},
		{"from a limited member, whose own key OpenSM gives the switch's port", func(m *managed) {
			m.of("leaf-1").ports[1].info[43], m.of("leaf-2").ports[1].info[43] = 0xc, 0xc
			m.of("leaf-1").ports[1].keys, m.of("leaf-2").ports[1].keys = []byte{0, 5}, []byte{0x80, 5}
		}, 12, 5, "c/hca0 by leaf-2/1 after 0s", allTheWay},
		{"from a limited member to another", func(m *managed) {
			m.of("leaf-1").ports[1].info[43], m.of("leaf-2").ports[1].info[43] = 0xc, 0xc
			m.of("leaf-1").ports[1].keys, m.of("leaf-2").ports[1].keys = []byte{0, 5}, []byte{0, 5}
		}, 12, 5, "", and(allTheWay, map[string]count{"leaf-2/1": {sentConstraints: 1}, "c/hca0/1": {}})},
		{"to a group", func(m *managed) {
			m.join("leaf-1", 1, 2, 3)
			m.join("spine-1", 1, 2)
			m.join("leaf-2", 1, 3)
		}, aGroup, 0xffff, "b/hca0 by leaf-1/2 after 0s, c/hca0 by leaf-2/1 after 0s",
			map[string]count{"a/hca0/1": outGroup, "leaf-1/1": inGroup, "leaf-1/2": outGroup, "b/hca0/1": inGroup,
				"leaf-1/3": outGroup, "spine-1/1": inGroup, "spine-1/2": outGroup, "leaf-2/3": inGroup, "leaf-2/1": outGroup,
				"c/hca0/1": inGroup}},
		{"to a group that nobody is in", nil, aGroup, 0xffff, "", map[string]count{"a/hca0/1": outGroup, "leaf-1/1": inGroup}},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newManaged(t, twoLeaves...)
			if c.change != nil {
				c.change(m)
			}
			p := iblink.Packet{Local: iblink.Local{To: c.to}, Key: c.key, Words: words}
			if got := strings.Join(m.send("a/hca0", p), ", "); got != c.arrives {
				t.Errorf("it arrives at %q, want %q", got, c.arrives)
			}
			want := maps.Clone(c.counts)
			maps.DeleteFunc(want, func(_ string, c count) bool { return c == count{} })
			if got := m.counts(); len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
				t.Errorf("the ports count\n%v, want\n%v", got, want)
			}
		})
	}
}

// Tables that lead round and round end a packet, and one for a group that comes back many times over.
func TestLoops(t *testing.T) {
	ring := []string{"a/hca0 s1/p1", "s1/p2 s2/p1", "s2/p2 s3/p1", "s3/p2 s1/p3"}
	m := newManaged(t, ring...)
	for _, s := range []string{"s1", "s2", "s3"} {
		m.of(s).unicast[20] = 2
	}
	if got := m.send("a/hca0", iblink.Packet{Local: iblink.Local{To: 20}, Key: 0xffff, Words: 1}); len(got) > 0 {
		t.Errorf("it arrives at %q", got)
	}
	sent, discards := 0, 0
	for _, c := range m.counts() {
		sent, discards = sent+int(c.sent), discards+int(c.discards)
	}
	if sent != maxHops+1 || discards != 1 {
		t.Errorf("it was sent %d times and dropped %d times", sent, discards)
	}
	for _, s := range []string{"s1", "s2", "s3"} {
		m.join(s, 1, 2, 3)
	}
	toGroup := iblink.Packet{Local: iblink.Local{To: aGroup}, Key: 0xffff, Words: 1}
	if got := m.send("a/hca0", toGroup); len(got) == 0 || len(got) > maxHops {
		t.Errorf("%d arrive", len(got))
	}
}

func TestLosesAShare(t *testing.T) {
	arrive := func(cable int, to string) (all []bool) {
		m := newManaged(t, twoLeaves...)
		m.links[cable].Loss = 0.25
		for range 4000 {
			all = append(all, len(m.send("a/hca0", iblink.Packet{Local: iblink.Local{To: lidNamed(to)}, Words: 1})) == 1)
		}
		if c := m.counts()[to+"/1"]; int(c.got)+int(c.errors) != 4000 {
			t.Errorf("of 4000 it counts %+v", c)
		}
		return all
	}
	first := arrive(1, "b/hca0")
	lost := 0
	for _, arrived := range first {
		if !arrived {
			lost++
		}
	}
	if lost < 900 || lost > 1100 {
		t.Errorf("%d of 4000 are lost", lost)
	}
	if !slices.Equal(first, arrive(1, "b/hca0")) {
		t.Error("another run loses others")
	}
	// The one is at another port of the same switch, and the other at a port of another.
	if slices.Equal(first, arrive(7, "d/hca0")) || slices.Equal(first, arrive(2, "c/hca0")) {
		t.Error("two cables lose the same packets")
	}
}

func TestHolds(t *testing.T) {
	for _, c := range []struct {
		keys string
		key  uint16
		has  bool
	}{
		{"\xff\xff", 0xffff, true}, {"\xff\xff", 0x7fff, true}, {"\x7f\xff", 0xffff, true}, {"\x7f\xff", 0x7fff, false},
		{"\xff\xff\x80\x05", 5, true}, {"\xff\xff\x80\x05", 6, false}, {"\x00\x00", 0x8000, false}, {"", 0xffff, false},
	} {
		if holds([]byte(c.keys), c.key) != c.has {
			t.Errorf("%x has %x: %t", c.keys, c.key, !c.has)
		}
	}
	if !holds(nil, 5) {
		t.Error("nobody looks, and it is dropped")
	}
}

func TestGroup(t *testing.T) {
	n := &nodeTables{masks: 3, groups: make([]byte, 3*allGroups*2)}
	// LID 37 is the fifth of the second block, and port 33 the second of the third mask.
	n.groups[(1*3+2)*64+5*2+1] = 2
	for port := range 255 {
		for _, lid := range []uint16{iblink.Multicast + 5, aGroup, aGroup + 1, aGroup + allGroups} {
			if got, want := n.group(lid, port), lid == aGroup && port == 33; got != want {
				t.Errorf("group %x goes out at %d: %t", lid, port, got)
			}
		}
	}
}

func TestMore(t *testing.T) {
	if more(1) != 2 || more(0xffff) != 0xffff {
		t.Error("it does not count, or begins again")
	}
}

func (m *managed) written(reregisters uint32) []byte {
	number := func(b []byte, n int) []byte { return binary.NativeEndian.AppendUint32(b, uint32(n)) }
	b := number(nil, len(m.topology.nodes))
	for _, n := range m.topology.nodes {
		of, kind, first := m.tables[n.guid], 1, 1
		if n.isSwitch {
			kind, first = 2, 0
		}
		b = binary.NativeEndian.AppendUint64(b, n.guid)
		for _, v := range []int{kind, len(of.ports) - 1, len(of.unicast), of.masks} {
			b = number(b, v)
		}
		b = append(append(b, of.unicast...), of.groups...)
		for _, p := range of.ports[first:] {
			b = append(number(number(b, int(p.reregisters+reregisters)), len(p.keys)/2), p.info[:]...)
			b = append(b, p.keys...)
		}
	}
	return b
}

func TestParseTables(t *testing.T) {
	m := newManaged(t, twoLeaves...)
	m.of("leaf-1").ports[2].reregisters = 7
	b := m.written(0)
	got, err := parseTables(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range m.topology.nodes {
		has, want := got[n.guid], m.tables[n.guid]
		if !bytes.Equal(has.unicast, want.unicast) || !bytes.Equal(has.groups, want.groups) || has.masks != want.masks ||
			len(has.ports) != len(want.ports) {
			t.Fatalf("%s is another", n.name)
		}
		for i, p := range want.ports {
			if h := has.ports[i]; h.info != p.info || h.reregisters != p.reregisters || !bytes.Equal(h.keys, p.keys) {
				t.Errorf("%s/%d is %+v, want %+v", n.name, i, h, p)
			}
		}
	}
	for size := range b {
		if _, err := parseTables(b[:size]); err == nil {
			t.Fatalf("%d of %d bytes are taken", size, len(b))
		}
	}
	if _, err := parseTables(append(b, 0)); err == nil {
		t.Error("a byte more is taken")
	}
}

func FuzzParseTables(f *testing.F) {
	f.Add(newManaged(f, twoLeaves...).written(1))
	f.Add([]byte{0, 0, 0, 0})
	f.Fuzz(func(_ *testing.T, b []byte) {
		all, _ := parseTables(b)
		for _, n := range all {
			n.group(0xffff, 254)
		}
	})
}
