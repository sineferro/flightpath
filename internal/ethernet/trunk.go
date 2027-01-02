// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"bytes"
	"context"
	"encoding/binary"
	"maps"
	"net"
	"slices"
	"sync/atomic"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/ethernet/tunnel"
)

const (
	trunkSilence = 4    // seconds without a datagram, after which the trunks to a part have no carrier
	trunkWaiting = 4096 // frames for another part, and as many of it. More are lost
	trunkStates  = 64   // places for states beside those, as frames may come faster than they are passed on

	noLink    = "no link"     // as the file of neighbours has a trunk whose other end is out or without power
	otherFile = "other files" // the same of a part that was given another network, or other pods

	sayState, sayFrame = 1, 2
	stateHeader        = 1 + 8 + 8 + 4 + 8
	frameHeader        = 1 + 4 + 1 + 2 // then a copy for each switch that it goes to, and the frame
	copyBytes          = 4 + 4         // the cable that a copy goes by, and the switch that it is for
	nowhere            = 1<<32 - 1     // as the switch that a frame is for, where the spine is to find all
)

// peer is another part of the network, in another program. What goes to it and comes from it takes the tunnel of the ports on
// other computers, as if the pod were one such port: so the same hellos, runs and claims are between the two.
//
// Each says its state every second, and at once when that changes: which cables between switches are up as it knows, and which
// of its switches have hosts. A trunk is up while both ends have it in and powered, and each hears the other. Any datagram is
// heard, as states may be lost where there is much else.
type peer struct {
	name  string
	first chan []byte // the state, before all frames that wait
	out   chan []byte

	seen    atomic.Int64 // the second of the last datagram
	flooded atomic.Int64 // frames of this second for all
	most    int64        // of them, which is what its hosts may send

	// These are Serve's alone.
	run     uint64 // that said the last state
	number  uint32 // of it
	heard   bool   // a state came, and then something within trunkSilence each time
	here    bool   // it hears this part too
	problem string // why it is not
	links   bits
	edges   bits
	said    []byte // the last state to it
	count   uint32
}

func newPeer(name string) *peer {
	return &peer{name: name, first: make(chan []byte, 1), out: make(chan []byte, trunkWaiting), problem: notYet,
		most: maxFlooded} // that of an uplink, which no cable of the file is
}

// next is what is to go to the part, nil once over is closed.
func (p *peer) next(over <-chan struct{}) []byte {
	select {
	case b := <-p.first:
		return b
	default:
	}
	select {
	case b := <-p.first:
		return b
	case b := <-p.out:
		return b
	case <-over:
		return nil
	}
}

// say replaces a state that has not gone yet.
func (p *peer) say(state []byte) {
	select {
	case <-p.first:
	default:
	}
	p.first <- state
}

// split makes what a part of a network needs. The spine listens for the pods, and a pod where a port of its own is on another
// computer.
func (f *Fabric) split() {
	f.edges.Store(new([]*line))
	f.cut.Store(&map[fabric.End]string{})
	s := f.Split
	if s == nil {
		return
	}
	for _, name := range s.peers() {
		f.peers[name] = newPeer(name)
	}
	for _, name := range s.switches {
		if p := f.peers[s.parts[name]]; p != nil {
			p.most += maxFlooded * int64(s.edges[name])
		}
		if s.foreign(name) {
			f.away[name] = &line{from: fabric.End{Enclosure: name}, away: true, most: maxStations * max(s.edges[name], 1)}
		}
	}
	if s.foreign(f.Uplink.At.Enclosure) {
		f.Uplink = Uplink{}
	}
	remote := slices.ContainsFunc(s.cables, func(l fabric.Link) bool {
		return s.parts[l.A.Enclosure] == s.part && slices.ContainsFunc(f.Remote, func(p Pattern) bool {
			return p.of(l.A) != "" || p.of(l.B) != ""
		})
	})
	if !remote && (s.part != fabric.Spine || len(f.peers) == 0) {
		f.Listen = ""
	}
}

// podPort is the name by which a pod asks for its trunks at the spine. No enclosure has it.
func podPort(pod string) fabric.End { return fabric.End{Enclosure: "the pod", Port: pod} }

// join begins what goes between this part and the others.
func (f *Fabric) join(ctx context.Context) error {
	for _, p := range f.peers {
		if f.Split.part == fabric.Spine {
			port := f.desk.join(podPort(p.name), &p.seen)
			f.group.Go(func() {
				for b := p.next(ctx.Done()); b != nil; b = p.next(ctx.Done()) {
					port.Write(b) //nolint:errcheck // it gives none
				}
			})
			f.group.Go(func() {
				b := make([]byte, tunnel.MaxFrame)
				for {
					n, err := port.Read(b)
					if err != nil {
						return
					}
					f.take(ctx, p, slices.Clone(b[:n]))
				}
			})
			f.group.After(ctx, func() { port.Close() })
			continue
		}
		c, err := NewCarrier(f.Split.spine, nil, f.log)
		if err != nil {
			return err
		}
		c.carry(podPort(f.Split.part), func() { p.seen.Store(f.real.Load()) }, func() (conn, error) {
			select {
			case f.stirred <- struct{}{}: // as it can be told the state now
			default:
			}
			return &toSpine{f, ctx, p, make(chan struct{})}, nil
		})
		if f.dial != nil {
			c.dial = f.dial
		}
		f.group.Go(func() {
			if err := c.Serve(ctx, func() {}); err != nil {
				f.group.Fail(err)
			}
		})
	}
	return nil
}

// toSpine is what the Carrier of a pod takes for a host's port.
type toSpine struct {
	f    *Fabric
	ctx  context.Context
	p    *peer
	over chan struct{}
}

func (s *toSpine) Read(b []byte) (int, error) {
	if next := s.p.next(s.over); next != nil {
		return copy(b, next), nil
	}
	return 0, net.ErrClosed
}

func (s *toSpine) Write(b []byte) (int, error) { s.f.take(s.ctx, s.p, b); return len(b), nil }
func (s *toSpine) Close() error                { close(s.over); return nil }

// take acts on what a part says, and may keep its memory. A state is in force before the next frame is looked at.
func (f *Fabric) take(ctx context.Context, p *peer, b []byte) {
	switch {
	case len(b) >= stateHeader && b[0] == sayState:
		f.ask(ctx, func() error { f.hearState(p, b[1:]); return nil }) //nolint:errcheck // that it is over
	case len(b) >= frameHeader && b[0] == sayFrame:
		from, all := binary.BigEndian.Uint32(b[1:]), b[5] != 0
		copies, frame := b[frameHeader:], []byte(nil)
		if n := copyBytes * int(binary.BigEndian.Uint16(b[6:])); n <= len(copies) {
			copies, frame = copies[:n], copies[n:]
		}
		if len(frame) < header || len(frame) > maxFrame {
			return
		}
		for ; len(copies) > 0; copies = copies[copyBytes:] {
			cable, to := binary.BigEndian.Uint32(copies), binary.BigEndian.Uint32(copies[4:])
			f.fromTrunk(p, cable, from, to, all, frame)
		}
	}
}

// hearState is Serve's.
func (f *Fabric) hearState(p *peer, b []byte) {
	s := f.Split
	same := bytes.Equal(b[:8], s.same[:]) && len(b) == stateHeader-1+bytesOf(len(s.between))+bytesOf(len(s.switches))
	run, number, hears := binary.BigEndian.Uint64(b[8:]), binary.BigEndian.Uint32(b[16:]), binary.BigEndian.Uint64(b[20:])
	if run == p.run && number <= p.number && p.heard {
		return
	}
	if !same {
		if p.problem != otherFile {
			f.log.Error("another part of the network was given other cables or pods: nothing goes over the trunks to it",
				"part", p.name)
		}
		f.lose(p, otherFile)
		return
	}
	if run != p.run && p.here { // it is another life, and nothing of the last one holds
		f.lose(p, silent)
	}
	p.run, p.number, p.heard = run, number, true
	p.seen.Store(f.real.Load())
	b = b[stateHeader-1:]
	links, edges := bits(b[:bytesOf(len(s.between))]), bits(b[bytesOf(len(s.between)):])
	here := hears == f.desk.run
	if here != p.here && here {
		f.log.Info("the trunks to another part of the network are joined", "part", p.name)
	}
	changed := here != p.here || here && !bytes.Equal(links, p.links)
	if here {
		p.problem = ""
	} else if p.here { // it does not hear this part any more
		p.problem = silent
	}
	p.links, p.edges, p.here = links, edges, here
	f.edges.Store(f.allEdges())
	if changed {
		f.lay(f.up)
	} else {
		f.tellParts(false)
	}
}

// lose has the trunks to a part have no carrier, for a reason.
func (f *Fabric) lose(p *peer, why string) {
	was, told := p.here, p.problem
	p.here, p.heard, p.links, p.edges, p.problem = false, false, nil, nil, why
	f.edges.Store(f.allEdges())
	if !was && told == why {
		return
	}
	if was && why == silent {
		f.log.Warn("another part of the network is silent, and the trunks to it have no carrier", "part", p.name)
	}
	f.lay(f.up)
	for range len(p.out) {
		select {
		case <-p.out:
		default:
		}
	}
}

// watch is each second.
func (f *Fabric) watch() {
	for _, p := range f.peers {
		if p.heard && f.real.Load()-p.seen.Load() > trunkSilence {
			f.lose(p, silent)
		}
	}
	f.tellParts(true)
}

// tellParts says the state of this part to the others, where that is new or is to be said again.
func (f *Fabric) tellParts(again bool) {
	if len(f.peers) == 0 {
		return
	}
	s := f.Split
	links := newBits(len(s.between))
	for n := range s.between {
		if f.isUp(n, false) {
			links.set(n)
		}
	}
	edges := newBits(len(s.switches))
	for _, l := range f.now.Load().edges {
		if n, is := s.number[l.from.Enclosure]; is {
			edges.set(n)
		}
	}
	for _, p := range f.peers {
		hears := uint64(0)
		if p.heard {
			hears = p.run
		}
		b := binary.BigEndian.AppendUint64(nil, hears)
		b = append(append(b, links...), edges...)
		if !again && bytes.Equal(b, p.said) {
			continue
		}
		p.said = b
		p.count++
		head := binary.BigEndian.AppendUint64(append([]byte{sayState}, s.same[:]...), f.desk.run)
		p.say(append(binary.BigEndian.AppendUint32(head, p.count), b...))
	}
}

// isUp says whether a cable of Split.between is, as this part knows. Of a pod's own trunks it says what the
// pod's end is, and with heard what comes of both ends. It is Serve's.
func (f *Fabric) isUp(n int, heard bool) bool {
	s := f.Split
	c := s.cables[s.between[n]]
	a, b := s.parts[c.A.Enclosure], s.parts[c.B.Enclosure]
	own := f.ownUp[c.A]
	said := func(part string) bool {
		if s.part != fabric.Spine {
			part = fabric.Spine
		}
		p := f.peers[part]
		return p != nil && p.here && p.links.has(n)
	}
	switch far := s.trunk(c); {
	case a != s.part && b != s.part:
		return said(a)
	case far == "":
		return own
	case s.part != fabric.Spine && !heard:
		return own
	default:
		return own && said(far)
	}
}

// joined are the cables that frames and ways take: those of the part that are up, and of the others what they said, in the order
// of the file.
func (f *Fabric) joined(up []fabric.Link) []fabric.Link {
	if len(f.peers) == 0 {
		return up
	}
	s := f.Split
	f.ownUp = map[fabric.End]bool{}
	var hosts []fabric.Link
	at := map[fabric.End]fabric.Link{}
	for _, l := range up {
		i, is := s.byEnd[l.A]
		if _, between := slices.BinarySearch(s.between, i); !is || !between {
			hosts = append(hosts, l)
			continue
		}
		at[l.A] = l
		f.ownUp[l.A] = l.B.Enclosure == s.cables[i].B.Enclosure
	}
	all := hosts
	trouble := map[fabric.End]string{}
	for n, i := range s.between {
		c := s.cables[i]
		own, is := at[c.A]
		switch far, joins := s.trunk(c), f.isUp(n, true); {
		case is && (joins || far == ""): // also one whose plug is moved within the part
			all = append(all, own)
		case is:
			end := c.A
			if s.foreign(end.Enclosure) {
				end = c.B
			}
			if trouble[end] = f.peers[far].problem; trouble[end] == "" {
				trouble[end] = noLink
			}
		case joins: // it is another part's
			all = append(all, fabric.Link{A: c.A, B: c.B, Up: true})
		}
	}
	if was := f.cut.Swap(&trouble); f.Cut != nil && !maps.Equal(*was, trouble) {
		f.Cut(trouble)
	}
	return all
}

// allEdges are the switches of other parts that have hosts, for a frame to all of them.
func (f *Fabric) allEdges() *[]*line {
	var all []*line
	for n, name := range f.Split.switches {
		if p := f.peers[f.Split.parts[name]]; p != nil && p.here && p.edges.has(n) {
			all = append(all, f.away[name])
		}
	}
	return &all
}

// copies are those of one frame for all that wait to leave by trunks, by the part that they are for. So a burst of broadcasts
// takes one place in the queue of a part for each, not one for each of its switches.
type copies map[*peer][]byte

// send is a frame that leaves by a trunk, for who has the other end.
func (p *peer) send(s *Split, l *line, frame []byte, t trip) {
	number := func(name string) uint32 {
		n, is := s.number[name]
		if !is {
			return nowhere
		}
		return uint32(n) //nolint:gosec // it is small, as all are
	}
	to := ""
	if t.to != nil {
		to = t.to.from.Enclosure
	}
	one := binary.BigEndian.AppendUint32(nil, uint32(l.cable)) //nolint:gosec // the same
	one = binary.BigEndian.AppendUint32(one, number(to))
	if t.copies != nil {
		t.copies[p] = append(t.copies[p], one...)
		return
	}
	p.post(number(t.from), t.all, one, frame)
}

// post queues a frame with its copies, in as many datagrams of the tunnel as their list needs.
func (p *peer) post(from uint32, all bool, list, frame []byte) {
	most := (tunnel.MaxFrame - frameHeader - len(frame)) / copyBytes * copyBytes
	for part := range slices.Chunk(list, most) {
		b := make([]byte, 0, frameHeader+len(part)+len(frame))
		b = append(binary.BigEndian.AppendUint32(append(b, sayFrame), from), 0)
		if all {
			b[len(b)-1] = 1
		}
		b = binary.BigEndian.AppendUint16(b, uint16(len(part)/copyBytes)) //nolint:gosec // it fits a datagram
		select {
		case p.out <- append(append(b, part...), frame...):
		default:
		}
	}
}

// flush queues what was gathered of a frame that came in at a switch.
func (s *Split) flush(c copies, from string, all bool, frame []byte) {
	for p, list := range c {
		p.post(uint32(s.number[from]), all, list, frame) //nolint:gosec // it is small, as all are
	}
}

// fromTrunk is a frame of another part. What came down from the spine stays in the pod, whatever the ways are.
func (f *Fabric) fromTrunk(p *peer, cable, from, to uint32, all bool, frame []byte) {
	s, t := f.Split, f.now.Load()
	if int64(cable) >= int64(len(s.cables)) {
		return
	}
	c := s.cables[cable]
	far, near := c.A, c.B
	if s.foreign(near.Enclosure) {
		far, near = near, far
	}
	l, back := t.lines[far], t.lines[near]
	if l == nil || back == nil || back.trunk != p {
		return
	}
	if linkLocal(frame) {
		f.hear(l, frame)
		return
	}
	if f.stands(near.Enclosure) || int64(from) >= int64(len(s.switches)) {
		return
	}
	entry := s.switches[from]
	if s.part == fabric.Spine && s.parts[entry] != p.name {
		return
	}
	if s.foreign(entry) {
		f.know(island{}, [6]byte(frame[6:]), f.away[entry])
	}
	switch {
	case to == nowhere && s.part == fabric.Spine:
		if p.flooded.Add(1) > p.most {
			return
		}
		f.spread(t, near.Enclosure, entry, frame)
	case int64(to) >= int64(len(s.switches)):
	case s.foreign(s.switches[to]):
		if s.part == fabric.Spine {
			f.carry(t, near.Enclosure, frame, trip{to: f.away[s.switches[to]], from: entry, all: all})
		}
	default:
		f.deliver(t, near.Enclosure, s.switches[to], frame, all)
	}
}

// deliver is for the hosts at a switch of this part, or for the one that the frame is to wherever in the part it is by now.
func (f *Fabric) deliver(t *topology, at, name string, frame []byte, all bool) {
	known := f.where(island{}, [6]byte(frame))
	if known != nil {
		if !known.away && (!all || known.from.Enclosure == name) {
			f.carry(t, at, frame, trip{to: known, down: true})
		}
		return
	}
	for _, to := range t.edges {
		if to.from.Enclosure == name {
			f.carry(t, at, frame, trip{to: to, down: true})
		}
	}
}

// spread is a frame for all, or to an address that its pod does not know, which came up by one trunk. The pod has passed it to
// all that it can reach by itself, and the spine does so to all others: to each switch from where a trunk of the pod ends, as if
// it had come there.
func (f *Fabric) spread(t *topology, at, entry string, frame []byte) {
	var others []string // where the other trunks of the pod end, once they are needed
	gathered := copies{}
	carry := func(to *line, all bool) {
		if t.inside(entry, to.from.Enclosure) {
			return
		}
		way := trip{to: to, from: entry, all: all, copies: gathered}
		if at == to.from.Enclosure || t.way(at, way, frame) != nil {
			f.carry(t, at, frame, way)
			return
		}
		if others == nil {
			others = t.above(entry)
		}
		for _, other := range others {
			if t.way(other, way, frame) != nil {
				f.carry(t, other, frame, way)
				return
			}
		}
	}
	known := f.where(island{}, [6]byte(frame))
	if known != nil {
		carry(known, false)
	} else {
		for _, to := range t.edges {
			carry(to, false)
		}
		for _, to := range *f.edges.Load() {
			carry(to, true)
		}
	}
	f.Split.flush(gathered, entry, known == nil, frame)
}
