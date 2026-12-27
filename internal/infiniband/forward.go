// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"encoding/binary"
	"math"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
)

// maxHops is how many switches pass a packet on, all copies of one for a group together. A real switch drops what it has held for
// too long, which ends a loop there.
const maxHops = maxSwitches

// count is what data did at a port since ibsim was told.
type count struct {
	sentWords, gotWords                                            uint64
	sent, got, sentGroup, gotGroup                                 uint32
	discards, errors, relayErrors, sentConstraints, gotConstraints uint16
}

// end is a port, with the cable that is in it.
type end struct {
	*vertex
	number          int
	other           *end // of the cable, nil without one
	live            bool // Active at both ends
	loss            float64
	delay           time.Duration
	keysIn, keysOut []byte // that a switch lets in and out, nil for any
	*tally
	link  int   // of the site, by its number
	first bool  // whether it is at the link's A
	line  *line // of a cable with a limit, nil without one
}

// tally is what stays of a port when the tables change.
type tally struct {
	count
	crossed uint64 // packets that a loss was drawn for
}

type vertex struct {
	*node
	tables *nodeTables
	ends   []*end // by number, of which 0 is none
}

// plan is each port of the fabric as a packet finds it.
type plan map[port]*end

// newPlan puts the tables of OpenSM and the cables of the site together. The tallies are kept, and new ones made.
func (t *topology) newPlan(tables map[uint64]*nodeTables, links []fabric.Link, tallies map[port]*tally) plan {
	p := plan{}
	for _, n := range t.nodes {
		v := &vertex{node: n, tables: tables[n.guid], ends: make([]*end, n.size()+1)}
		if v.tables == nil {
			v.tables = &nodeTables{}
		}
		for number := 1; number < len(v.ends); number++ {
			at := port{n, number}
			if tallies[at] == nil {
				tallies[at] = &tally{}
			}
			e := &end{vertex: v, number: number, tally: tallies[at]}
			if number < len(v.tables.ports) && n.isSwitch {
				in, out := v.tables.ports[number].info.enforces()
				if in {
					e.keysIn = v.tables.ports[number].keys
				}
				if out {
					e.keysOut = v.tables.ports[number].keys
				}
			}
			v.ends[number], p[at] = e, e
		}
	}
	for _, c := range t.cables {
		a, b, l := p[c.a], p[c.b], links[c.link]
		a.other, b.other = b, a
		a.link, b.link, a.first = c.link, c.link, true
		a.live = l.Up && !l.Moved() && a.active() && b.active()
		a.loss, a.delay = l.Loss, l.Delay
		b.live, b.loss, b.delay = a.live, a.loss, a.delay
	}
	return p
}

// own says whether a LID is that of an adapter's port.
func (e *end) own(lid uint16) bool {
	info := &e.tables.ports[e.number].info
	return lid >= info.lid() && lid-info.lid() < info.lids()
}

func (e *end) active() bool {
	return e.number < len(e.tables.ports) && e.tables.ports[e.number].info.state() == stateActive
}

// journey is one packet on its way.
type journey struct {
	wire.Packet
	hops   int
	arrive func(at *end, delay time.Duration) bool // at an adapter's port, and whether there is room for it
}

// send carries a packet from an adapter's port to where the tables lead, and counts at each port on the way.
func (e *end) send(p wire.Packet, arrive func(at *end, delay time.Duration) bool) {
	j := &journey{Packet: p, arrive: arrive}
	if !e.active() {
		return
	}
	if e.own(p.DLID) {
		if e.live {
			arrive(e, 0) // an adapter sends itself nothing over the cable
		}
		return
	}
	j.cross(e, 0, nil)
}

// cross has the packet go over the cable of a port. One with a load waits for it there. That is no part of a journey, or each
// journey would be on the heap.
func (j *journey) cross(e *end, delay time.Duration, l *load) {
	if !e.live || j.hops > maxHops {
		e.discards = more(e.discards)
		return
	}
	if l != nil {
		e.line.enter(l)
		return
	}
	j.pass(e, delay+e.delay, nil)
}

// pass has the packet be at the other end.
func (j *journey) pass(e *end, delay time.Duration, l *load) {
	at, lost, group := e.other, e.loses(), uint32(0)
	if !lost && !at.isSwitch && !j.arrive(at, delay) {
		e.discards = more(e.discards)
		return
	}
	if j.DLID >= wire.Multicast {
		group = 1
	}
	e.sent, e.sentWords, e.sentGroup = e.sent+1, e.sentWords+uint64(j.Words), e.sentGroup+group //nolint:gosec // it has 11 bits
	if lost {
		at.errors = more(at.errors)
		return
	}
	at.got, at.gotWords, at.gotGroup = at.got+1, at.gotWords+uint64(j.Words), at.gotGroup+group //nolint:gosec // as above
	if !at.isSwitch {
		return
	}
	j.hops++
	// OpenSM gives this port the keys of the one behind it, so a limited member's own is no sign of who it speaks to.
	if !holds(at.keysIn, j.Key|full) {
		at.gotConstraints = more(at.gotConstraints)
		return
	}
	if group == 1 {
		for _, out := range at.ends[1:] {
			if out != at && at.tables.group(j.DLID, out.number) {
				j.leave(out, delay, l)
			}
		}
		return
	}
	to := math.MaxUint8
	if int(j.DLID) < len(at.tables.unicast) {
		to = int(at.tables.unicast[j.DLID])
	}
	switch {
	case to == 0: // for the switch itself, where no program is
	case to >= len(at.ends) || to == at.number:
		at.relayErrors = more(at.relayErrors)
	default:
		j.leave(at.ends[to], delay, l)
	}
}

func (j *journey) leave(e *end, delay time.Duration, l *load) {
	if !holds(e.keysOut, j.Key) {
		e.sentConstraints = more(e.sentConstraints)
		return
	}
	j.cross(e, delay, l)
}

func more(n uint16) uint16 { return max(n, n+1) }

const full = 0x8000 // in a P_Key, that its holder may speak to all members

// holds says whether a table has the partition of a P_Key, and one of the two is a full member. Nil has all.
func holds(keys []byte, key uint16) bool {
	for i := 0; i+1 < len(keys); i += 2 {
		if k := binary.BigEndian.Uint16(keys[i:]); (k^key)&^full == 0 && k&^full != 0 && (k|key)&full != 0 {
			return true
		}
	}
	return keys == nil
}

// loses says whether the next packet is lost. It is the same ones in each run.
func (e *end) loses() bool {
	if e.loss == 0 {
		return false
	}
	e.crossed++
	return float64(random(e.guid+uint64(e.number), e.crossed)>>11)/(1<<53) < e.loss //nolint:gosec // it is a port's
}

// random is the nth number of a row that seed begins, by SplitMix64.
func random(seed, n uint64) uint64 {
	x := seed + n*0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// message is a count as ibsim takes it.
func (c *count) message(at port) []byte {
	b := binary.NativeEndian.AppendUint64(nil, at.guid)
	b = binary.NativeEndian.AppendUint64(b, c.sentWords)
	b = binary.NativeEndian.AppendUint64(b, c.gotWords)
	for _, n := range []uint32{uint32(at.number), c.sent, c.got, c.sentGroup, c.gotGroup} { //nolint:gosec // it is a port's
		b = binary.NativeEndian.AppendUint32(b, n)
	}
	for _, n := range []uint16{c.discards, c.errors, c.relayErrors, c.sentConstraints, c.gotConstraints} {
		b = binary.NativeEndian.AppendUint16(b, n)
	}
	return b
}
