// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"slices"
	"sync/atomic"

	"github.com/sineferro/flightpath/fabric"
)

// topology is the cables that are up. It does not change once it is made, and its lines pass from one to the next.
type topology struct {
	*ways
	lines map[fabric.End]*line // by the end that each leaves from
	edges []*line              // those from a switch to a host
}

// line is one direction of a cable, for as long as the cable is in the same two ports and up. What is known by it goes with it.
type line struct {
	from, to fabric.End
	switched bool  // from is a switch's
	host     *wire // at to, nil for a switch
	fault    atomic.Pointer[fault]
	since    atomic.Int64 // when LLDP began anew
	flooded  atomic.Int64 // frames of this second for all ports, of an edge
	stations int          // that are at to. Fabric.mu is held
}

// ways are the shortest ones between switches. They pass from one topology to the next while the cables between switches stay.
type ways struct {
	between []*line // from switch to switch
	number  map[string]int
	seeds   []uint64  // of what each switch chooses, by its name so that a flow keeps its way when others are counted anew
	into    [][]*line // by the switch that they lead to
	// to is by the switch to go to, and in it the first lines are by the switch to go from. It is worked out when a frame first
	// needs it: a large site has thousands of switches, and most frames go to a few.
	to []atomic.Pointer[[][]*line]
}

// newTopology keeps the lines of the old one whose cable is still in place, and gives those that are new.
func newTopology(old *topology, cables []fabric.Link, wires map[fabric.End]*wire) (t *topology, added []*line) {
	t = &topology{lines: make(map[fabric.End]*line, 2*len(cables))}
	var between []*line
	for _, c := range cables {
		if t.lines[c.A] != nil || t.lines[c.B] != nil {
			continue // no port has two cables
		}
		for _, ends := range [][2]fabric.End{{c.A, c.B}, {c.B, c.A}} {
			l := old.lines[ends[0]]
			if l == nil || l.to != ends[1] {
				l = &line{from: ends[0], to: ends[1], host: wires[ends[1]], switched: wires[ends[0]] == nil}
				added = append(added, l)
			}
			t.lines[l.from] = l
			switch {
			case !l.switched:
			case l.host != nil:
				t.edges = append(t.edges, l)
			default:
				between = append(between, l)
			}
		}
	}
	if t.ways = old.ways; t.ways == nil || !slices.Equal(old.between, between) {
		t.ways = newWays(between)
	}
	return t, added
}

func newWays(between []*line) *ways {
	w := &ways{between: between, number: map[string]int{}}
	for _, l := range between { // each cable has a line either way, so every switch is at the end of one
		to, known := w.number[l.to.Enclosure]
		if !known {
			to = len(w.into)
			w.number[l.to.Enclosure] = to
			w.into = append(w.into, nil)
			w.seeds = append(w.seeds, hash(0, []byte(l.to.Enclosure)))
		}
		w.into[to] = append(w.into[to], l)
	}
	w.to = make([]atomic.Pointer[[][]*line], len(w.into))
	return w
}

// lead finds the ways to a switch from every other.
func (w *ways) lead(to int) [][]*line {
	first, far := make([][]*line, len(w.into)), make([]int, len(w.into)) // far is one more than the cables, and 0 for not seen
	far[to] = 1
	for queue := []int{to}; len(queue) > 0; queue = queue[1:] {
		for _, l := range w.into[queue[0]] {
			at := w.number[l.from.Enclosure]
			if far[at] == 0 {
				far[at] = far[queue[0]] + 1
				queue = append(queue, at)
			}
			if far[at] == far[queue[0]]+1 {
				first[at] = append(first[at], l)
			}
		}
	}
	return first
}

// way is the line that a frame takes from a switch towards an edge, one of the shortest ways and the same for all frames
// between two stations. It is nil where no way is up.
func (w *ways) way(at string, edge *line, frame []byte) *line {
	if at == edge.from.Enclosure {
		return edge
	}
	from, joined := w.number[at]
	to, too := w.number[edge.from.Enclosure]
	if !joined || !too {
		return nil
	}
	first := w.to[to].Load()
	if first == nil { // two may work it out at once, and find the same
		found := w.lead(to)
		first = &found
		w.to[to].Store(first)
	}
	if ways := (*first)[from]; len(ways) > 0 {
		return ways[hash(w.seeds[from], frame[:12])%uint64(len(ways))]
	}
	return nil
}

func (c *Config) isHost(e fabric.End) bool {
	return e == c.Uplink.outside() || !c.SwitchPort(e) &&
		slices.ContainsFunc(slices.Concat(c.Taps, c.Sockets, c.UDP, c.Remote), func(p Pattern) bool { return p.of(e) != "" })
}

// cables are those that are the fabric's: of the hosts' ports, of the switches that they lead to, and so on from switch to
// switch. A cable is where its plugs are now.
func (c *Config) cables(links []fabric.Link) ([]fabric.Link, error) {
	own, switches := make([]bool, len(links)), map[string]bool{}
	for before := -1; before != len(switches); {
		before = len(switches)
		for i, l := range links {
			own[i] = own[i] || slices.ContainsFunc([]fabric.End{l.A, l.B}, func(e fabric.End) bool {
				return c.isHost(e) || switches[e.Enclosure] && c.SwitchPort(e)
			})
			for _, e := range []fabric.End{l.A, l.B, l.To} {
				if own[i] && !c.isHost(e) {
					switches[e.Enclosure] = true
				}
			}
		}
	}
	var cables []fabric.Link
	for i, l := range links {
		if !own[i] {
			continue
		}
		if l.Moved() {
			l.B = l.To
		}
		cables = append(cables, l)
	}
	if len(cables) == 0 {
		return nil, errNoCables
	}
	return cables, nil
}
