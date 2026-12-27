// SPDX-License-Identifier: Apache-2.0

package infiniband

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/infiniband/wire"
)

// Limits is how much each cable carries at most, in bytes a second and in each direction. The zero is for no limit.
type Limits struct {
	Each int64
	Of   map[fabric.End]int64 // those of other cables, by either end
}

const (
	minLimit = 1_000_000
	maxLimit = 100_000_000_000
	// room is the buffer at each end of a cable with a limit, for what came over it and has not left the switch, and that of a
	// card for what has not left the card.
	room = 128 << 10
	// maxWaiting is of the bytes in all of these, as many as there are at most. So only the copies for groups can find it full,
	// and no card loses a packet to it that kept to its credits.
	maxWaiting = (maxPorts + maxNodes) * room
)

// ParseLimits takes "30MB/s" for all cables, and "leaf-1/p3=10MB/s" for one of them.
func ParseLimits(all []string) (l Limits, err error) {
	for _, text := range all {
		port, rate, one := strings.Cut(text, "=")
		if !one {
			port, rate = "", text
		}
		bytes, err := parseLimit(rate)
		if err != nil {
			return Limits{}, err
		}
		enclosure, name, _ := strings.Cut(port, "/")
		at := fabric.End{Enclosure: enclosure, Port: name}
		switch {
		case !one && l.Each != 0:
			return Limits{}, fmt.Errorf("%q is the second limit for all cables", text)
		case !one:
			l.Each = bytes
			continue
		case enclosure == "" || name == "":
			return Limits{}, fmt.Errorf("%q is not RATE or ENCLOSURE/PORT=RATE", text)
		case l.Of[at] != 0:
			return Limits{}, fmt.Errorf("%s has two limits", port)
		case l.Of == nil:
			l.Of = map[fabric.End]int64{}
		}
		l.Of[at] = bytes
	}
	if l.Each == 0 && len(l.Of) > 0 {
		return Limits{}, errors.New("one cable has a limit, and there is none for all others: give that too, as 30MB/s")
	}
	return l, nil
}

func parseLimit(text string) (int64, error) {
	digits, unit := strings.TrimRight(text, "MGB/s"), int64(0)
	switch text[len(digits):] {
	case "MB/s":
		unit = 1_000_000
	case "GB/s":
		unit = 1_000_000_000
	}
	n, err := strconv.ParseUint(digits, 10, 32)
	if err != nil || unit == 0 || digits[0] == '+' {
		return 0, fmt.Errorf("%q is no limit of a cable, which is a whole number of MB/s or GB/s, as 30MB/s", text)
	}
	if rate := int64(n) * unit; rate >= minLimit && rate <= maxLimit {
		return rate, nil
	}
	return 0, fmt.Errorf("%q is no limit of a cable, which is from 1MB/s to 100GB/s", text)
}

// Check finds what does not go with the cards and OpenSM's option qos.
func (l Limits) Check(d Data, qos bool) error {
	switch {
	case l.Each == 0:
		return nil
	case len(d.Ports) == 0:
		return errors.New("a limit of cables is for the data of cards, and there is no port of a card")
	case qos:
		return errors.New("a cable with a limit has one lane, so there is no QoS with it")
	}
	return nil
}

// checkCables finds a limit that is of no cable, or one of two of a cable.
func (l Limits) checkCables(t *topology, links []fabric.Link) error {
	at := map[cable]fabric.End{}
	for _, e := range slices.SortedFunc(maps.Keys(l.Of), compareEnds) {
		of := slices.IndexFunc(t.cables, func(c cable) bool { return links[c.link].A == e || links[c.link].B == e })
		if of < 0 {
			return fmt.Errorf("no cable of InfiniBand is meant for the port %s/%s, for its limit", e.Enclosure, e.Port)
		}
		if other, twice := at[t.cables[of]]; twice {
			return fmt.Errorf("%s/%s and %s/%s are two ends of one cable, which has one limit", other.Enclosure, other.Port,
				e.Enclosure, e.Port)
		}
		at[t.cables[of]] = e
	}
	return nil
}

func compareEnds(a, b fabric.End) int {
	return cmp.Or(strings.Compare(a.Enclosure, b.Enclosure), strings.Compare(a.Port, b.Port))
}

// limiter is what packets wait for where cables have a limit. It has a time of its own, which follows the computer's: what
// happens is at the instant that it was worked out for, however late somebody does it, so lateness changes no order. The hub's
// lock is its too.
type limiter struct {
	limits  Limits
	arrive  func(at *end, l *load) (room bool) // at an adapter's port. It has the datagram from then on, if there is room
	spent   func(datagram []byte)
	full    *uint64 // counts what had no room in flightpath
	now     int64   // nanoseconds
	due     []event // a heap, with one at most for each port that sends, and for each packet that a delay has
	number  uint64  // of events, so that those of one instant stay in their order
	lines   map[port]*line
	waiting int // bytes, in all queues
	drawn   uint64
	late    int64 // how late the last datagrams were sent
}

// line is a port at a cable with a limit: what waits to leave by it, and the buffer for what comes in.
type line struct {
	of      *limiter
	end     *end
	rate    int64
	queues  [][]*load // by the port that they came in by, and 0 for those of a card
	queued  int       // bytes, in all of them
	turn    int       // the queue that was served last
	sending *load
	stuck   bool   // there is no room at the other end
	held    int    // bytes in the buffer, with those that are on the cable to it
	left    func() // something of a card has left its queue. It may be nil

	since int64 // when it became idle or stuck
	carried
	before carried // the window of the witness
}

// carried is what a line did in a period.
type carried struct {
	packets, bytes int64
	stopped        int64 // nanoseconds in which something waited for room at the other end
	starved        int64 // and in which there was nothing only because flightpath was late
	lost           int64 // packets of a card that had no room
	given          int64 // that were given up as they could never go on
}

// load is a packet that waits, or is on a cable.
type load struct {
	journey
	first    *load // that this is a copy of, for a group. They have one count of hops
	datagram []byte
	in       *line // whose buffer it is in, nil for a card's
	last     *line // that it came by
	queued   bool
}

func (l *load) size() int { return 4 * l.Words }

type event struct {
	at     int64
	number uint64
	line   *line
	load   *load // that a delay ends for, or nil: the line has sent
}

// fit takes the ports as they are now. What waits for a cable that is out is lost, as is what is on it.
func (r *limiter) fit(p plan, links []fabric.Link) {
	for at, e := range p {
		l := r.lines[at]
		if l == nil {
			l = &line{of: r, queues: make([][]*load, len(e.ends))}
			r.lines[at] = l
		}
		l.end, e.line = e, l
	}
	for _, l := range r.lines {
		if l.rate == 0 && l.end.other != nil {
			l.rate = r.limits.Each
			for _, e := range []fabric.End{links[l.end.link].A, links[l.end.link].B} {
				l.rate = cmp.Or(r.limits.Of[e], l.rate)
			}
		}
		if !l.end.live {
			l.end.discards = l.flush(l.end.discards)
		}
	}
	for _, l := range r.lines { // whoever waited for the room that this gave
		l.start()
	}
}

// flush drops what waits, and counts it.
func (l *line) flush(count uint16) uint16 {
	l.settle()
	queues := l.queues
	l.queues = make([][]*load, len(queues))
	l.queued, l.stuck, l.since = 0, false, l.of.now
	for _, q := range queues {
		for _, p := range q {
			l.of.waiting -= p.size()
			count = more(count)
			l.of.drop(p)
		}
	}
	if l.left != nil {
		l.left()
	}
	return count
}

// settle has the time in which it is stuck counted until now.
func (l *line) settle() {
	if l.stuck {
		l.stopped += l.of.now - l.since
		l.since = l.of.now
	}
}

// send is that of an end, for a card's packet that may wait. It has the datagram from then on.
func (r *limiter) send(e *end, p wire.Packet, datagram []byte) {
	p.Payload = nil
	l := r.newLoad(p, datagram)
	l.first = l
	switch {
	case !e.active():
	case !e.own(p.DLID):
		l.cross(e, 0, l)
	case e.live:
		l.arrive(e, 0)
	}
	if !l.queued {
		r.drop(l)
	}
}

func (r *limiter) newLoad(p wire.Packet, datagram []byte) *load {
	l := &load{journey: journey{Packet: p}, datagram: datagram}
	l.arrive = func(at *end, _ time.Duration) bool {
		room := r.arrive(at, l)
		if room {
			l.datagram = nil
		}
		return room
	}
	return l
}

func (r *limiter) drop(l *load) {
	if l.datagram != nil {
		r.spent(l.datagram)
		l.datagram = nil
	}
	l.release()
}

// release gives the room of a packet back, so that whoever waits for it goes on.
func (l *load) release() {
	if in := l.in; in != nil {
		l.in = nil
		in.held -= l.size()
		if up := in.end.other; up != nil {
			up.line.start()
		}
	}
}

// enter has a packet wait to leave by the port. Only what comes from a card can find no room, as switches wait for it. Then any
// one of those that wait is lost: where it is always the one that comes last, senders that go in step lock others out.
func (l *line) enter(p *load) {
	r, from := l.of, 0
	if p.queued { // it waits elsewhere for the same group
		first, in := p.first, p.in
		p = r.newLoad(p.Packet, slices.Clone(p.datagram))
		p.first, p.in = first, in
		in.held += p.size()
		defer func() {
			if !p.queued {
				r.drop(p)
			}
		}()
	}
	if p.in != nil {
		from = p.in.end.number
	} else if !l.makeRoom(p.size()) {
		return
	}
	if r.waiting+p.size() > maxWaiting {
		*r.full++
		l.end.discards = more(l.end.discards)
		return
	}
	p.queued = true
	l.queues[from] = append(l.queues[from], p)
	l.queued += p.size()
	r.waiting += p.size()
	if l.sending == nil && !l.stuck {
		l.starved += min(r.now-l.since, r.late)
		l.start()
	}
}

// makeRoom is for a packet of a card, and says whether it is not the one that is lost.
func (l *line) makeRoom(size int) bool {
	for l.queued+size > room {
		l.lost++
		l.end.discards = more(l.end.discards)
		q := l.queues[0]
		l.of.drawn++
		i := int(random(0, l.of.drawn) % uint64(len(q)+1)) //nolint:gosec // it is below a length
		if i == len(q) {
			return false
		}
		out := q[i]
		l.queues[0] = slices.Delete(q, i, i+1)
		l.queued -= out.size()
		l.of.waiting -= out.size()
		l.of.drop(out)
	}
	return true
}

// start has the next packet leave, if there is one, the cable is free and the other end has room.
func (l *line) start() {
	if l.sending != nil || l.queued == 0 || !l.end.live {
		return
	}
	next := l.turn
	for next = (next + 1) % len(l.queues); len(l.queues[next]) == 0; {
		next = (next + 1) % len(l.queues)
	}
	p, to, now := l.queues[next][0], l.end.other.line, l.of.now
	if to.held+p.size() > room {
		if !l.stuck {
			l.stuck, l.since = true, now
		}
		return
	}
	l.settle()
	l.stuck, l.turn = false, next
	l.queues[next][0] = nil
	l.queues[next] = l.queues[next][1:]
	l.queued -= p.size()
	l.of.waiting -= p.size()
	to.held += p.size()
	l.sending = p
	l.packets, l.bytes = l.packets+1, l.bytes+int64(p.size())
	l.of.push(event{at: now + int64(p.size())*int64(time.Second)/l.rate, line: l})
	if l.left != nil {
		l.left()
	}
}

// run does all that is due.
func (r *limiter) run(now int64) {
	for len(r.due) > 0 && r.due[0].at <= now {
		e := r.pop()
		r.now = e.at
		if e.load != nil {
			e.line.over(e.load)
		} else {
			e.line.sent()
		}
	}
	r.now = max(r.now, now)
}

func (l *line) sent() {
	p := l.sending
	l.sending, l.since = nil, l.of.now
	p.release()
	p.in = l.end.other.line
	if l.end.delay > 0 {
		l.of.push(event{at: l.of.now + int64(l.end.delay), line: l, load: p})
	} else {
		l.over(p)
	}
	l.start()
}

// over has a packet be at the other end.
func (l *line) over(p *load) {
	p.queued = false
	if !l.end.live {
		l.end.discards = more(l.end.discards)
	} else {
		p.last, p.hops = l, p.first.hops
		p.pass(l.end, 0, p)
		p.first.hops = p.hops
	}
	if !p.queued {
		l.of.drop(p)
	}
}

// loosen gives up what can never go on, as each waits for room that the next one has, in a circle. A real switch does so with
// what has waited for too long. It gives the ports where that was.
func (r *limiter) loosen() (all []*line) {
	for fast := r.fast(); len(fast) > 0; fast = r.fast() {
		l := slices.MinFunc(slices.Collect(maps.Keys(fast)), func(a, b *line) int {
			return cmp.Or(strings.Compare(a.end.name, b.end.name), a.end.number-b.end.number)
		})
		for range len(fast) { // it may only lead to the circle
			at := l.end.other
			l = at.ends[1+slices.IndexFunc(at.ends[1:], func(e *end) bool { return len(e.line.queues[at.number]) > 0 })].line
		}
		for _, q := range l.queues {
			l.given += int64(len(q))
		}
		l.end.discards = l.flush(l.end.discards)
		all = append(all, l)
	}
	return all
}

// fast is the ports that wait for each other alone.
func (r *limiter) fast() map[*line]bool {
	all := map[*line]bool{}
	for _, l := range r.lines {
		if l.stuck {
			all[l] = true
		}
	}
	for again := true; again; {
		again = false
		for l := range all {
			// What is in the buffer that it waits for will leave that, but for what waits at such ports itself.
			at, leaves := l.end.other, l.end.other.line.held
			for _, out := range at.ends[1:] {
				if all[out.line] {
					for _, p := range out.line.queues[at.number] {
						leaves -= p.size()
					}
				}
			}
			if leaves > 0 {
				delete(all, l)
				again = true
			}
		}
	}
	return all
}

func (e event) before(o event) bool { return e.at < o.at || e.at == o.at && e.number < o.number }

// push and pop are those of a heap, as container/heap would put each event on the other heap.
func (r *limiter) push(e event) {
	r.number++
	e.number = r.number
	r.due = append(r.due, e)
	for i := len(r.due) - 1; i > 0; {
		up := (i - 1) / 2
		if !r.due[i].before(r.due[up]) {
			return
		}
		r.due[i], r.due[up] = r.due[up], r.due[i]
		i = up
	}
}

func (r *limiter) pop() event {
	first, last := r.due[0], len(r.due)-1
	r.due[0], r.due[last] = r.due[last], event{}
	r.due = r.due[:last]
	for i := 0; ; {
		next := 2*i + 1
		if next >= last {
			return first
		}
		if next+1 < last && r.due[next+1].before(r.due[next]) {
			next++
		}
		if !r.due[next].before(r.due[i]) {
			return first
		}
		r.due[i], r.due[next] = r.due[next], r.due[i]
		i = next
	}
}
