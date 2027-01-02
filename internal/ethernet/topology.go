// SPDX-License-Identifier: Apache-2.0

package ethernet

import (
	"slices"
	"strings"
	"sync/atomic"
	"unique"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/union"
)

// topology is the cables that are up. It does not change once it is made, and its lines pass from one to the next.
type topology struct {
	apart map[string]island // of each switch, nil where all are one
	*ways
	lines map[fabric.End]*line // by the end that each leaves from
	edges []*line              // those from a switch to a host
}

// island is switches that cables join without passing a device. Each knows its addresses by itself, as a device between two
// has one behind a port of both. The zero value is all switches, where there are no devices.
type island = unique.Handle[string]

// islands are those of each switch, by all cables that there are, in or out, so that one which is cut forgets nothing.
func (c *Config) islands(cables []fabric.Link) map[string]island {
	if c.Devices == nil {
		return nil
	}
	switched := func(e fabric.End) bool { return !c.isHost(e) && (e == c.Uplink.At || c.SwitchPort(e)) }
	var names []string
	for _, l := range cables {
		for _, e := range []fabric.End{l.A, l.B} {
			if switched(e) {
				names = append(names, e.Enclosure)
			}
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	sets := union.New[int](len(names))
	for _, l := range cables {
		if switched(l.A) && switched(l.B) {
			a, _ := slices.BinarySearch(names, l.A.Enclosure)
			b, _ := slices.BinarySearch(names, l.B.Enclosure)
			sets.Join(a, b)
		}
	}
	members := make([][]string, len(names))
	for n, name := range names {
		of := sets.Find(n)
		members[of] = append(members[of], name)
	}
	all := make(map[string]island, len(names))
	for _, m := range members {
		if len(m) == 0 {
			continue
		}
		is := unique.Make(strings.Join(m, " ")) // which no name has
		for _, name := range m {
			all[name] = is
		}
	}
	return all
}

// line is one direction of a cable, for as long as the cable is in the same two ports and up. What is known by it goes with it.
type line struct {
	from, to fabric.End
	switched bool  // from is a switch's
	host     *wire // at to, nil for a switch
	fault    atomic.Pointer[fault]
	since    atomic.Int64 // when LLDP began anew
	flooded  atomic.Int64 // frames of this second for all ports, of an edge
	spanned  atomic.Int64 // frames of this second of a spanning tree, of an edge
	stations int          // that are at to. Fabric.mu is held
	most     int          // of them

	// Of a network that is split:
	cable int   // by its place in the file
	trunk *peer // that has to
	far   bool  // from is another part's, which sends by it and not this one
	away  bool  // it stands for all hosts at from, a switch of another part. None stands for every switch of the spine
}

// trip is where a frame is on its way to.
type trip struct {
	to   *line  // to a host, or one that is away. It is nil until that is looked up
	from string // the switch where the frame came in
	down bool   // it came from the spine, or is to stay in its pod
	all  bool   // it is for all hosts at the switch that to is from
	// copies gathers what leaves by trunks, nil where each goes at once.
	copies copies
}

// ways are the shortest ones between switches. They pass from one topology to the next while the cables between switches stay.
type ways struct {
	between []*line // from switch to switch
	number  map[string]int
	seeds   []uint64  // of what each switch chooses, by its name so that a flow keeps its way when others are counted anew
	into    [][]*line // by the switch that they lead to
	pod     []string  // of each switch, "" for the spine, as all of a network in one piece is
	// to is by the switch to go to, and the last is to any of the spine. In it the first lines are by the node to go from. It is
	// worked out when a frame first needs it: a large site has thousands of switches, and most frames go to a few.
	to []atomic.Pointer[[][]*line]
}

// node is a switch, and in a pod whether a frame there may still go up: one that came down does not.
func (w *ways) node(n int, down bool) int {
	if down || w.pod[n] == "" {
		return 2 * n
	}
	return 2*n + 1
}

// newTopology keeps the lines of the old one whose cable is still in place, and gives those that are new.
func (f *Fabric) newTopology(old *topology, cables []fabric.Link) (t *topology, added []*line) {
	t = &topology{apart: f.apart, lines: make(map[fabric.End]*line, 2*len(cables))}
	var between []*line
	for _, c := range cables {
		if t.lines[c.A] != nil || t.lines[c.B] != nil {
			continue // no port has two cables
		}
		for _, ends := range [][2]fabric.End{{c.A, c.B}, {c.B, c.A}} {
			l := old.lines[ends[0]]
			if l == nil || l.to != ends[1] {
				l = &line{from: ends[0], to: ends[1], host: f.wires[ends[1]], switched: f.wires[ends[0]] == nil,
					most: maxStations}
				f.place(l)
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
		t.ways = newWays(between, f.Split.pod)
	}
	return t, added
}

// place has a line of a network that is split know whose its ends are.
func (f *Fabric) place(l *line) {
	s := f.Split
	if s == nil {
		return
	}
	if l.far = s.foreign(l.from.Enclosure); !l.far && s.foreign(l.to.Enclosure) {
		l.trunk = f.peers[s.parts[l.to.Enclosure]]
		i, is := s.byEnd[l.from]
		if !is {
			i = s.byEnd[l.to]
		}
		l.cable = i
	}
}

func newWays(between []*line, pod func(string) string) *ways {
	w := &ways{between: between, number: map[string]int{}}
	for _, l := range between { // each cable has a line either way, so every switch is at the end of one
		to, known := w.number[l.to.Enclosure]
		if !known {
			to = len(w.into)
			w.number[l.to.Enclosure] = to
			w.into = append(w.into, nil)
			w.seeds = append(w.seeds, hash(0, []byte(l.to.Enclosure)))
			w.pod = append(w.pod, pod(l.to.Enclosure))
		}
		w.into[to] = append(w.into[to], l)
	}
	w.to = make([]atomic.Pointer[[][]*line], len(w.into)+1)
	return w
}

// lead finds the ways to a switch from every node, or to the spine from the pods.
func (w *ways) lead(to int) [][]*line {
	first, far := make([][]*line, 2*len(w.into)), make([]int, 2*len(w.into)) // far is the cables and one, 0 for not seen
	var queue []int
	begin := func(node int) {
		if far[node] == 0 {
			far[node] = 1
			queue = append(queue, node)
		}
	}
	if to < len(w.into) {
		begin(w.node(to, true))
		begin(w.node(to, false))
	} else {
		for n, pod := range w.pod {
			if pod == "" {
				begin(w.node(n, true))
			}
		}
	}
	for ; len(queue) > 0; queue = queue[1:] {
		next := queue[0]
		into, down := next/2, next%2 == 0
		for _, l := range w.into[into] {
			n := w.number[l.from.Enclosure]
			at := w.node(n, down)
			switch {
			case w.pod[n] == w.pod[into]:
			case w.pod[into] == "": // from a pod up
				at = w.node(n, false)
			case !down: // from the spine down, after which it does not go up again
				continue
			}
			if far[at] == 0 {
				far[at] = far[next] + 1
				queue = append(queue, at)
			}
			if far[at] == far[next]+1 {
				first[at] = append(first[at], l)
			}
		}
	}
	return first
}

// leads is lead, once.
func (w *ways) leads(to int) [][]*line {
	first := w.to[to].Load()
	if first == nil { // two may work it out at once, and find the same
		found := w.lead(to)
		first = &found
		w.to[to].Store(first)
	}
	return *first
}

// way is the line that a frame takes from a switch on its trip, one of the shortest ways and the same for all frames between two
// stations. It is nil where no way is up.
func (w *ways) way(at string, on trip, frame []byte) *line {
	if at == on.to.from.Enclosure && !on.to.away {
		return on.to
	}
	from, joined := w.number[at]
	to, too := w.number[on.to.from.Enclosure]
	if on.to == anySpine {
		to, too = len(w.into), true
	}
	if !joined || !too {
		return nil
	}
	if ways := w.leads(to)[w.node(from, on.down)]; len(ways) > 0 {
		return ways[hash(w.seeds[from], frame[:12])%uint64(len(ways))]
	}
	return nil
}

// inside says whether a way between two switches of one part leads through no other.
func (w *ways) inside(from, to string) bool {
	a, is := w.number[from]
	b, too := w.number[to]
	return from == to || is && too && w.pod[a] == w.pod[b] && len(w.leads(b)[w.node(a, true)]) > 0
}

// above is the switches of the spine with a trunk to a pod, as far as a switch of that reaches them inside it.
func (w *ways) above(entry string) []string {
	all, seen := []string{}, map[string]bool{}
	for _, l := range w.between {
		if name := l.from.Enclosure; l.trunk != nil && !seen[name] && w.inside(entry, l.to.Enclosure) {
			all, seen[name] = append(all, name), true
		}
	}
	return all
}

func (c *Config) isHost(e fabric.End) bool {
	return e == c.Uplink.outside() || c.Devices != nil && c.Devices.Has(e.Enclosure) || !c.SwitchPort(e) &&
		slices.ContainsFunc(slices.Concat(c.Taps, c.Sockets, c.UDP, c.Remote), func(p Pattern) bool { return p.of(e) != "" })
}

// cables are those that are the fabric's: of the hosts' ports, of the switches that they lead to, and so on from switch to
// switch. A cable is where its plugs are now.
func (c *Config) cables(links []fabric.Link) ([]fabric.Link, error) {
	if c.Split != nil {
		return c.Split.own(links)
	}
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
