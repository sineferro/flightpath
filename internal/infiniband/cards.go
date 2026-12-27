// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/ipv4"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
	"github.com/sineferro/flightpath/internal/partition"
)

const (
	burst       = 64 // datagrams that are read or written at once
	maxSpare    = 1024
	maxSets     = 8        // for one look at a card
	maxAsked    = 64       // management datagrams of a card that ibsim has not taken
	readBuffer  = 32 << 20 // a burst of RDMA is megabytes. The system may give less
	tellEvery   = 100 * time.Millisecond
	lookSoon    = 50 * time.Millisecond // while a card has not answered, as a datagram may be lost
	lookAgain   = 10                    // of these, for all cards
	soonLooks   = 10                    // at a card of which nothing is heard
	silentLooks = 20                    // and that is said
	askAgain    = time.Second
	maxBefore   = 64

	classDirected = 0x81
	methodGet     = 1
	methodSet     = 2
	isResponse    = 0x80
	attrPortInfo  = 0x15
	attrPKeys     = 0x16
	attribute     = 64         // where a datagram has it
	ownQuestion   = 0x666c7970 // in the first half of a transaction ID
	reregister    = 0x80       // of PortInfo's byte 51
)

// hub is the switch as the cards see it. ibsim is the port that OpenSM knows, and the hub has the card be the same by ordinary
// Sets of a manager, until what the card answers is what ibsim has.
type hub struct {
	fabric  *Fabric
	conn    *net.UDPConn
	packets *ipv4.PacketConn
	log     *slog.Logger
	unsent  atomic.Uint64 // datagrams that the system did not take

	mu      sync.Mutex
	out     outbox
	spare   [][]byte           // buffers for what is read
	cards   map[uint64]*member // by the GUID of the port
	at      map[*node]*member
	refused map[uint64]bool
	foreign map[netip.AddrPort]bool // who sent another version of the format
	tables  map[uint64]*nodeTables
	links   []fabric.Link
	plan    plan
	tallies map[port]*tally
	limits  *limiter               // nil where cables have no limit
	alarm   *alarm                 // with limits, for what is due next
	set     int64                  // what that is set to, or 0
	clock   func() int64           // the time of the limiter
	waited  func() []time.Duration // is strain
	witness witness
	sending [burst]parcel // now, with limits
	past    uint64        // datagrams that were lost before the log last said so
	unread  uint64        // datagrams that the system dropped, as nobody took them in time

	joined chan struct{} // where the cards are is another, and not in the file yet
}

// member is a card at its port of the fabric.
type member struct {
	*client
	port
	guid  uint64
	name  string
	addr  netip.AddrPort // none while it is not joined
	to    *net.UDPAddr   // the same
	data  flow
	asked chan []byte
	tops  [1024]atomic.Uint32 // of transaction IDs, which ibsim writes over

	wanted        portTables // when it was last looked at for a change
	telling, told portTables // what a Set says, and what the last that was answered said
	number        uint16     // of what a Set says, another where it says something else
	sets          int        // since the last look
	differs       bool       // in what about is, and does not take it
	about         byte
	open          uint32 // the attributes that it was asked for, by bits, and did not say to be as wanted
	silent        int    // looks since anything came from it

	waits     bool   // it says what it has sent, and keeps to its credits
	sent, may uint64 // what it has, and what it may have, both in bytes since it began
	lossy     bool   // it was said that it loses, as it does not wait

	before map[netip.AddrPort]bool // where it was, and whether it was said that somebody is still there
}

func (f *Fabric) openHub(log *slog.Logger) (*hub, error) {
	at, err := net.ResolveUDPAddr("udp4", f.Data.Listen)
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", at)
	if err != nil {
		return nil, err
	}
	conn.SetReadBuffer(readBuffer)  //nolint:errcheck // it gets what there is
	conn.SetWriteBuffer(readBuffer) //nolint:errcheck // as above
	countLost(conn)
	h := &hub{fabric: f, conn: conn, packets: ipv4.NewPacketConn(conn), log: log,
		out: outbox{ready: make(chan struct{}, 1)}, cards: map[uint64]*member{}, at: map[*node]*member{},
		refused: map[uint64]bool{}, foreign: map[netip.AddrPort]bool{}, tallies: map[port]*tally{},
		joined: make(chan struct{}, 1)}
	if f.Limits.Each > 0 {
		if err := h.limit(f.Limits); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return h, nil
}

// serve runs until ctx ends. The cards have their places by then.
func (h *hub) serve(ctx context.Context, tables, counts *client, group *held.Group) {
	group.Go(func() { h.mirror(ctx, tables) })
	group.Go(func() { h.count(ctx, counts) })
	group.Go(func() { h.read(ctx) })
	group.Go(func() { h.write(ctx) })
	if h.limits != nil {
		group.Go(h.goOn)
	}
	group.Go(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-h.joined:
				h.keep()
			}
		}
	})
	group.Go(func() {
		for round := 1; ; round++ {
			select {
			case <-ctx.Done():
				return
			case <-h.fabric.after(lookSoon):
				h.lookAround(round%lookAgain == 0)
			}
		}
	})
	for _, m := range h.cards {
		group.Go(func() { h.fromSim(m) })
		group.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case packet := <-m.asked:
					h.toSim(m, packet)
				}
			}
		})
	}
}

// mirror has the tables of ibsim, and has them again after it could not.
func (h *hub) mirror(ctx context.Context, tables *client) {
	for failed := false; ; {
		err := tables.watch(ctx, h.fabric.tablesFile(), h.fabric.after, func(t map[uint64]*nodeTables) {
			if failed {
				failed = false
				h.log.Info("the cards have the tables of ibsim again")
			}
			h.follow(t, nil)
		})
		if err == nil || ctx.Err() != nil {
			return
		}
		if !failed {
			h.log.Error("the cards have the tables as they were, or none, and ibsim.log may say why", "error", err)
		}
		if failed = true; errors.Is(err, errOldSim) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-h.fabric.after(askAgain):
		}
	}
}

// lookAround looks at all cards, or at those alone that have just been asked and may not have heard it.
func (h *hub) lookAround(all bool) {
	var waited []time.Duration
	if all && h.limits != nil {
		waited = h.waited() // not under the lock, as it is a file
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if unsent := h.unsent.Load(); all && h.unread+h.out.full+unsent > 0 {
		h.log.Warn("packets are lost at flightpath", "unread", h.unread, "noroom", h.out.full, "unsent", unsent)
		h.past = h.lost()
		h.unread, h.out.full = 0, 0
		h.unsent.Add(-unsent)
	}
	if all && h.limits != nil {
		h.lookAtLimits(waited)
	}
	for _, m := range h.cards {
		if !all && (m.open == 0 || m.differs || m.silent >= soonLooks) {
			continue
		}
		if m.open != 0 {
			if m.silent++; m.silent == silentLooks {
				h.log.Warn("nothing comes from a card, as when its guest is gone or hangs", "card", m.name, "from", m.addr)
			}
		}
		h.look(m)
	}
}

// leave tells the cards that the switch is gone, so that they ask for one again.
func (h *hub) leave() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range h.cards {
		if m.addr.IsValid() {
			h.conn.WriteToUDPAddrPort(wire.Link(wire.Shutdown, m.guid), m.addr) //nolint:errcheck // the card may be gone too
		}
	}
	h.conn.Close()
	if h.alarm != nil {
		h.alarm.close()
	}
}

// follow takes new tables, or new cables. Either is nil if it is as before.
func (h *hub) follow(tables map[uint64]*nodeTables, links []fabric.Link) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if links != nil {
		h.links = links
	}
	if tables != nil {
		h.tables = tables
	}
	if h.links == nil || h.tables == nil {
		return
	}
	if h.limits != nil {
		h.advance() // by the plan that the packets on their way have
	}
	h.plan = h.fabric.topology.newPlan(h.tables, h.links, h.tallies)
	if h.limits != nil {
		h.refit()
	}
	for _, m := range h.cards {
		if want := h.want(m); want.info != m.wanted.info || want.reregisters != m.wanted.reregisters ||
			!bytes.Equal(want.keys, m.wanted.keys) {
			m.wanted = *want
			h.look(m)
		}
	}
}

// want is the port as ibsim has it.
func (h *hub) want(m *member) *portTables {
	if n := h.tables[m.node.guid]; n != nil && len(n.ports) > 1 {
		return &n.ports[1]
	}
	return &portTables{}
}

// firstKeys is one block of P_Keys, which is all that a card may have room for.
func firstKeys(p *portTables) []byte {
	return p.keys[:min(len(p.keys), blockSize)]
}

func (h *hub) read(ctx context.Context) {
	messages := make([]ipv4.Message, burst)
	for i := range messages {
		messages[i].Buffers = [][]byte{make([]byte, wire.MaxSize+1)}
		messages[i].OOB = make([]byte, 64)
	}
	for lost := uint32(0); ; {
		n, err := h.packets.ReadBatch(messages, 0)
		if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
			return
		}
		lost = h.takeAll(messages[:max(n, 0)], lost)
	}
}

// takeAll gives how many datagrams the system had lost by the last of these, which was lost before them.
func (h *hub) takeAll(messages []ipv4.Message, lost uint32) uint32 {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.limits != nil {
		h.advance()
		defer h.setAlarm()
	}
	for i := range messages {
		m := &messages[i]
		from, ok := m.Addr.(*net.UDPAddr)
		if !ok {
			continue
		}
		if h.take(m.Buffers[0][:m.N], from) {
			m.Buffers[0] = h.buffer()
		}
	}
	if n := len(messages); n > 0 {
		if all := lostBefore(messages[n-1].OOB[:messages[n-1].NN]); all != 0 { //nolint:gosec // n is above 0
			h.unread, lost = h.unread+uint64(all-lost), all
		}
	}
	return lost
}

// buffer is one that was given back, which the collector would throw away in a flood.
func (h *hub) buffer() []byte {
	last := len(h.spare) - 1
	if last < 0 {
		return make([]byte, wire.MaxSize+1)
	}
	b := h.spare[last]
	h.spare = h.spare[:last]
	return b
}

// spend gives a buffer back.
func (h *hub) spend(b []byte) {
	if cap(b) == wire.MaxSize+1 && len(h.spare) < maxSpare {
		h.spare = append(h.spare, b[:cap(b)])
	}
}

// take acts on what a card sent, and says whether it keeps the buffer.
func (h *hub) take(b []byte, from *net.UDPAddr) (kept bool) {
	p, err := wire.Parse(b)
	if err != nil {
		if at := from.AddrPort(); errors.Is(err, wire.ErrVersion) && !h.foreign[at] && len(h.foreign) < maxNodes {
			h.foreign[at] = true
			h.log.Warn("what a card sends is dropped, as the card and flightpath are not of the same version", "from", from,
				"error", err)
		}
		return false
	}
	m := h.cards[p.Port]
	if m == nil {
		if !h.refused[p.Port] && len(h.refused) < maxNodes {
			h.refused[p.Port] = true
			h.log.Warn("a card is refused, as its GUID is of no port for data", "guid", partition.GUID(p.Port), "from", from)
		}
		return false
	}
	at := from.AddrPort()
	said, old := m.before[at]
	switch {
	case p.Command == wire.Disconnect:
		if at == m.addr { // else it comes late, or from a guest that has its place no more
			h.moved(m, netip.AddrPort{})
		}
		delete(m.before, at)
		h.out.manage(wire.Link(wire.DisconnectAck, m.guid), from)
		return false
	case at == m.addr:
		if m.silent >= silentLooks {
			h.log.Info("a card is heard again", "card", m.name)
		}
		m.silent = 0
		if p.Command == wire.Connect {
			m.waits = false // it is another life of it, or another card
			h.look(m)
		}
	case old && m.addr.IsValid() && m.silent < silentLooks:
		if !said {
			m.before[at] = true
			h.log.Warn("two guests have a card with the same GUID, and the one that came last has the port", "card", m.name,
				"guid", partition.GUID(m.guid), "from", m.addr, "without", at)
		}
		return false
	default: // also one that was there before flightpath, as it says nothing of a link
		h.moved(m, at)
		h.look(m)
	}
	if p.Command != 0 {
		if p.Command == wire.Waits {
			h.waits(m, p.Bytes)
		}
		return false
	}
	if p.Pair <= 1 {
		if mad, _ := p.MAD(); mad != nil && !h.answered(m, mad) {
			select {
			case m.asked <- bytes.Clone(b):
			default:
				h.out.full++
			}
		}
		return false
	}
	m.sent += uint64(4 * p.Words) //nolint:gosec // it has 11 bits
	if e := h.plan[m.port]; e != nil && e.line != nil {
		if kept = 2*len(b) > wire.MaxSize; !kept { // else small packets would take many times the memory that they need
			b = bytes.Clone(b)
		}
		h.limits.send(e, p, b)
		h.credit(m, false) // nothing else would, where it did not have to wait
		return kept
	} else if e != nil {
		e.send(p, func(at *end, delay time.Duration) bool {
			to := h.at[at.node]
			if to == nil || !to.addr.IsValid() {
				return true
			}
			d := parcel{b: b, to: to.to, from: &m.data}
			if delay > 0 {
				d.due = time.Now().Add(delay)
			}
			copied := kept || delay > 0 // what is held for long has no more than it needs
			if copied {
				d.b = bytes.Clone(b)
			}
			room := h.out.push(d)
			kept = kept || room && !copied
			return room
		})
	}
	return kept
}

func (h *hub) write(ctx context.Context) {
	messages := make([]ipv4.Message, burst)
	for i := range messages {
		messages[i].Buffers = make([][]byte, 1)
	}
	n := 0
	for timer := time.NewTimer(0); ctx.Err() == nil; {
		if n = h.fill(messages, n, timer); n == 0 {
			select {
			case <-ctx.Done():
			case <-h.out.ready:
			case <-timer.C:
			}
			continue
		}
		for at := 0; at < n; {
			sent, err := h.packets.WriteBatch(messages[at:n], 0)
			if at += max(sent, 0); err != nil {
				at++ // the first of the rest cannot go to where it should, as a guest's network may be away
				h.unsent.Add(1)
			}
		}
	}
}

// fill has the messages, of which some were sent, be the next ones, and says how many there are. Where there is none the timer
// goes off when one is due.
func (h *hub) fill(messages []ipv4.Message, sent int, timer *time.Timer) (n int) {
	at := int64(0)
	if h.limits != nil {
		at = h.clock() // before the lock, as what was sent is not late by the wait for that
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, m := range messages[:sent] {
		h.spend(m.Buffers[0])
	}
	if h.limits != nil {
		h.wrote(at, sent)
		defer func() {
			if n == 0 {
				h.witness.rest(h.clock(), true)
			}
		}()
	}
	for now := time.Now(); n < burst; n++ {
		d, ok := h.out.next(now)
		if !ok {
			break
		}
		messages[n].Buffers[0], messages[n].Addr = d.b, d.to
		if h.limits != nil {
			h.sending[n] = d
		}
	}
	if n == 0 && len(h.out.late) > 0 {
		timer.Reset(time.Until(h.out.late[0].due))
	}
	return n
}

// count tells ibsim what data did.
func (h *hub) count(ctx context.Context, sim *client) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.fabric.after(tellEvery):
		}
		for _, m := range h.counted() {
			if _, err := sim.ask(simCount, m); err != nil {
				if ctx.Err() == nil {
					h.log.Error(errNoCount.Error(), "error", err)
				}
				return
			}
		}
	}
}

// look has a card be told of its link, and be asked for what it has. What it answers goes to answered.
func (h *hub) look(m *member) {
	want := h.want(m)
	if m.open = 0; !m.addr.IsValid() || h.plan == nil {
		return
	}
	if !want.info.linkUp() {
		h.tell(m, wire.Link(wire.Shutdown, m.guid))
		return
	}
	m.sets = 0
	h.tell(m, wire.Link(wire.ConnectAck, m.guid))
	h.question(m, methodGet, attrPortInfo, nil)
	h.question(m, methodGet, attrPKeys, nil)
}

func (h *hub) tell(m *member, b []byte) { h.out.manage(b, m.to) }

func (h *hub) question(m *member, method, about byte, content []byte) {
	mad := make([]byte, wire.MADSize)
	copy(mad, []byte{1, classDirected, 1, method})
	binary.BigEndian.PutUint32(mad[8:], ownQuestion)
	mad[6], mad[7] = 1, 1 // one hop, and done: a kernel keeps the answer to itself where there was none
	binary.BigEndian.PutUint16(mad[12:], m.number)
	mad[15], mad[17] = method, about
	copy(mad[32:], []byte{0xff, 0xff, 0xff, 0xff})
	copy(mad[attribute:], content)
	m.open |= 1 << about
	h.tell(m, wire.Management(wire.Permissive, wire.Permissive, 0, mad, m.guid))
}

// answered takes the answers to question, and has the card set to what it has not.
func (h *hub) answered(m *member, mad []byte) bool {
	if mad[1] != classDirected || mad[3] != methodGet|isResponse || binary.BigEndian.Uint32(mad[8:]) != ownQuestion {
		return false
	}
	want, has, isSet := h.want(m), mad[attribute:attribute+blockSize], mad[15] == methodSet
	if !want.info.linkUp() {
		return true
	}
	about, content := mad[17], []byte(nil)
	switch about {
	case attrPKeys:
		if keys := firstKeys(want); !bytes.HasPrefix(has, keys) {
			content = keys
		}
	case attrPortInfo:
		if isSet && binary.BigEndian.Uint16(mad[12:]) == m.number { // else it is to an older one, and the last may be lost
			m.told = m.telling
		}
		if set, more := want.next((*portInfo)(has), &m.told); more {
			telling := *want
			if set[51]&reregister == 0 {
				telling.reregisters = m.told.reregisters
			}
			if telling.info != m.telling.info || telling.reregisters != m.telling.reregisters {
				m.number++
			}
			content, m.telling = set[:], telling
		}
	}
	switch {
	case content == nil:
		m.open &^= 1 << about
		m.differs = m.differs && about != m.about
	case m.sets < maxSets:
		m.sets++
		h.question(m, methodSet, about, content)
	case !m.differs:
		m.differs, m.about = true, about
		h.log.Warn("a card does not take what the fabric has for its port", "card", m.name, "attribute", about)
	}
	return true
}

// next is what the card has to be set to when it has info, and was told of told, and whether there is anything. A state goes up
// by one at a time, and down by way of a link that trains again.
func (want *portTables) next(info *portInfo, told *portTables) (set portInfo, more bool) {
	set = want.info
	set[32] &= 0xf0 // no change of the state
	set[33] = 0
	set[51] &^= reregister
	switch is, to := info.state(), want.info.state(); {
	case to == stateInit && is > stateInit:
		set[32] |= 1
	case to >= stateArmed && is == stateInit:
		set[32] |= stateArmed
	case to == stateActive && is == stateArmed:
		set[32] |= stateActive
	default:
		// The rates that a card has in common with the port are its own affair.
		rates := [...]int{29, 35, 63}
		more = slices.ContainsFunc(rates[:], func(i int) bool { return told.info[i] != want.info[i] }) ||
			!bytes.Equal(info[8:20], want.info[8:20]) || info[34]&7 != want.info[34]&7 || info[36] != want.info[36] ||
			info[43]>>4 != want.info[43]>>4
		if want.reregisters != told.reregisters {
			set[51] |= reregister
			more = true
		}
		return set, more
	}
	return set, true
}

// counted is what ibsim is to be told that data did since the last time.
func (h *hub) counted() (messages [][]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for at, t := range h.tallies {
		if t.count != (count{}) {
			messages = append(messages, t.message(at))
			t.count = count{}
		}
	}
	return messages
}

// toSim gives ibsim a management datagram of a card.
func (h *hub) toSim(m *member, packet []byte) {
	p, err := wire.Parse(packet)
	if err != nil {
		return
	}
	mad, from := p.MAD()
	if mad[3]&isResponse == 0 { // ibsim leaves the ID of an answer as it is, which is whoever asked's
		id := binary.BigEndian.Uint64(mad[8:])
		m.tops[id%uint64(len(m.tops))].Store(uint32(id >> 48))
	}
	if mad[1] == classDirected {
		mad[6] = 0 // the kernel has done the first hop, and ibsim does all
	}
	m.send(p.DLID, from, mad) //nolint:errcheck // a datagram may be lost, and an ibsim that is gone ends the fabric elsewhere
}

// fromSim passes on what comes to a card, and never waits, as ibsim would wait too.
func (h *hub) fromSim(m *member) {
	for {
		r, err := m.receive()
		if err != nil {
			return
		}
		if id := binary.BigEndian.Uint64(r.mad[8:]); r.mad[3]&isResponse != 0 && uint32(id>>48) == m.client.number {
			top := m.tops[id%uint64(len(m.tops))].Load()
			binary.BigEndian.PutUint16(r.mad[8:], uint16(top)) //nolint:gosec // as it was stored
		}
		if r.mad[1] == classDirected && r.mad[7] > 0 {
			r.mad[6] = 1 // back at the first hop
		}
		h.pass(m, r)
	}
}

func (h *hub) pass(m *member, r request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if to := uint16(wire.Permissive); m.addr.IsValid() {
		if r.lid != wire.Permissive {
			to = h.want(m).info.lid()
		}
		h.tell(m, wire.Management(to, r.lid, min(r.pair, 1), r.mad, m.guid))
	}
}

func (f *Fabric) tablesFile() string { return filepath.Join(f.Dir, "ibsim.tables") }
func (h *hub) file() string          { return filepath.Join(h.fabric.Dir, "cards.json") }

// moved has a card be at another address, or at none.
func (h *hub) moved(m *member, to netip.AddrPort) {
	if to.IsValid() {
		for _, other := range h.cards { // which is gone, and the system has given its address to this one
			if other.addr == to {
				h.moved(other, netip.AddrPort{})
			}
		}
		if len(m.before) >= maxBefore {
			clear(m.before)
		}
		if delete(m.before, to); m.addr.IsValid() {
			m.before[m.addr] = false
		}
	} else {
		clear(m.before)
	}
	m.addr, m.to, m.open, m.silent, m.waits, m.lossy = to, net.UDPAddrFromAddrPort(to), 0, 0, false, false
	if to.IsValid() {
		h.log.Info("a card is joined to the fabric", "card", m.name, "from", to)
	} else {
		h.log.Info("a card has left the fabric", "card", m.name)
	}
	select {
	case h.joined <- struct{}{}:
	default:
	}
}

// keep writes where the cards are, for a flightpath that is started anew. A card says nothing of itself while its link is up. It
// is known by its GUID there too, as by then that may be of another port. The disk may take its time, and whoever reads from
// ibsim needs the lock.
func (h *hub) keep() {
	all := map[partition.GUID]netip.AddrPort{}
	h.mu.Lock()
	for _, m := range h.cards {
		if m.addr.IsValid() {
			all[partition.GUID(m.guid)] = m.addr
		}
	}
	h.mu.Unlock()
	b, err := json.Marshal(all)
	if err == nil {
		err = os.WriteFile(h.file()+".new", b, 0o600)
	}
	if err == nil {
		err = os.Rename(h.file()+".new", h.file())
	}
	if err != nil {
		h.log.Error("where the cards are is not kept, so a flightpath that is started anew may not find them", "error", err)
	}
}

// recall has the cards joined that a flightpath before had.
func (h *hub) recall() {
	all := map[partition.GUID]netip.AddrPort{}
	b, err := os.ReadFile(h.file())
	if err == nil {
		err = json.Unmarshal(b, &all)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		h.log.Warn("where the cards were cannot be read, so one is joined when it sends", "file", h.file(), "error", err)
	}
	times := map[netip.AddrPort]int{}
	for _, at := range all {
		times[at]++
	}
	for _, m := range h.cards {
		if at := all[partition.GUID(m.guid)]; times[at] == 1 { // else one of them is gone, and nothing says which
			m.addr, m.to = at, net.UDPAddrFromAddrPort(at)
		}
	}
}
