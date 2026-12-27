// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
	"github.com/sineferro/flightpath/internal/partition"
	"github.com/sineferro/flightpath/internal/standin"
)

// aCard is a card, by what wire says and by the rules that a port has for its state.
type aCard struct {
	*testing.T
	guid  uint64
	conn  *net.UDPConn
	got   chan wire.Packet // what is neither a command nor a question of a manager
	key   uint16           // the P_Key that it sends with, 0 for the default one
	asked uint32           // the last question of its guest

	mu         sync.Mutex
	changed    chan struct{}
	up         bool
	downs      int
	info       portInfo
	keys       [blockSize]byte
	registered int  // times that it was asked to
	deaf       int  // questions that it does not hear
	stubborn   bool // it answers, and does nothing
	sets       int
	waits      bool   // it keeps to credits
	may        uint64 // the last of them
	credits    int
}

func newCard(t *testing.T, guid uint64, hub string) *aCard {
	t.Helper()
	at, err := net.ResolveUDPAddr("udp4", hub)
	if err != nil {
		t.Fatal(err)
	}
	c := &aCard{T: t, guid: guid, got: make(chan wire.Packet, 10000), changed: make(chan struct{})}
	if c.conn, err = net.DialUDP("udp4", nil, at); err != nil {
		t.Fatal(err)
	}
	c.info[32], c.info[63] = 1, 8
	t.Cleanup(func() { c.conn.Close() })
	go c.read()
	return c
}

func (c *aCard) read() {
	for b := make([]byte, wire.MaxSize); ; {
		n, err := c.conn.Read(b)
		if n == 0 && strings.Contains(fmt.Sprint(err), "closed") {
			return
		} else if err != nil {
			continue // nobody was there yet
		}
		p, err := wire.Parse(bytes.Clone(b[:n]))
		if err != nil {
			c.Errorf("a card gets %x", b[:n])
			continue
		}
		c.mu.Lock()
		if mad, _ := p.MAD(); p.Command != 0 {
			c.command(p.Command, p.Bytes)
		} else if mad != nil && mad[1] == classDirected && mad[3]&isResponse == 0 {
			if c.deaf--; c.deaf < 0 {
				c.manage(mad)
			}
		} else {
			c.got <- p
		}
		close(c.changed)
		c.changed = make(chan struct{})
		c.mu.Unlock()
	}
}

func (c *aCard) command(command wire.Command, bytes uint64) {
	if command == wire.Credit {
		if c.may, c.credits = bytes, c.credits+1; !c.waits {
			c.Error("a card that never said that it waits is told of credits")
		}
		return
	}
	switch up := command == wire.ConnectAck; {
	case up && !c.up:
		c.up, c.info[32] = true, stateInit
	case !up && c.up:
		c.up, c.info[32], c.downs = false, 1, c.downs+1
	}
}

func (c *aCard) manage(mad []byte) {
	if mad[6] != 1 || mad[7] != 1 || mad[0] != 1 || mad[2] != 1 {
		c.Errorf("a manager asks %x", mad[:64])
	}
	data := mad[64:128]
	has := map[byte][]byte{attrPortInfo: c.info[:], attrPKeys: c.keys[:]}[mad[17]]
	if mad[3] == methodSet {
		c.sets++
		if state := c.info.state(); mad[17] == attrPortInfo && !c.stubborn {
			copy(c.info[:], data)
			c.info[63] = 8 // its only rate
			to := c.info.state()
			switch {
			case to == 0:
				to = state
			case to == 1:
				to = stateInit
			case to <= state: // asked for again, which changes nothing
				to = state
			case to > state+1:
				c.Errorf("from the state %d it is set to %d", state, to)
			}
			c.info[32] = data[32]&0xf0 | to
			if data[51]&reregister != 0 {
				c.registered++
			}
		} else if !c.stubborn {
			copy(c.keys[:], data)
		}
	}
	mad[3], mad[4] = 0x81, 0x80
	copy(data, has)
	c.conn.Write(wire.Management(wire.Permissive, wire.Permissive, 0, mad, c.guid))
}

// until waits for something to be so.
func (c *aCard) until(what string, is func() bool) {
	c.Helper()
	for limit := time.After(standin.Limit); ; {
		c.mu.Lock()
		now, changed := is(), c.changed
		c.mu.Unlock()
		if now {
			return
		}
		select {
		case <-changed:
		case <-limit:
			c.Fatalf("in vain: %s, with up %t, %d sets and %x", what, c.up, c.sets, c.info)
		}
	}
}

func (c *aCard) isActive(lid uint16) {
	c.Helper()
	c.until("it is active", func() bool { return c.info.state() == stateActive && c.info.lid() == lid })
}

func (c *aCard) connect() { c.conn.Write(wire.Link(wire.Connect, c.guid)) }

// send gives a packet to a queue pair that is no manager's, with some text.
func (c *aCard) send(to uint16, text string) {
	b := wire.Management(to, 1, 1, []byte(text), c.guid)
	b[8+7] = 77
	if c.key != 0 {
		binary.BigEndian.PutUint16(b[8+2:], c.key)
	}
	c.conn.Write(b)
}

func (c *aCard) gets(text string) {
	c.Helper()
	p := standin.Wait(c, text, c.got)
	if !bytes.Contains(p.Payload, []byte(text)) {
		c.Fatalf("it gets %q, want %q", p.Payload[8:30], text)
	}
}

// lab is a hub with a stand-in for ibsim.
type lab struct {
	*managed
	*sockets
	fabric   *Fabric
	hub      *hub
	leave    func()
	log      *record
	registry uint32
	looks    chan time.Time // each lookSoon, where driven is given to newLab
	again    chan time.Time // each askAgain
	ticks    int
}

// record is a log that is read while it is written.
type record struct {
	mu      sync.Mutex
	text    strings.Builder
	changed chan struct{}
}

func (r *record) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	close(r.changed)
	r.changed = make(chan struct{})
	return r.text.Write(b)
}

func (r *record) read() (string, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.text.String(), r.changed
}

func (r *record) String() string { s, _ := r.read(); return s }

// lines are those with all of the words.
func (r *record) lines(words ...string) (all []string) {
	for line := range strings.Lines(r.String()) {
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(line, w) }) {
			all = append(all, line)
		}
	}
	return all
}

// says waits for a line.
func (l *lab) says(words ...string) {
	l.Helper()
	for {
		_, changed := l.log.read()
		if len(l.log.lines(words...)) > 0 {
			return
		}
		standin.Wait(l, fmt.Sprint("a line with ", words), changed)
	}
}

// driven has the hub look when tick has it, and ibsim be told of nothing.
func driven(l *lab) {
	l.looks, l.again = make(chan time.Time), make(chan time.Time)
	l.fabric.after = func(d time.Duration) <-chan time.Time {
		switch d {
		case lookSoon:
			return l.looks
		case askAgain:
			return l.again
		case tellEvery:
			return nil
		}
		return time.After(d)
	}
}

// tick returns once the look before it is over.
func (l *lab) tick() {
	l.Helper()
	select {
	case l.looks <- time.Time{}:
		l.ticks++
	case <-time.After(standin.Limit):
		l.Fatal("the hub does not look")
	}
}

func (l *lab) ticksUntil(words ...string) {
	l.Helper()
	for limit := l.ticks + 10000; len(l.log.lines(words...)) == 0; l.tick() {
		if l.ticks > limit {
			l.Fatalf("in vain: %q", words)
		}
	}
}

// newLab has a card at a, b and c, and none at d.
func newLab(t *testing.T, change func(*lab)) *lab {
	t.Helper()
	m := newManaged(t, twoLeaves...)
	f, err := New(Config{Ibsim: "/", Umad2sim: "/", OpenSM: "/", Dir: t.TempDir(), Speed: "NDR",
		Manager: fabric.End{Enclosure: "a", Port: "hca0"}, Adapter: adapterPorts, SwitchPort: switchPorts,
		// The cards of a test that runs beside this one have the same GUIDs, and would join at a port that one of theirs had.
		Data: Data{Listen: standin.OwnAddress(), Ports: dataPorts(t, "a/hca0", "b/hca0", "c/hca0")}}, m.links)
	if err != nil {
		t.Fatal(err)
	}
	f.socket = fmt.Sprintf("%s-%x", f.socket, guid(t.Name()))
	m.topology = f.topology
	l := &lab{managed: m, sockets: simSockets(t, f), fabric: f}
	if change != nil {
		change(l)
	}
	l.change(func() {})
	l.join()
	t.Cleanup(func() { l.leave() })
	return l
}

func (l *lab) join() {
	l.Helper()
	l.log = &record{changed: make(chan struct{})}
	h, leave, err := l.fabric.join(l.Context(), slog.New(slog.NewTextHandler(io.MultiWriter(l.log, l.Output()), nil)))
	if err != nil {
		l.Fatal(err)
	}
	l.hub, l.leave = h, sync.OnceFunc(leave)
	h.follow(nil, l.links)
}

// change is one of the tables, as OpenSM makes it.
func (l *lab) change(what func()) {
	l.Helper()
	l.set(func() {
		what()
		if err := os.WriteFile(l.fabric.tablesFile(), l.written(l.registry), 0o600); err != nil {
			l.Fatal(err)
		}
		l.changes++
		l.tell()
	})
}

// keeps waits until the file has these cards and no others, and gives it.
func (l *lab) keeps(names ...string) []byte {
	l.Helper()
	want := map[partition.GUID]bool{}
	for _, name := range names {
		want[l.node(name).portGUID()] = true
	}
	for end := time.Now().Add(standin.Limit); ; time.Sleep(time.Millisecond) {
		all := map[partition.GUID]netip.AddrPort{}
		b, err := os.ReadFile(l.hub.file())
		if err == nil {
			err = json.Unmarshal(b, &all)
		}
		if err == nil && maps.EqualFunc(all, want, func(netip.AddrPort, bool) bool { return true }) {
			return b
		}
		if time.Now().After(end) {
			l.Fatalf("%s is kept, %v, want %q", b, err, names)
		}
	}
}

func (l *lab) address() string { return l.hub.conn.LocalAddr().String() }

func (l *lab) card(name string) *aCard {
	l.Helper()
	c := newCard(l.T, uint64(l.node(name).portGUID()), l.address())
	c.connect()
	return c
}

func (l *lab) active(name string) *aCard {
	l.Helper()
	c := l.card(name)
	c.isActive(lidNamed(name))
	return c
}

func TestCardIsAsThePort(t *testing.T) {
	var port *portTables
	l := newLab(t, func(l *lab) {
		port = &l.of("b/hca0").ports[1]
		port.keys = []byte{0xff, 0xff, 0x80, 5}
		copy(port.info[8:], "\xfe\x80\x00\x00\x00\x00\x00\x01")
		port.info[19], port.info[36], port.info[43], port.info[63] = 9, 0x53, 0x40, 15
		l.registry = 1
		driven(l) // as a look between a question and its answer asks again
	})
	c := l.active("b/hca0")
	c.until("it has the P_Keys", func() bool { return bytes.HasPrefix(c.keys[:], port.keys) })
	c.until("its programs register", func() bool { return c.registered == 1 })
	if c.info[8] != 0xfe || c.info[19] != 9 || c.info[36] != 0x53 || c.info[43] != 0x40 {
		t.Errorf("it has %x", c.info)
	}
	for _, change := range []struct {
		what   string
		change func()
		is     func() bool
	}{
		{"another LID", func() { port.info[17] = 77 }, func() bool { return c.info.lid() == 77 }},
		{"another manager", func() { port.info[19] = 3 }, func() bool { return c.info[19] == 3 }},
		{"LIDs for more ways", func() { port.info[34] = 2 }, func() bool { return c.info[34] == 2 }},
		{"another MTU", func() { port.info[36] = 0x43 }, func() bool { return c.info[36] == 0x43 }},
		{"another number of lanes", func() { port.info[43] = 0x20 }, func() bool { return c.info[43] == 0x20 }},
		{"another width", func() { port.info[29] = 1 }, func() bool { return c.info[29] == 1 }},
		{"another P_Key", func() { port.keys[3] = 6 }, func() bool { return c.keys[3] == 6 }},
		{"a new manager", func() { l.registry++ }, func() bool { return c.registered == 2 }},
		{"a link that trains again", func() { port.info[32] = stateInit }, func() bool { return c.info.state() == stateInit }},
		{"one that is armed", func() { port.info[32] = stateArmed }, func() bool { return c.info.state() == stateArmed }},
		{"one that is active", func() { port.info[32] = stateActive }, func() bool { return c.info.state() == stateActive }},
		{"no link", func() { port.info[32], port.info[33] = 1, 2<<4 }, func() bool { return c.downs == 1 }},
	} {
		l.change(change.change)
		c.until(change.what, change.is)
	}
	c.connect() // as a card does each second, and a cable that is out leaves it without an answer
	l.change(func() { port.info[32], port.info[33] = stateActive, linkUp<<4 })
	c.isActive(77)
	if c.registered != 2 {
		t.Errorf("its programs were asked to register %d times", c.registered)
	}
}

// What is lost on the way to a card, or back, is made good. Once all is as it should be, nothing is set.
func TestCardIsToldAgain(t *testing.T) {
	l := newLab(t, nil)
	c := newCard(t, uint64(l.node("b/hca0").portGUID()), l.address())
	c.deaf = 3
	c.connect()
	c.isActive(11)
	c.until("all is set", func() bool { return c.keys[0] == 0xff && c.deaf < -6 })
	c.mu.Lock()
	sets, asked := c.sets, c.deaf
	c.mu.Unlock()
	c.until("it is asked again", func() bool { return c.deaf < asked-4 })
	if c.sets != sets {
		t.Errorf("it is set %d times more", c.sets-sets)
	}
	// A card that was reset has the same address, and is as new.
	c.mu.Lock()
	c.up, c.info = false, portInfo{32: 1}
	c.mu.Unlock()
	c.connect()
	c.isActive(11)
}

func TestCardThatTakesNothing(t *testing.T) {
	l := newLab(t, nil)
	c := newCard(t, uint64(l.node("b/hca0").portGUID()), l.address())
	c.stubborn = true
	c.connect()
	c.until("it is set often", func() bool { return c.sets > 3*maxSets })
	l.leave()
	if said := l.log.String(); strings.Count(said, "does not take") != 1 || !strings.Contains(said, "b/hca0") {
		t.Errorf("the log has\n%s", said)
	}
}

// An answer is to the Set that it was given to, and says nothing of a later one, which may be lost.
func TestASetThatIsLost(t *testing.T) {
	m := newManaged(t, twoLeaves...)
	n := m.node("b/hca0")
	p := &m.tables[n.guid].ports[1]
	to := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1).To4(), Port: 9}
	card := &member{port: port{n, 1}, guid: uint64(n.portGUID()), name: n.name, addr: to.AddrPort(), to: to}
	h := &hub{log: quiet, tables: m.tables, plan: plan{}, out: *newOutbox()}
	asked := func() (all [][]byte) { // about PortInfo
		for len(h.out.first) > 0 {
			packet, err := wire.Parse(pop(&h.out.first).b)
			if err != nil {
				t.Fatal(err)
			}
			if mad, _ := packet.MAD(); mad != nil && mad[17] == attrPortInfo {
				all = append(all, bytes.Clone(mad))
			}
		}
		return all
	}
	answer := func(mad []byte) [][]byte {
		t.Helper()
		mad = bytes.Clone(mad)
		mad[3], mad[4] = methodGet|isResponse, 0x80
		copy(mad[attribute:], p.info[:])
		if !h.answered(card, mad) {
			t.Fatal("it is no answer")
		}
		return asked()
	}
	registers := func(sets [][]byte) bool {
		return len(sets) == 1 && sets[0][3] == methodSet && sets[0][attribute+51]&reregister != 0
	}
	p.reregisters = 1
	h.look(card)
	h.look(card) // again, as nothing came yet
	gets := asked()
	first := answer(gets[0])
	p.reregisters = 2
	if second := answer(gets[1]); !registers(first) || !registers(second) {
		t.Fatalf("it sets %x and %x", first, second)
	}
	if again := answer(first[0]); !registers(again) {
		t.Error("the second request to register was lost, and is not made again")
	} else if rest := answer(again[0]); len(rest) > 0 {
		t.Errorf("it is told, and %x", rest)
	}

	// Two that say the same are one, or each answer would have it say so once more.
	p.reregisters = 3
	h.look(card)
	h.look(card)
	gets = asked()
	first, again := answer(gets[0]), answer(gets[1])
	if !registers(first) || !registers(again) {
		t.Fatalf("it sets %x and %x", first, again)
	}
	if rest := append(answer(first[0]), answer(again[0])...); len(rest) > 0 {
		t.Errorf("it was told twice, and %x", rest)
	}
}

func TestStrangeCard(t *testing.T) {
	l := newLab(t, nil)
	d := l.card("d/hca0") // it has a port and is no card of the list
	d.connect()
	d.send(11, "from a stranger")
	d.conn.Write([]byte("no packet at all, and long enough"))
	b := l.active("b/hca0")
	l.active("a/hca0").send(11, "from a card")
	b.gets("from a card")
	if d.up {
		t.Error("it is let in")
	}
	l.leave()
	if said := l.log.String(); strings.Count(said, guidText(d.guid)) != 1 {
		t.Errorf("the log has\n%s", said)
	}
}

// Whoever sends names of its own without end does not fill the memory, nor the log.
func TestStrangersWithoutEnd(t *testing.T) {
	var said record
	said.changed = make(chan struct{})
	h := &hub{log: slog.New(slog.NewTextHandler(&said, nil)), refused: map[uint64]bool{}, foreign: map[netip.AddrPort]bool{}}
	for i := range maxNodes + 10 {
		from := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1).To4(), Port: i + 1}
		b := wire.Link(wire.Connect, uint64(i))
		h.take(b, from)
		b[2] = 1 // of another version
		h.take(b, from)
	}
	if refused, foreign := len(said.lines("is refused")), len(said.lines("not of the same version")); refused != maxNodes ||
		foreign != maxNodes || len(h.refused) != maxNodes || len(h.foreign) != maxNodes {
		t.Errorf("%d cards and %d addresses are named, want %d of each", refused, foreign, maxNodes)
	}
}

func TestACardOfAnotherVersion(t *testing.T) {
	l := newLab(t, nil)
	var others []*aCard
	for _, version := range []byte{1, 2} {
		c := newCard(t, uint64(l.node("a/hca0").portGUID()), l.address())
		others = append(others, c)
		b := wire.Link(wire.Connect, c.guid)
		b[2] = version
		for range 3 {
			c.conn.Write(b)
		}
	}
	l.active("b/hca0") // so what came before it was read
	l.leave()
	for i, c := range others {
		if c.up {
			t.Error("it is let in")
		}
		said := l.log.lines("not of the same version", "from="+c.conn.LocalAddr().String())
		if len(said) != 1 || !strings.Contains(said[0], fmt.Sprintf("of version 0 of the format, but of version %d", i+1)) {
			t.Errorf("the log has %q", said)
		}
	}
}

func TestCardsSend(t *testing.T) {
	l := newLab(t, func(l *lab) {
		l.managed.join("leaf-1", 1, 2, 3)
		l.managed.join("spine-1", 1)
		l.managed.join("spine-1", 2)
		l.managed.join("leaf-2", 1)
	})
	a, b, c := l.active("a/hca0"), l.active("b/hca0"), l.active("c/hca0")
	for i := range 1000 {
		a.send(12, fmt.Sprintf("packet %d.", i))
		if i%20 == 19 { // no more than a socket holds
			for of := i - 19; of <= i; of++ {
				c.gets(fmt.Sprintf("packet %d.", of))
			}
		}
	}
	a.send(10, "to itself")
	a.gets("to itself")
	a.send(13, "to a port without a card")
	a.send(aGroup, "to all")
	b.gets("to all")
	c.gets("to all")
	if len(a.got)+len(b.got) > 0 {
		t.Error("somebody gets more")
	}
	// The counters are ibsim's to keep, and are told of each packet once.
	counted := func(packets uint32) {
		t.Helper()
		of := fmt.Sprintf("%016x/%d ", l.node("spine-1").guid, 2)
		for left := packets; left > 0; {
			said := standin.Wait(t, "the counters", l.counted)
			if !strings.HasPrefix(said, of) {
				continue
			}
			var data []byte
			fmt.Sscanf(said[len(of):], "%x", &data)
			words, sent := binary.NativeEndian.Uint64(data[8:]), binary.NativeEndian.Uint32(data[28:])
			if sent > left || words != 72*uint64(sent) {
				t.Fatalf("%d words in %d packets are counted, of %d", words, sent, left)
			}
			left -= sent
		}
	}
	counted(1001)
	a.send(12, "one more")
	counted(1)
}

// Each copy for a group has a buffer of its own, as each is given back once it is written.
func TestCopiesAreApart(t *testing.T) {
	l := newLab(t, func(l *lab) {
		l.managed.join("leaf-1", 1, 2, 3)
		l.managed.join("spine-1", 1, 2)
		l.managed.join("leaf-2", 1)
	})
	a := l.active("a/hca0")
	l.active("b/hca0")
	l.active("c/hca0")
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	h := &hub{log: quiet, cards: l.hub.cards, at: l.hub.at, plan: l.hub.plan, out: *newOutbox()}
	b := wire.Management(aGroup, 10, 1, []byte("to all"), a.guid)
	b[8+7] = 77
	from := net.UDPAddrFromAddrPort(h.cards[a.guid].addr)
	kept := h.take(b, from)
	if h.out.queued != 2 || !kept {
		t.Fatalf("%d copies, and the buffer is kept: %t", h.out.queued, kept)
	}
	one, _ := h.out.next(time.Time{})
	two, _ := h.out.next(time.Time{})
	if &one.b[0] == &two.b[0] || !bytes.Equal(one.b, two.b) {
		t.Error("the copies share a buffer, or differ")
	}
	links := slices.Clone(l.links)
	links[1].Delay = time.Hour
	h.plan = l.topology.newPlan(l.tables, links, map[port]*tally{})
	binary.BigEndian.PutUint16(b, 11)
	if h.take(b, from) || len(h.out.late) != 1 || &h.out.late[0].b[0] == &b[0] || !bytes.Equal(h.out.late[0].b, b) {
		t.Error("what is under way for long has the buffer of a reader, or is none")
	}
}

func TestCountAsIbsimTakesIt(t *testing.T) {
	n := &node{guid: 0x0102030405060708}
	c := count{sentWords: 1, gotWords: 2, sent: 4, got: 5, sentGroup: 6, gotGroup: 7, discards: 8, errors: 9, relayErrors: 10,
		sentConstraints: 11, gotConstraints: 12}
	b := c.message(port{n, 3})
	if binary.NativeEndian.Uint64(b) != n.guid || len(b) != 54 {
		t.Fatalf("it is %x", b)
	}
	for i, at := range []int{8, 16, 24, 28, 32, 36, 40, 44, 46, 48, 50, 52} {
		var got int
		switch {
		case at < 24:
			got = int(binary.NativeEndian.Uint64(b[at:]))
		case at < 44:
			got = int(binary.NativeEndian.Uint32(b[at:]))
		default:
			got = int(binary.NativeEndian.Uint16(b[at:]))
		}
		if got != i+1 {
			t.Errorf("at %d is %d, want %d", at, got, i+1)
		}
	}
}

// A cable delays what goes over it, in its order, and holds up nothing else.
func TestCardsWait(t *testing.T) {
	l := newLab(t, nil)
	a, b, c := l.active("a/hca0"), l.active("b/hca0"), l.active("c/hca0")
	delay := func(d time.Duration) {
		links := slices.Clone(l.links)
		links[2].Delay = d
		l.hub.follow(nil, links)
	}
	delay(time.Hour)
	a.send(12, "never")
	a.send(11, "at once")
	b.gets("at once")
	const short = 100 * time.Millisecond
	delay(short)
	began := time.Now()
	for i := range 50 {
		a.send(12, fmt.Sprintf("late %d.", i))
	}
	for i := range 50 {
		c.gets(fmt.Sprintf("late %d.", i))
	}
	if took := time.Since(began); took < short {
		t.Errorf("it took %v", took)
	}
}

// A buffer is there again once what it had is sent.
func TestBuffersComeBack(t *testing.T) {
	l := newLab(t, nil)
	a, c := l.active("a/hca0"), l.active("c/hca0")
	spare := 0
	for round := 0; round < 200 || spare == 0 && round < 10000; round++ { // that of the last frame may come a moment after it
		a.send(12, "one")
		c.gets("one")
		l.hub.mu.Lock()
		spare = len(l.hub.spare)
		l.hub.mu.Unlock()
	}
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	if n := len(l.hub.spare); n == 0 || n > burst {
		t.Fatalf("%d are there", n)
	}
	for _, b := range l.hub.spare {
		if len(b) != wire.MaxSize+1 {
			t.Errorf("one has %d bytes", len(b))
		}
	}
	if want := &l.hub.spare[len(l.hub.spare)-1][0]; &l.hub.buffer()[0] != want {
		t.Error("it is not taken")
	}
}

// What a card has lost is asked again at the next look, and not when all cards are looked at.
func TestCardIsAskedSoon(t *testing.T) {
	l := newLab(t, driven)
	c := newCard(t, uint64(l.node("b/hca0").portGUID()), l.address())
	c.deaf = 2
	c.connect()
	for range 3 { // the first two are lost, and then one that sets
		c.until("it did not hear", func() bool { return c.deaf <= 0 })
		c.mu.Lock()
		if c.sets == 0 {
			c.deaf = 0
		}
		c.mu.Unlock()
		l.tick()
	}
	c.isActive(11)
}

// A guest that is gone, or hangs, is named, not too soon, and once. Its port stays as it is.
func TestSilentCard(t *testing.T) {
	l := newLab(t, driven)
	c := l.active("b/hca0")
	c.mu.Lock()
	c.deaf = 1 << 30
	c.mu.Unlock()
	l.ticksUntil("nothing comes from a card", "b/hca0")
	if l.ticks < 10*lookAgain {
		t.Errorf("it is said after %d looks", l.ticks)
	}
	for range 5 * lookAgain {
		l.tick()
	}
	c.mu.Lock()
	c.deaf = 0
	c.mu.Unlock()
	l.ticksUntil("is heard again", "b/hca0")
	if n := len(l.log.lines("nothing comes from a card", "b/hca0")); n != 1 || c.downs != 0 {
		t.Errorf("it is said %d times, and its link went down %d times", n, c.downs)
	}
}

// Of two guests with one GUID the last has the port, and the log has both once. The other has it when that one is gone.
func TestTwoCardsWithOneGUID(t *testing.T) {
	l := newLab(t, driven)
	a, c, one := l.active("a/hca0"), l.active("c/hca0"), l.active("b/hca0")
	two := l.active("b/hca0") // as one that is started anew, whose guest was killed
	for range 100 {
		one.send(12, "one")
		two.send(12, "two")
		c.gets("two")
		c.send(11, "to b")
		two.gets("to b")
	}
	for range 3 * lookAgain {
		l.tick()
		two.send(12, "here") // or the ticks may be faster than its answers, and it would be silent
		c.gets("here")
	}
	both := l.log.lines("the same GUID", "b/hca0", one.conn.LocalAddr().String(), two.conn.LocalAddr().String())
	if joins := l.log.lines("is joined", "b/hca0"); len(both) != 1 || len(joins) != 2 || len(one.got)+len(c.got) > 0 {
		t.Errorf("%d lines name both, it is joined %d times, and %d and %d arrive too much", len(both), len(joins), len(one.got),
			len(c.got))
	}
	two.conn.Close()
	a.send(12, "last") // once it is there, all that two said was read, and nothing of it comes after the ticks
	c.gets("last")
	l.ticksUntil("nothing comes from a card", "b/hca0")
	one.send(12, "one")
	c.gets("one")
	c.send(11, "to b")
	one.gets("to b")
}

func TestLateGoodbye(t *testing.T) {
	l := newLab(t, nil)
	c, old, b := l.active("c/hca0"), l.active("b/hca0"), l.active("b/hca0")
	old.conn.Write(wire.Link(wire.Disconnect, old.guid))
	old.until("it is let go", func() bool { return old.downs == 1 })
	c.send(11, "to the new one")
	b.gets("to the new one")
}

func guidText(guid uint64) string {
	text, _ := partition.GUID(guid).MarshalText()
	return string(text)
}

// An address that a guest had is another's now, whose link must not go with that of the first.
func TestAddressOfAnother(t *testing.T) {
	l := newLab(t, nil)
	b := newCard(t, uint64(l.node("b/hca0").portGUID()), l.address())
	l.hub.mu.Lock()
	a := l.hub.at[l.node("a/hca0")]
	l.hub.moved(a, b.conn.LocalAddr().(*net.UDPAddr).AddrPort())
	l.hub.mu.Unlock()
	b.connect()
	b.isActive(11)
	l.keeps("b/hca0")
	l.hub.mu.Lock()
	defer l.hub.mu.Unlock()
	if a.addr.IsValid() {
		t.Errorf("a is at %v too", a.addr)
	}

	// Nor is it both of theirs by a file that has it so.
	h := &hub{fabric: &Fabric{Config: Config{Dir: t.TempDir()}}, log: quiet,
		cards: map[uint64]*member{1: {guid: 1}, 2: {guid: 2}, 3: {guid: 3}, 4: {guid: 4}}}
	const file = `{"00:00:00:00:00:00:00:01":"127.0.0.1:7","00:00:00:00:00:00:00:02":"127.0.0.1:7",
		"00:00:00:00:00:00:00:03":"127.0.0.1:8"}`
	if err := os.WriteFile(h.file(), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	h.recall()
	if h.cards[1].addr.IsValid() || h.cards[2].addr.IsValid() || h.cards[3].addr.Port() != 8 || h.cards[4].addr.IsValid() {
		t.Errorf("they are at %v, %v, %v and %v", h.cards[1].addr, h.cards[2].addr, h.cards[3].addr, h.cards[4].addr)
	}
}

// Tables that ibsim could not write, or nobody read, are asked for again.
func TestTablesComeBack(t *testing.T) {
	l := newLab(t, driven)
	b := l.active("b/hca0")
	l.set(func() {
		if err := os.Remove(l.fabric.tablesFile()); err != nil {
			t.Error(err)
		}
		l.changes++
		l.tell()
	})
	for range 3 {
		select {
		case l.again <- time.Time{}:
		case <-time.After(standin.Limit):
			t.Fatal("it does not ask again")
		}
	}
	l.change(func() { l.of("b/hca0").ports[1].info[17] = 77 })
	close(l.again)
	b.isActive(77)
	l.says("have the tables of ibsim again")
	if n := len(l.log.lines("as they were, or none")); n != 1 {
		t.Errorf("it is said %d times that there are none", n)
	}
}

// What flightpath loses it says, by where. What is for a port without a card arrived there.
func TestLossIsSaid(t *testing.T) {
	l := newLab(t, driven)
	a, c := l.active("a/hca0"), l.active("c/hca0")
	const packets = 20000
	l.hub.mu.Lock() // so nobody reads
	l.hub.conn.SetReadBuffer(1 << 16)
	for range packets {
		a.send(13, "to a port without a card")
	}
	l.hub.mu.Unlock()
	a.arrives("the last", c, "the last") // which may be lost too, a few times
	l.hub.mu.Lock()
	taken := l.hub.tallies[port{l.node("d/hca0"), 1}].got
	unread := l.hub.unread
	for l.hub.out.push(parcel{from: new(flow), due: time.Unix(1<<40, 0), b: make([]byte, 1<<20)}) {
	}
	nowhere := l.hub.at[l.node("b/hca0")]
	nowhere.addr = netip.MustParseAddrPort("127.0.0.1:0")
	nowhere.to = net.UDPAddrFromAddrPort(nowhere.addr)
	l.hub.mu.Unlock()
	if unread == 0 || taken == 0 || unread+uint64(taken) < packets || unread+uint64(taken) > packets+100 {
		t.Errorf("of %d packets %d arrived and %d are lost", packets, taken, unread)
	}
	a.send(11, "to an address that is none")
	a.send(12, "behind it")
	c.gets("behind it")
	for range 2 * lookAgain {
		l.tick()
	}
	l.says("packets are lost", fmt.Sprintf("unread=%d noroom=1 unsent=", unread))
	if len(l.log.lines("unsent=0")) > 0 {
		t.Error("it does not say what the system did not take")
	}
}

// A card's management datagrams go to ibsim, and ibsim's to the card. ibsim writes its own number over a part of the
// transaction ID.
func TestCardsManage(t *testing.T) {
	l := newLab(t, nil)
	if a, b := l.ports["a/hca0"].asked, l.ports["b/hca0"].asked; a || !b {
		t.Errorf("OpenSM's port is asked %t, and another's %t", a, b)
	}
	c := l.active("b/hca0")
	question := datagram(0x03, 1, 9)
	copy(question[8:], []byte{0xaa, 0xbb, 1, 2, 3, 4, 5, 6})
	c.conn.Write(wire.Management(33, 11, 1, question, c.guid))
	want := fmt.Sprintf("b/hca0 0021 00000001 00000001 %x", question)
	if came := standin.Wait(t, "the question", l.came); came != want {
		t.Errorf("ibsim gets\n%s, want\n%s", came, want)
	}
	directed := datagram(classDirected, 1, 9)
	directed[6], directed[7] = 1, 2
	c.conn.Write(wire.Management(wire.Permissive, wire.Permissive, 0, directed, c.guid))
	directed[6] = 0
	if came, want := standin.Wait(t, "the way", l.came), fmt.Sprintf("b/hca0 ffff 00000000 00000000 %x", directed); came != want {
		t.Errorf("ibsim gets\n%s, want\n%s", came, want)
	}
	routed := datagram(0x01, 1, 9) // management that goes by a LID, as that of ibportstate
	c.conn.Write(wire.Management(33, 11, 0, routed, c.guid))
	want = fmt.Sprintf("b/hca0 0021 00000000 00000000 %x", routed)
	if came := standin.Wait(t, "the question by LID", l.came); came != want {
		t.Errorf("ibsim gets\n%s, want\n%s", came, want)
	}

	p := l.ports["b/hca0"]
	gets := func(dlid, slid uint16, pair uint32, mad []byte) {
		t.Helper()
		got := standin.Wait(t, "a datagram", c.got)
		if has, _ := got.MAD(); got.DLID != dlid || got.SLID != slid || got.Pair != pair || !bytes.Equal(has, mad) {
			t.Errorf("it gets %+v\n%x, want\n%x", got, has, mad)
		}
	}
	// An answer of b's own has the ID of whoever asked, here one that ends like that of the question that is open.
	own := datagram(0x32, 0x81, 7)
	copy(own[8:], []byte{0, 5, 9, 9, 9, 9, 5, 6})
	c.conn.Write(wire.Management(44, 11, 1, own, c.guid))
	standin.Wait(t, "an answer to another", l.came)
	answer := bytes.Clone(question)
	answer[3], answer[8], answer[9] = 0x81, 0, 1 // b has the second place
	l.sockets.send(p, 33, 1, 110, question)      // which could not be delivered
	for _, short := range [][]byte{nil, make([]byte, 99)} {
		p.out.WriteToUnix(short, p.in)
	}
	l.sockets.send(p, 33, 1, 0, answer)
	copy(answer[8:], question[8:10])
	gets(11, 33, 1, answer)
	asked := datagram(0x32, 1, 7) // another's question keeps what it has
	asked[9] = 1
	l.sockets.send(p, 44, 1, 0, asked)
	gets(11, 44, 1, asked)
	directed[3], directed[4], directed[9] = 0x81, 0x80, 1
	l.sockets.send(p, wire.Permissive, 0, 0, directed)
	directed[6], directed[9] = 1, 0
	gets(wire.Permissive, wire.Permissive, 0, directed)
}

func TestCardsComeBack(t *testing.T) {
	l := newLab(t, nil)
	a, b, c := l.active("a/hca0"), l.active("b/hca0"), l.active("c/hca0")
	c.conn.Write(wire.Link(wire.Disconnect, c.guid))
	c.until("it has left", func() bool { return c.downs == 1 })
	kept := l.keeps("a/hca0", "b/hca0")
	l.fabric.Data.Listen = l.address()

	// It ends, and says so.
	l.leave()
	for _, c := range []*aCard{a, b} {
		c.until("the switch is gone", func() bool { return c.downs == 1 })
	}

	// It was killed, and the cards heard nothing.
	for _, c := range []*aCard{a, b} {
		c.command(wire.ConnectAck, 0)
	}
	if err := os.WriteFile(l.hub.file(), kept, 0o600); err != nil {
		t.Fatal(err)
	}
	l.join()
	a.isActive(10)
	b.isActive(11)
	a.send(11, "again")
	b.gets("again")
	if a.downs != 1 || c.up {
		t.Error("a link went, or came that was not there")
	}

	// Where a card is may be lost, or have changed. A packet of its is enough.
	for _, was := range []netip.AddrPort{{}, netip.MustParseAddrPort("127.0.0.1:1")} {
		l.hub.mu.Lock()
		l.hub.cards[b.guid].addr = was
		l.hub.mu.Unlock()
		b.send(10, "from b")
		a.gets("from b")
		a.send(11, "to b")
		b.gets("to b")
	}

	// A file that is empty or half, or has names in place of GUIDs, is as none.
	for _, text := range []string{"", `{"a/hca0":"127.0.0.1:1"}`, `{"02:00:00:00:00:00:00:01":"127.0.0.1:`} {
		l.leave()
		a.until("the switch is gone", func() bool { return !a.up })
		if err := os.WriteFile(l.hub.file(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		l.join()
		l.says("cannot be read", filepath.Base(l.hub.file()))
		a.connect()
		a.isActive(10)
	}
}

// A card goes with its GUID, also where the next run has that at another port.
func TestCardsGoWithTheirGUIDs(t *testing.T) {
	l := newLab(t, nil)
	a, b := l.active("a/hca0"), l.active("b/hca0")
	l.keeps("a/hca0", "b/hca0")
	l.fabric.Data.Listen = l.address()
	l.leave()
	l.fabric.Data.Ports = dataPorts(t, "a/hca0="+guidText(b.guid), "b/hca0="+guidText(a.guid), "c/hca0")
	if err := l.topology.give(l.fabric.Data.Ports); err != nil {
		t.Fatal(err)
	}
	l.change(func() {
		of := l.tables
		of[l.node("a/hca0").guid], of[l.node("b/hca0").guid] = of[l.node("b/hca0").guid], of[l.node("a/hca0").guid]
	})
	l.join()
	a.isActive(lidNamed("b/hca0"))
	b.isActive(lidNamed("a/hca0"))
	a.send(lidNamed("a/hca0"), "from the port b")
	b.gets("from the port b")
}

// ibsim waits for each card, so a disk that hangs may not hold one up.
func TestADiskThatHangs(t *testing.T) {
	l := newLab(t, nil)
	b, c := l.active("b/hca0"), l.active("c/hca0")
	l.keeps("b/hca0", "c/hca0")
	inTheWay := l.hub.file() + ".new" // whoever opens it waits for a reader
	if err := syscall.Mkfifo(inTheWay, 0o600); err != nil {
		t.Fatal(err)
	}
	free := sync.OnceValue(func() []byte {
		got, err := os.ReadFile(inTheWay)
		if err != nil {
			t.Error(err)
		}
		return got
	})
	a := l.card("a/hca0")
	var got []byte
	defer func() {
		if got == nil {
			free()
		}
	}()
	a.isActive(10)
	b.send(12, "meanwhile")
	c.gets("meanwhile")
	if got = free(); !bytes.Contains(got, []byte(guidText(a.guid))) {
		t.Errorf("%s is written", got)
	}
}

// An ibsim without the patch gives a question back as it was.
func TestWatchNeedsThePatch(t *testing.T) {
	l := newLab(t, nil)
	l.set(func() { l.changes = 1<<32 - 1 })
	p, err := controls(l.fabric.socket, firstClient+99)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	l.leave()
	go func() {
		for l.Context().Err() == nil {
			l.set(func() {
				if l.waits != nil && l.had == l.changes {
					l.had = 0
					l.tell()
				}
			})
		}
	}()
	if err := p.watch(t.Context(), "/nowhere", time.After, nil); err != errOldSim { //nolint:errorlint // it is this very one
		t.Error(err)
	}
}
