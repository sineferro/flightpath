// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"encoding/binary"
	"fmt"
	"iter"
	"math/big"
	"slices"
)

// Ways are the ways that traffic may take.
type Ways int

const (
	AnyWay Ways = iota
	UpDown      // up any number of levels and then down, as up*/down* routing has it; needs the levels
)

// endless is the capacity of a turn inside a switch, above any sum of rates.
const endless = 1 << 60

// graph has the ways as arcs: a switch is one node, or two for up and then down, one that is still going up and one that goes
// down already. Arc e^1 runs against arc e. The last two nodes are the source and the sink of a flow.
type graph struct {
	switches   int32
	twice      bool
	to         []int32
	capacity   []int64
	start, arc []int32 // the arcs that leave node v are arc[start[v]:start[v+1]]
	left       []int64 // of the capacity, by the flow at work
	touched    []int32
	dist, next []int32
	queue      []int32
	work       int64 // the arcs looked at so far
}

func (f *Fabric) graph(w Ways) (*graph, error) {
	n := int32(len(f.names)) // #nosec G115 -- MaxSwitches
	g := &graph{switches: n, twice: w == UpDown}
	from := []int32{}
	add := func(a, b int32, there, back int64) {
		from, g.to, g.capacity = append(from, a, b), append(g.to, b, a), append(g.capacity, there, back)
	}
	nodes := n + 2
	if g.twice {
		if err := f.levelled(); err != nil {
			return nil, err
		}
		nodes += n
	}
	for s := range n {
		add(nodes-2, s, 0, 0)
		add(g.exit(s), nodes-1, 0, 0)
	}
	for _, t := range f.trunks {
		if g.twice {
			add(t.a, t.b, t.rate, 0)
			add(n+t.b, n+t.a, t.rate, 0)
		} else {
			add(t.a, t.b, t.rate, t.rate)
		}
	}
	if g.twice {
		for s := range n {
			add(s, n+s, endless, 0)
		}
	}
	g.start, g.arc = make([]int32, nodes+1), make([]int32, len(from))
	for _, v := range from {
		g.start[v+1]++
	}
	for v := range nodes {
		g.start[v+1] += g.start[v]
	}
	at := slices.Clone(g.start)
	for e, v := range from {
		g.arc[at[v]] = int32(e) // #nosec G115 -- MaxLinks
		at[v]++
	}
	g.left, g.dist = slices.Clone(g.capacity), make([]int32, nodes)
	return g, nil
}

// exit is the node at which traffic for the terminals of switch s arrives. It starts at node s.
func (g *graph) exit(s int32) int32 {
	if g.twice {
		return g.switches + s
	}
	return s
}

// hops is the switches on a way of so many arcs. Up and then down, every way has one turn, which is an arc of its own.
func (g *graph) hops(arcs int32) int {
	if g.twice {
		return int(arcs)
	}
	return int(arcs) + 1
}

// search fills dist with the least number of arcs from v, or to v if back, over those that have some of what is given, and
// queue with the nodes it reached, nearest first.
func (g *graph) search(v, back int32, capacity []int64) {
	for i := range g.dist {
		g.dist[i] = -1
	}
	g.dist[v], g.queue = 0, append(g.queue[:0], v)
	for i := 0; i < len(g.queue); i++ {
		v := g.queue[i]
		for _, e := range g.arc[g.start[v]:g.start[v+1]] {
			if u := g.to[e]; g.dist[u] < 0 && capacity[e^back] > 0 {
				g.dist[u] = g.dist[v] + 1
				g.queue = append(g.queue, u)
			}
		}
		g.work += int64(g.start[v+1] - g.start[v])
	}
}

// flow is the maximum flow, where switch s sends at most a[s] and takes at most b[s] (Dinic's method).
func (g *graph) flow(a, b []int64) (total int64) {
	for _, e := range g.touched {
		g.left[e], g.left[e^1] = g.capacity[e], g.capacity[e^1]
	}
	g.touched = g.touched[:0]
	for s := range g.switches {
		g.left[4*s], g.left[4*s+1], g.left[4*s+2], g.left[4*s+3] = a[s], 0, b[s], 0
	}
	source, sink := int32(len(g.dist)-2), int32(len(g.dist)-1) // #nosec G115 -- MaxSwitches
	for g.search(source, 0, g.left); g.dist[sink] >= 0; g.search(source, 0, g.left) {
		g.next = append(g.next[:0], g.start[:len(g.dist)]...)
		total += g.push(source, sink, endless)
	}
	return total
}

func (g *graph) push(v, sink int32, most int64) (sent int64) {
	if v == sink {
		return most
	}
	for ; g.next[v] < g.start[v+1]; g.next[v]++ {
		e := g.arc[g.next[v]]
		g.work++
		if u := g.to[e]; g.left[e] > 0 && g.dist[u] == g.dist[v]+1 {
			x := g.push(u, sink, min(most-sent, g.left[e]))
			if x == 0 {
				continue
			}
			g.left[e] -= x
			g.left[e^1] += x
			g.touched = append(g.touched, e)
			if sent += x; sent == most {
				return sent
			}
		}
	}
	return sent
}

// Flow is the most that the terminals of one set can send to those of another at once, however the traffic is split. It is
// the same the other way round.
type Flow struct {
	Rate     *big.Rat
	From, To *big.Rat // the sums of the rates of either set, of the terminals that are up
}

// Share is the flow over what the smaller side could send, 1 at most.
func (l Flow) Share() *big.Rat {
	least := l.From
	if l.To.Cmp(least) < 0 {
		least = l.To
	}
	return new(big.Rat).Quo(l.Rate, least)
}

// Flow is the maximum flow between two sets of terminals. A flow of 0 says that they are cut off.
func (f *Fabric) Flow(w Ways, from, to []string) (Flow, error) {
	g, err := f.graph(w)
	if err != nil {
		return Flow{}, err
	}
	var side [2][]int64
	taken := map[int32]bool{}
	for i, names := range [][]string{from, to} {
		side[i] = make([]int64, len(f.names))
		var sum int64
		for _, name := range names {
			t, known := f.terminal[name]
			if !known {
				return Flow{}, fmt.Errorf("topology: %w: terminal %q", ErrUnknown, name)
			}
			if taken[t] {
				return Flow{}, fmt.Errorf("topology: %w: terminal %q is named twice", ErrInput, name)
			}
			if taken[t] = true; !f.terminals[t].down {
				side[i][f.terminals[t].at] += f.terminals[t].rate
				sum += f.terminals[t].rate
			}
		}
		if sum == 0 {
			return Flow{}, fmt.Errorf("topology: a flow: %w", ErrNoTerminals)
		}
	}
	return f.between(g, side[0], side[1]), nil
}

func (f *Fabric) between(g *graph, a, b []int64) Flow {
	return Flow{f.rat(g.flow(a, b)), f.rat(sum(a)), f.rat(sum(b))}
}

func sum(all []int64) (total int64) {
	for _, x := range all {
		total += x
	}
	return total
}

// Hops has the hop count of each pair of terminals, as switches on the shortest way: 1 on the same leaf, 3 over a spine.
type Hops struct {
	Pairs  []HopCount `json:"pairs,omitempty"` // the fewest switches first
	CutOff int64      `json:"cutOff,omitzero"` // the pairs that no way joins
}

// HopCount is how many pairs of terminals have so many switches between them.
type HopCount struct {
	Switches int   `json:"switches"`
	Pairs    int64 `json:"pairs"`
}

// Largest is the hop count of the pair that is furthest apart. It does not exist while any pair is cut off: the largest over
// the others is the last of Pairs, and that can fall when a cable fails.
func (h Hops) Largest() (int, error) {
	if h.CutOff > 0 {
		return 0, fmt.Errorf("topology: the largest hop count: %w", ErrCutOff)
	}
	if len(h.Pairs) == 0 {
		return 0, fmt.Errorf("topology: the largest hop count: %w", ErrNoTerminals)
	}
	return h.Pairs[len(h.Pairs)-1].Switches, nil
}

// Hops counts all pairs of terminals, also those whose own cable is down.
func (f *Fabric) Hops(w Ways) (Hops, error) {
	g, err := f.graph(w)
	if err != nil {
		return Hops{}, err
	}
	n := int64(len(f.terminals))
	h, by := Hops{CutOff: n * (n - 1) / 2}, make([]int64, len(g.dist)+1)
	for _, c := range f.count {
		by[1] += c * (c - 1) / 2
	}
	pairs, err := f.pairs(g, f.active())
	if err != nil {
		return Hops{}, err
	}
	pairs(func(s, d, arcs int32) bool {
		if arcs >= 0 {
			by[g.hops(arcs)] += f.count[s] * f.count[d]
		}
		return true
	})
	for switches, pairs := range by {
		if pairs > 0 {
			h.Pairs = append(h.Pairs, HopCount{switches, pairs})
			h.CutOff -= pairs
		}
	}
	return h, nil
}

// pairs has the arcs between each two switches with terminals, or -1 for no way, until each returns false. Switches of one
// level that are joined to the same others are as far from everything as each other, so that one search does for all of them.
// The first of each two is one of from, the first so many switches with terminals.
func (f *Fabric) pairs(g *graph, from []int32) (func(each func(s, d, arcs int32) bool), error) {
	joined := make([][]byte, len(f.names))
	for _, t := range f.trunks {
		joined[t.a] = binary.AppendUvarint(joined[t.a], uint64(t.b)) // #nosec G115 -- an index
		joined[t.b] = binary.AppendUvarint(joined[t.b], uint64(t.a)) // #nosec G115 -- an index
	}
	leaves := f.active()
	kinds, twins := []string{}, map[string][]int32{}
	for _, s := range from {
		kind := fmt.Sprint(f.level[s], " ", string(joined[s]))
		if twins[kind] == nil {
			kinds = append(kinds, kind)
		}
		twins[kind] = append(twins[kind], s)
	}
	if len(kinds)*(len(g.to)+len(g.dist))+len(from)*len(leaves) > pairWork {
		return nil, fmt.Errorf("topology: the ways between %d switches: %w", len(leaves), ErrSize)
	}
	return func(each func(s, d, arcs int32) bool) {
		g := *g // each run has its own search
		g.dist, g.queue = slices.Clone(g.dist), nil
		for _, kind := range kinds {
			alike := twins[kind]
			g.search(alike[0], 0, g.capacity)
			for _, s := range alike {
				i, _ := slices.BinarySearch(leaves, s)
				for _, d := range leaves[i+1:] {
					if !each(s, d, g.dist[g.exit(d)]) { // d is not alike[0], which comes before s or is s
						return
					}
				}
			}
		}
	}, nil
}

// active has the switches with a terminal that is up.
func (f *Fabric) active() (switches []int32) {
	for s, n := range f.count {
		if n > 0 {
			switches = append(switches, int32(s)) // #nosec G115 -- MaxSwitches
		}
	}
	return switches
}

// severed yields each two switches of from and with terminals between which these ways do not lead. For UpDown they may be joined
// all the same, by a way that goes up again.
func (f *Fabric) severed(g *graph, from []int32) (iter.Seq2[int32, int32], error) {
	pairs, err := f.pairs(g, from)
	return func(yield func(int32, int32) bool) {
		pairs(func(s, d, arcs int32) bool { return arcs >= 0 || yield(s, d) })
	}, err
}
