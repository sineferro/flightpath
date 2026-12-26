// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

func (c *aCard) lid() uint16 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.info.lid()
}

// arrives sends again and again until something gets there, as a fabric may lose it while it changes.
func (c *aCard) arrives(what string, to *aCard, text string) {
	c.Helper()
	for limit := time.After(standin.Limit); ; {
		c.send(to.lid(), text)
		select {
		case p := <-to.got:
			if string(p.Payload[8:8+len(text)]) == text {
				return
			}
		case <-time.After(50 * time.Millisecond):
		case <-limit:
			c.Fatal("nothing arrives:", what)
		}
	}
}

// asks gives the answer to a question of the card, as a program in its guest has it.
func (c *aCard) asks(lid uint16, mad []byte) []byte {
	c.Helper()
	c.asked++
	binary.BigEndian.PutUint32(mad[12:], c.asked)
	for limit := time.After(standin.Limit); ; {
		c.conn.Write(wire.Management(lid, c.lid(), pairOf(mad), mad, c.guid))
		select {
		case p := <-c.got:
			if got, _ := p.MAD(); got != nil && got[3]&isResponse != 0 && binary.BigEndian.Uint32(got[12:]) == c.asked {
				if status := got[4:6]; status[0]|status[1] != 0 {
					c.Fatalf("%x is refused: %x", mad[:24], status)
				}
				return got[attribute : attribute+blockSize]
			}
		case <-time.After(100 * time.Millisecond):
		case <-limit:
			c.Fatalf("no answer to %x", mad[:24])
		}
	}
}

// counters asks as perfquery does.
func (c *aCard) counters(lid uint16, port byte) []byte {
	c.Helper()
	mad := datagram(0x04, methodGet, 0)
	mad[17], mad[attribute+1] = 0x12, port
	return c.asks(lid, mad)
}

// sent is how many packets left by a port of a switch. No question of a card at that switch leaves by it.
func (c *aCard) sent(lid uint16, port byte) uint32 {
	c.Helper()
	return binary.BigEndian.Uint32(c.counters(lid, port)[32:])
}

// port asks for the PortInfo of one, or sets it, as ibportstate does.
func (c *aCard) port(lid uint16, number, method byte, info []byte) []byte {
	c.Helper()
	mad := datagram(classManagement, method, 0)
	mad[17], mad[23] = attrPortInfo, number
	copy(mad[attribute:], info)
	return c.asks(lid, mad)
}

// brought serves a fabric until the test ends, and waits until it is up. The next ibsim has the same name, so this one has to
// be gone by then.
func brought(t *testing.T, f *Fabric, src *site) *partition.Subnet {
	t.Helper()
	ctx, cancel := context.WithCancel(standin.Context(t))
	up, over := make(chan struct{}), make(chan error, 1)
	partitions := partitionsOf(t, f)
	go func() {
		defer close(over)
		over <- f.Serve(ctx, src, partitions, slog.New(slog.NewTextHandler(t.Output(), nil)), func() { close(up) })
	}()
	t.Cleanup(func() {
		cancel()
		for range over { //nolint:revive // until it is closed
		}
	})
	select {
	case <-up:
	case err := <-over:
		t.Fatal(err)
	}
	return partitions
}

// realCards is a fabric of two leaves on the real programs, with an ibsim that has the patches of third_party, and with cards.
// Each is of the enclosure ENCLOSURE, or ENCLOSURE=GUID.
func realCards(t *testing.T, manager string, names ...string) (*Fabric, *site, *partition.Subnet, []*aCard) {
	t.Helper()
	var ports []string
	for i, name := range names {
		enclosure, guid, given := strings.Cut(name, "=")
		if names[i] = enclosure; given {
			guid = "=" + guid
		}
		ports = append(ports, enclosure+"/hca0"+guid)
	}
	c := Config{Ibsim: os.Getenv("FLIGHTPATH_IBSIM"), Umad2sim: os.Getenv("FLIGHTPATH_UMAD2SIM"),
		OpenSM: os.Getenv("FLIGHTPATH_OPENSM"), Dir: filepath.Join(t.TempDir(), "fabric"), Speed: "NDR",
		Manager: fabric.End{Enclosure: manager, Port: "hca0"}, Adapter: adapterPorts, SwitchPort: switchPorts,
		Data: Data{Listen: standin.FreeUDP(t), Ports: dataPorts(t, ports...)}}
	if c.Ibsim == "" || c.Umad2sim == "" || c.OpenSM == "" {
		t.Skip("FLIGHTPATH_IBSIM, _UMAD2SIM and _OPENSM name no programs to run")
	}
	src := &site{changed: make(chan struct{}), read: make(chan struct{})}
	src.set(twoLeaves)
	f, err := New(c, src.state.Links)
	if err != nil {
		t.Fatal(err)
	}
	partitions := brought(t, f, src)
	var cards []*aCard
	for _, name := range names {
		card := newCard(t, uint64(f.GUIDs()[name+"/hca0"]), c.Data.Listen)
		card.connect()
		card.until(name+" is active", func() bool { return card.info.state() == stateActive && card.keys[0]&0x7f == 0x7f })
		cards = append(cards, card)
	}
	return f, src, partitions, cards
}

// switchLID waits until ibsim's tables are as they should be, and gives the LID of a switch.
func switchLID(t *testing.T, f *Fabric, name string, is func(*nodeTables) bool) uint16 {
	t.Helper()
	n := f.topology.nodes[slices.IndexFunc(f.topology.nodes, func(n *node) bool { return n.name == name })]
	for limit := time.After(standin.Limit); ; {
		b, err := os.ReadFile(f.tablesFile())
		if err != nil {
			t.Fatal(err)
		}
		// It may be read while it is written.
		if all, err := parseTables(b); err == nil && is(all[n.guid]) {
			return all[n.guid].ports[0].info.lid()
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-limit:
			t.Fatalf("the tables of %s are never so", name)
		}
	}
}

// The tables that OpenSM sets have the data of cards go its way.
func TestDataOnTheRealPrograms(t *testing.T) {
	f, src, partitions, cards := realCards(t, "d", "a=02:a5:00:00:00:00:71:01", "b", "c")
	a, b, far := cards[0], cards[1], cards[2]
	a.arrives("in one leaf", b, "near")
	a.arrives("by a spine", far, "far")

	// OpenSM gives a switch's port the limited key of the member behind it, which speaks to a full one all the same.
	const limited = 9
	if err := partitions.Add(t.Context(), partition.Keyed{Key: limited, Members: []partition.Member{
		{GUID: f.GUIDs()["a/hca0"]}, {GUID: f.GUIDs()["c/hca0"], Full: true}}}); err != nil {
		t.Fatal(err)
	}
	a.until("it has its limited key", func() bool { return bytes.Contains(a.keys[:], []byte{0, limited}) })
	far.until("the other has a full one", func() bool { return bytes.Contains(far.keys[:], []byte{0x80, limited}) })
	a.key = limited
	a.arrives("from a limited member to a full one", far, "limited")
	a.key = 0
	if err := partitions.Remove(t.Context(), limited, []partition.GUID{f.GUIDs()["a/hca0"], f.GUIDs()["c/hca0"]}); err != nil {
		t.Fatal(err)
	}

	// Each spine in turn is the only way, and the port to it counts all that goes there. OpenSM itself sends less.
	for _, way := range []struct {
		out  int // of the cables
		port byte
	}{{5, 3}, {3, 4}} {
		cables := append([]string(nil), twoLeaves...)
		cables[way.out] += " down"
		src.set(cables)
		lid := switchLID(t, f, "leaf-1", func(n *nodeTables) bool { return n.unicast[far.lid()] == way.port })
		a.arrives("by the only spine", far, fmt.Sprint("by ", way.port))
		const packets = 500
		before := a.sent(lid, way.port)
		for i := range packets {
			a.arrives("one of many", far, fmt.Sprintf("%d by %d.", i, way.port))
		}
		for limit := time.After(standin.Limit); a.sent(lid, way.port) < before+packets; {
			select {
			case <-time.After(10 * time.Millisecond):
			case <-limit:
				t.Fatalf("port %d does not count what it sends", way.port)
			}
		}
		src.set(twoLeaves)
	}

	cut := append([]string(nil), twoLeaves...)
	cut[2] += " down"
	// Meanwhile ibsim cannot write its tables, as on a disk that is full.
	for os.Mkdir(f.tablesFile(), 0o700) != nil {
		os.Remove(f.tablesFile())
	}
	src.set(cut)
	for limit := time.After(standin.Limit); ; {
		said, err := os.ReadFile(filepath.Join(f.Dir, "ibsim.log"))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(said, []byte("cannot write the tables")) {
			break
		}
		select {
		case <-time.After(10 * time.Millisecond):
		case <-limit:
			t.Fatal("ibsim writes its tables")
		}
	}
	if err := os.Remove(f.tablesFile()); err != nil {
		t.Fatal(err)
	}
	far.until("its cable is out", func() bool { return !far.up })
	src.set(twoLeaves)
	far.connect()
	far.until("it is back", func() bool { return far.info.state() == stateActive })
	far.arrives("back again", a, "back")

	// An OpenSM knows of no group that was joined before it.
	a.mu.Lock()
	before := a.registered
	a.mu.Unlock()
	port := []partition.GUID{f.GUIDs()["b/hca0"]}
	for key := range partition.PKey(cardKeys) {
		p := partition.Keyed{Key: key + 1, Members: []partition.Member{{GUID: port[0], Full: true}}}
		if err := partitions.Add(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		// A key that is gone before flightpath looks takes no place.
		for text, limit := partitionsFile([]partition.Keyed{p}), time.After(standin.Limit); ; {
			if b, err := os.ReadFile(f.partitionsPath()); err == nil && bytes.Equal(b, text) {
				break
			}
			select {
			case <-time.After(time.Millisecond):
			case <-limit:
				t.Fatalf("the P_Key %d is not told", p.Key)
			}
		}
		if err := partitions.Remove(t.Context(), p.Key, port); err != nil {
			t.Fatal(err)
		}
	}
	a.until("the programs of all ports register anew with the next OpenSM", func() bool { return a.registered > before })
}

// What a guest sees of its link, and does to it: a card at the port of OpenSM and another one.
func TestLinksOnTheRealPrograms(t *testing.T) {
	const (
		linkDowned   = 7 // of PortCounters
		widthEnabled = 29
		widthActive  = 31
		leafPort     = 2 // of b
	)
	f, src, _, cards := realCards(t, "a", "a", "b")
	a, b := cards[0], cards[1]
	cut := append([]string(nil), twoLeaves...)
	cut[1] += " down"
	cutAndBack := func(when string) {
		t.Helper()
		src.set(cut)
		b.until("the cable is out "+when, func() bool { return !b.up })
		src.set(twoLeaves)
		b.until("the cable is back "+when, func() bool { return b.info.state() == stateActive })
	}
	cutAndBack("at first")
	leaf := switchLID(t, f, "leaf-1", func(n *nodeTables) bool { return n.ports[0].info.lid() != 0 })
	if card, port := b.counters(b.lid(), 1)[linkDowned], b.counters(leaf, leafPort)[linkDowned]; card != 1 || port != 1 {
		t.Errorf("the link went down once, and the card counts %d and the switch %d", card, port)
	}

	// A width is set at one end, and then all is set as it was at the other, as OpenSM does.
	setting := func(info []byte, width byte) []byte {
		data := bytes.Clone(info)
		data[widthEnabled], data[32], data[33] = width, 0, 0 // no change of the state
		return data
	}
	own, other := b.port(b.lid(), 1, methodGet, nil), b.port(leaf, leafPort, methodGet, nil)
	b.port(b.lid(), 1, methodSet, setting(own, 1))
	b.port(leaf, leafPort, methodSet, setting(other, other[widthEnabled]))
	b.until("the card has one lane", func() bool { return b.info[widthActive] == 1 })
	if got := b.port(leaf, leafPort, methodGet, nil); got[widthActive] != 1 || got[widthEnabled] != other[widthEnabled] {
		t.Errorf("at the switch the width is %d, and %d are enabled", got[widthActive], got[widthEnabled])
	}

	// As ibping asks, of the port of OpenSM: it has no answer, and OpenSM outlives it.
	manager := childOf(t, "opensm")
	b.conn.Write(wire.Management(a.lid(), b.lid(), 1, datagram(0x32, methodGet, 0), b.guid))
	b.counters(leaf, leafPort) // so ibsim has had the question before it
	cutAndBack("after a question to OpenSM")
	if now := childOf(t, "opensm"); now != manager {
		t.Error("a question ended OpenSM")
	}

	if err := syscall.Kill(manager, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	cutAndBack("without OpenSM, which is started again")
	if width := b.port(b.lid(), 1, methodGet, nil)[widthActive]; width != 1 {
		t.Errorf("after all that the width is %d", width)
	}
}

// childOf is a program that this process has started.
func childOf(t *testing.T, name string) int {
	t.Helper()
	all, err := filepath.Glob("/proc/[0-9]*/stat")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range all {
		var pid, parent int
		var comm, state string
		stat, _ := os.ReadFile(path)
		n, _ := fmt.Sscan(string(stat), &pid, &comm, &state, &parent)
		if n == 4 && comm == "("+name+")" && parent == os.Getpid() {
			return pid
		}
	}
	t.Fatalf("no %s runs", name)
	return 0
}
