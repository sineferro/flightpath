// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"hash/fnv"
	"slices"
	"sync/atomic"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

const (
	header   = 14
	maxFrame = header + 2*4 + 9216 // two tags, and the MTU that switches have for jumbo frames

	maxStations = 1024             // at a port. The frames for more go to all ports
	behindMost  = 10 * time.Second // of the seconds of the site that are made good
	stationLife = 300              // seconds without a frame of its own
	maxFlooded  = 1000             // frames a second from a port for all ports. More are lost
	maxSpanning = 100              // frames a second of a spanning tree from a port. More are lost
	maxLate     = 1024             // frames that a delay holds in each direction of a cable. More are lost
)

// heardAt is an address in an island.
type heardAt struct {
	in  island
	mac [6]byte
}

// station is where an address was last heard.
type station struct {
	at   *line
	seen int64
}

// read takes the frames of a host's port until its wire is closed.
func (f *Fabric) read(e fabric.End, w *wire) {
	b := make([]byte, maxFrame+1) // a longer frame is cut to that, and so is told from one that fits
	for {
		n, err := w.Read(b)
		if err != nil {
			select {
			case <-w.over:
			default:
				f.log.Error("no more frames come from a host's port", "port", e.Enclosure+"/"+e.Port, "error", err)
				w.ended.Store(&err)
				select {
				case f.ended <- struct{}{}:
				default:
				}
			}
			return
		}
		if l := f.now.Load().lines[e]; l != nil && n >= header && n <= maxFrame {
			f.cross(l, slices.Clone(b[:n]), trip{})
		}
	}
}

// cross takes a frame over a line, on its way to an edge if that is known. Nobody changes a frame once it was read.
func (f *Fabric) cross(l *line, frame []byte, on trip) {
	w := l.fault.Load()
	switch {
	case w == nil:
		f.arrive(l, frame, on)
	case w.loses():
	case w.delay == 0:
		f.arrive(l, frame, on)
	default:
		on.copies = nil // what is gathered will have left by then
		select {
		case w.late <- late{time.After(w.delay), frame, on}:
		default:
		}
	}
}

func (f *Fabric) arrive(l *line, frame []byte, on trip) {
	t := f.now.Load()
	switch {
	case t.lines[l.from] != l: // the cable is out by now
	case l.host != nil:
		l.host.send(frame)
	case l.trunk != nil:
		l.trunk.send(f.Split, l, frame, on)
	case linkLocal(frame) && on.to == nil: // one that is on its way is a spanning tree's
		if f.Devices != nil && ofSpanningTree(frame) && f.Devices.Has(l.from.Enclosure) {
			f.span(t, l, frame)
		} else {
			f.hear(l, frame)
		}
	case f.stands(l.to.Enclosure):
	case on.to != nil:
		f.carry(t, l.to.Enclosure, frame, on)
	default:
		f.enter(t, l, frame)
	}
}

func (f *Fabric) stands(name string) bool {
	_, stopped := (*f.stopped.Load())[name]
	return stopped
}

// enter is a frame that comes into the fabric from a host. One copy for each edge is made here and nowhere else, so nothing is
// passed on twice, whatever loops the cables make. In a pod one more goes up, and the spine makes the rest.
func (f *Fabric) enter(t *topology, l *line, frame []byte) {
	from, at := t.lines[l.to], l.to.Enclosure
	if frame[6]&1 != 0 {
		return // no station has a group's address
	}
	in := t.apart[at]
	if from.to == f.Uplink.outside() && f.within(in, [6]byte(frame[6:]), from) {
		return
	}
	if to := f.find(in, [6]byte(frame), [6]byte(frame[6:]), from); to != nil {
		if to != from {
			f.carry(t, at, frame, trip{to: to, from: at})
		}
		return
	}
	if from.flooded.Add(1) > maxFlooded {
		return
	}
	for _, to := range t.edges {
		if to != from {
			f.carry(t, at, frame, trip{to: to, from: at, down: true})
		}
	}
	switch {
	case f.Split == nil:
	case f.Split.part != fabric.Spine:
		f.carry(t, at, frame, trip{to: anySpine, from: at})
	default:
		gathered := copies{}
		for _, to := range *f.edges.Load() {
			f.carry(t, at, frame, trip{to: to, from: at, all: true, copies: gathered})
		}
		f.Split.flush(gathered, at, true, frame)
	}
}

// ofSpanningTree says whether a frame is of a spanning tree, by the address that it is to.
func ofSpanningTree(frame []byte) bool { return [6]byte(frame) == [6]byte{0x01, 0x80, 0xc2} }

// span is a frame of the spanning tree of a device. flightpath's switches do not loop, but through devices there can be a loop,
// and they have to see it. So it goes to the other devices that a way leads to, as over one cable, and to no host.
func (f *Fabric) span(t *topology, l *line, frame []byte) {
	from, at := t.lines[l.to], l.to.Enclosure
	// They have a bound of their own: a tree that loses them to a storm of broadcasts opens a port and makes a loop.
	if f.stands(at) || from.spanned.Add(1) > maxSpanning {
		return
	}
	for _, to := range t.edges {
		if to != from && f.Devices.Has(to.to.Enclosure) {
			f.carry(t, at, frame, trip{to: to, from: at, down: true})
		}
	}
}

// anySpine stands for the nearest switch of the spine.
var anySpine = &line{away: true}

// within says whether an address is a host's of the site. Some bridges outside send a frame back where it came from, and with it
// the host would seem to have moved there.
func (f *Fabric) within(in island, address [6]byte, uplink *line) bool {
	at := f.where(in, address)
	return at != nil && at != uplink
}

func (f *Fabric) carry(t *topology, at string, frame []byte, on trip) {
	if l := t.way(at, on, frame); l != nil {
		f.cross(l, frame, on)
	}
}

// find learns where src is, and gives where dst is, nil where that is not known.
func (f *Fabric) find(in island, dst, src [6]byte, from *line) *line {
	to := f.where(in, dst)
	f.know(in, src, from)
	return to
}

// where is the line to an address, nil where that is not known.
func (f *Fabric) where(in island, address [6]byte) *line {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.stations[heardAt{in, address}].at
}

// know has an address be where a frame of it came from.
func (f *Fabric) know(in island, src [6]byte, from *line) {
	now, key := f.seconds.Load(), heardAt{in, src}
	f.mu.RLock()
	was := f.stations[key]
	f.mu.RUnlock()
	if was.at != from || was.seen != now {
		f.learn(key, station{from, now})
	}
}

func (f *Fabric) learn(address heardAt, s station) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if was := f.stations[address].at; was != s.at {
		if was != nil {
			was.stations--
			delete(f.stations, address)
		}
		if s.at.stations == s.at.most {
			return
		}
		s.at.stations++
	}
	f.stations[address] = s
}

// fault is what is wrong with a line.
type fault struct {
	loss  float64
	delay time.Duration
	seed  uint64
	sent  atomic.Uint64
	late  chan late
	over  chan struct{}
}

// late is a frame that is on its way for a while.
type late struct {
	due   <-chan time.Time
	frame []byte
	on    trip
}

// hash is the same in every run.
func hash(seed uint64, b []byte) uint64 {
	h := fnv.New64a()
	h.Write(b)
	return mix(seed + h.Sum64())
}

// mix is the last step of SplitMix64, which makes a random number of a count.
func mix(x uint64) uint64 {
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// loses says whether the next frame is lost. A seed gives the same frames each time.
func (w *fault) loses() bool {
	return w.loss > 0 && float64(mix(w.seed+w.sent.Add(1)*0x9e3779b97f4a7c15)>>11)/(1<<53) < w.loss
}

// impair makes a line lose and delay from now on as is said. What was held is lost if that is a change.
func (f *Fabric) impair(l *line, loss float64, delay time.Duration) {
	was := l.fault.Load()
	if was == nil && loss == 0 && delay == 0 || was != nil && was.loss == loss && was.delay == delay {
		return
	}
	if was != nil {
		close(was.over)
	}
	if loss == 0 && delay == 0 {
		l.fault.Store(nil)
		return
	}
	w := &fault{loss: loss, delay: delay, seed: hash(f.Seed, []byte(l.from.Enclosure+"/"+l.from.Port)),
		late: make(chan late, maxLate), over: make(chan struct{})}
	l.fault.Store(w)
	f.group.Go(func() {
		for {
			select {
			case x := <-w.late:
				select {
				case <-x.due:
					f.arrive(l, x.frame, x.on)
				case <-w.over:
					return
				}
			case <-w.over:
				return
			}
		}
	})
}
