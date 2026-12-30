// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"cmp"
	"fmt"
	"math/big"
	"math/bits"
	"slices"

	"github.com/sineferro/flightpath/internal/union"
)

// The bounds on the work for one figure: arcs looked at for cuts, for trees and to find what is cut off, and fractions worked
// out for a spread, those of more digits for more than one.
const (
	cutWork    = 1 << 28
	treeWork   = 1 << 27
	pairWork   = 1 << 30
	spreadWork = 1 << 22
)

// By is a fixed word for how one side of a bracket is proved, or for why there is no lower one. docs/guides/fabric-report.md says
// what each means.
type By string

const (
	ByRate       By = "rate"
	ByCut        By = "cut"
	ByTrees      By = "trees"
	ByShortest   By = "shortest-ways"
	ByThroughput By = "throughput"
	ByBoth       By = "twice-throughput"
	ByCounting   By = "all-cuts"
	ByCutOff     By = "cut-off"
	ByHalf       By = "halves"
	TooLarge     By = "too-large"
)

// Bracket is a figure between two proved bounds. It is exact where they are equal, and nothing else is.
type Bracket struct {
	Low    *big.Rat `json:"low,omitempty"` // nil where none was found: LowBy says why
	High   *big.Rat `json:"high,omitempty"`
	LowBy  By       `json:"lowBy,omitempty"`
	HighBy By       `json:"highBy,omitempty"`
}

// Exact is the figure if it is known, or else nil.
func (b Bracket) Exact() (*big.Rat, bool) {
	if b.Low == nil || b.Low.Cmp(b.High) != 0 {
		return nil, false
	}
	return b.High, true
}

// Throughput is the worst-case throughput: the part of its rate that each terminal keeps under the worst traffic in which
// none sends or receives more than its rate, if routing were ideal. 1/4 is what a blocking factor would call 4:1.
type Throughput struct {
	Bracket
	Cut Cut // the narrowest place found, which gives High; empty where High is 1
}

// Cut names the leaves whose terminals are parted, from all others where Against is nil.
type Cut struct {
	Of, Against []string
	Flow        Flow
}

// subtree is what hangs together by the switches up to a level.
type subtree struct {
	level       int
	switches    []int32
	rate, count int64 // of its terminals
	out         int64 // the capacity of its cables to switches outside
}

// forest is the subtrees, level by level, as far as the first that has all terminals. No switch without a terminal below or at
// it is in one: none is on a way up and then down. Cables down from a switch to its subtree's parts, the subtrees that it has
// joined, are in down, those to one part together. It is nil where not all terminals of the subtree are below or at the switch.
type forest struct {
	all  []subtree
	down [][][]int32 // trunks, by part, by switch
}

func (f *Fabric) forest() (t forest) {
	n := len(f.names)
	total := sum(f.count)
	set := union.New[int32](n)
	byLevel := make([][]int32, MaxLevel+1)
	for s, l := range f.level {
		byLevel[l] = append(byLevel[l], int32(s)) // #nosec G115 -- MaxSwitches
	}
	below := make([][]int32, n)
	for i, l := range f.trunks {
		below[l.b] = append(below[l.b], int32(i)) // #nosec G115 -- MaxLinks
	}
	alive, reach, of := make([]bool, n), slices.Clone(f.count), make([]int, n) // of is the last subtree of each switch
	t.down = make([][][]int32, n)
	for level, here := range byLevel {
		if len(here) == 0 {
			continue
		}
		for _, s := range here {
			alive[s], t.down[s] = f.count[s] > 0, [][]int32{}
			parts := map[int]int{}
			for _, i := range below[s] {
				a := f.trunks[i].a
				if !alive[a] {
					continue
				}
				alive[s] = true
				set.Join(s, a)
				if t.all[of[a]].level != f.level[a] {
					continue // a is not at the top of its part, and does not lead to all of it
				}
				k, known := parts[of[a]]
				if !known {
					k = len(parts)
					parts[of[a]], t.down[s] = k, append(t.down[s], nil)
					reach[s] += t.all[of[a]].count
				}
				t.down[s][k] = append(t.down[s][k], i)
			}
		}
		at := map[int32]int{}
		for _, s := range here {
			if root := set.Find(s); alive[s] {
				if _, known := at[root]; !known {
					at[root] = len(t.all)
					t.all = append(t.all, subtree{level: level})
				}
			}
		}
		for s := range int32(n) { // #nosec G115 -- MaxSwitches
			if i, known := at[set.Find(s)]; known && alive[s] {
				x := &t.all[i]
				x.switches = append(x.switches, s)
				x.rate, x.count = x.rate+f.rate[s], x.count+f.count[s]
				of[s] = i
			}
		}
		for _, l := range f.trunks {
			if i, known := at[set.Find(l.a)]; known && alive[l.a] && set.Find(l.b) != set.Find(l.a) {
				t.all[i].out += l.rate
			}
		}
		for _, s := range here {
			if alive[s] && reach[s] != t.all[of[s]].count {
				t.down[s] = nil
			}
		}
		if last := len(t.all) - 1; last >= 0 && t.all[last].count == total {
			return t
		}
	}
	return t
}

// packed is a part of all traffic that trees carry, each from a top switch down to every terminal by one switch in each
// subtree. A tree that has the part x puts x times the least of what is in and outside a subtree on the one cable up from it.
// Parts are whole numbers of a fraction that is chosen so that nothing is lost by rounding at the narrowest places.
func (f *Fabric) packed(g *graph, t forest) *big.Rat {
	if len(t.all) == 0 || t.all[len(t.all)-1].count != sum(f.count) {
		return new(big.Rat)
	}
	whole := t.all[len(t.all)-1]
	unit := int64(1)
	for _, c := range f.cuts(t.all) {
		if by := c.most / gcd(unit, c.most); by <= endless/unit {
			unit *= by
		}
	}
	unit *= endless / unit
	need := make([]int64, len(f.names)) // of the subtree that each switch is at the top of
	for _, x := range t.all {
		for _, s := range x.switches {
			if f.level[s] == x.level {
				need[s] = min(x.rate, whole.rate-x.rate)
			}
		}
	}
	room := make([]int64, len(f.trunks))
	for i, l := range f.trunks {
		if room[i] = unit; l.rate < need[l.a] {
			hi, lo := bits.Mul64(uint64(l.rate), uint64(unit)) // #nosec G115 -- capacities
			x, _ := bits.Div64(hi, lo, uint64(need[l.a]))      // #nosec G115 -- capacities
			room[i] = int64(x)                                 // #nosec G115 -- below unit
		}
	}
	// The width below each switch, and the tree that it is of: many ways may lead to one switch.
	widths, of, tree := make([]int64, len(f.names)), make([]int, len(f.names)), 0
	var widest func(s int32) int64 // leaves the trunk to take first in each part
	widest = func(s int32) int64 {
		if t.down[s] == nil {
			return 0
		}
		if of[s] == tree {
			return widths[s]
		}
		least := unit
		for _, part := range t.down[s] {
			best := int64(0)
			for k, i := range part {
				if g.work++; room[i] <= best {
					continue
				}
				if x := min(room[i], widest(f.trunks[i].a)); x > best {
					best = x
					part[0], part[k] = part[k], part[0]
				}
			}
			if least = min(least, best); least == 0 {
				break
			}
		}
		widths[s], of[s] = least, tree
		return least
	}
	var take func(s int32, x int64)
	take = func(s int32, x int64) {
		for _, part := range t.down[s] {
			room[part[0]] -= x
			take(f.trunks[part[0]].a, x)
		}
	}
	sent, end := int64(0), g.work+treeWork
	for _, s := range whole.switches {
		for x := int64(1); f.level[s] == whole.level && x > 0 && g.work < end; {
			tree++
			x = min(widest(s), unit-sent)
			take(s, x)
			sent += x
		}
	}
	return big.NewRat(sent, unit)
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// compare is a*b against c*d, none of which is below 0.
func compare(a, b, c, d int64) int {
	hi, lo := bits.Mul64(uint64(a), uint64(b))   // #nosec G115 -- capacities
	hi2, lo2 := bits.Mul64(uint64(c), uint64(d)) // #nosec G115 -- capacities
	return cmp.Or(cmp.Compare(hi, hi2), cmp.Compare(lo, lo2))
}

// carried is the lower side of the throughput, with the subtrees where there are levels.
func (f *Fabric) carried(g *graph) (b Bracket, all []subtree, err error) {
	if sum(f.count) < 2 {
		return b, nil, fmt.Errorf("topology: the worst-case throughput: %w", ErrNoTerminals)
	}
	b = Bracket{new(big.Rat), big.NewRat(1, 1), ByTrees, ByRate}
	if f.levelled() == nil {
		t := f.forest()
		all, b.Low = t.all, f.packed(g, t)
	}
	cuts := f.cuts(all)
	if b.Low.Sign() > 0 && (len(cuts) == 0 || b.Low.Cmp(big.NewRat(min(cuts[0].out, cuts[0].most), cuts[0].most)) >= 0) {
		return b, all, nil
	}
	if b.Low.Sign() == 0 {
		from := f.active()
		if !g.twice {
			from = from[:1] // what one switch reaches by any way reaches all the rest
		}
		severed, err := f.severed(g, from)
		if err != nil {
			return b, all, err
		}
		for s, d := range severed {
			return b, all, fmt.Errorf("topology: %w: those at %q and %q", ErrCutOff, f.names[s], f.names[d])
		}
	}
	if load := f.spread(g, f.active()); load != nil && load.Inv(load).Cmp(b.Low) > 0 {
		b.Low, b.LowBy = load, ByShortest
	}
	if b.Low.Sign() == 0 {
		b.Low, b.LowBy = nil, TooLarge
	}
	return b, all, nil
}

// Throughput looks at the terminals that are attached and up: one that is half filled may be at 1 and not be when it is full.
// It does not exist where some of them are cut off from each other.
func (f *Fabric) Throughput(w Ways) (t Throughput, err error) {
	g, err := f.graph(w)
	if err != nil {
		return t, err
	}
	b, all, err := f.carried(g)
	if t.Bracket = b; err != nil {
		return Throughput{}, err
	}
	g.work = 0
	try := func(of, against []int32) bool {
		a, b := make([]int64, len(f.names)), slices.Clone(f.rate)
		if against != nil {
			clear(b)
		}
		for _, s := range of {
			a[s], b[s] = f.rate[s], 0
		}
		for _, s := range against {
			b[s] = f.rate[s]
		}
		if l := f.between(g, a, b); l.Share().Cmp(t.High) < 0 {
			t.High, t.HighBy, t.Cut = l.Share(), ByCut, Cut{f.named(of), f.named(against), l}
		}
		_, exact := t.Exact()
		return !exact && g.work < cutWork
	}
	if _, exact := t.Exact(); exact {
		return t, nil
	}
	cuts := f.cuts(all)
	for i, c := range cuts {
		more := try(c.leaves, nil)
		for _, d := range cuts[:i] {
			more = more && try(d.leaves, c.leaves)
		}
		if !more {
			break
		}
	}
	for _, h := range f.halves(all) { // few enough to be tried whatever the others took
		if _, exact := t.Exact(); !exact {
			try(h[0], h[1])
		}
	}
	return t, nil
}

// halves has, for each two halves that Bisection looks at, cuts by whole switches of which one is as narrow, as the page
// docs/math/topology.md proves: a switch that the halves share is on the one side, the other and neither. Where there is no
// second side it is all others.
func (f *Fabric) halves(all []subtree) (cuts [][2][]int32) {
	for _, order := range f.orders(all) {
		order = slices.DeleteFunc(order, func(s int32) bool { return f.count[s] == 0 })
		n, room := 0, f.sum()/2
		for ; f.count[order[n]] <= room; n++ {
			room -= f.count[order[n]]
		}
		if n > 0 {
			cuts = append(cuts, [2][]int32{order[:n]})
		}
		if room > 0 && n+1 < len(order) {
			if cuts = append(cuts, [2][]int32{order[:n+1]}); n > 0 {
				cuts = append(cuts, [2][]int32{order[:n], order[n+1:]})
			}
		}
	}
	return cuts
}

func (f *Fabric) named(switches []int32) (names []string) {
	for _, s := range switches {
		names = append(names, f.names[s])
	}
	return names
}

// cut is some leaves against the rest: the capacity of the cables around them and the most that has to cross.
type cut struct {
	leaves    []int32
	out, most int64
}

// cuts has each leaf and each subtree, those first that promise to be the narrowest.
func (f *Fabric) cuts(all []subtree) (cuts []cut) {
	total := sum(f.rate)
	out := make([]int64, len(f.names))
	for _, t := range f.trunks {
		out[t.a] += t.rate
		out[t.b] += t.rate
	}
	for _, s := range f.active() {
		if all == nil || f.level[s] > 1 { // no subtree has it alone
			cuts = append(cuts, cut{[]int32{s}, out[s], min(f.rate[s], total-f.rate[s])})
		}
	}
	for _, x := range all {
		leaves := slices.DeleteFunc(slices.Clone(x.switches), func(s int32) bool { return f.count[s] == 0 })
		cuts = append(cuts, cut{leaves, x.out, min(x.rate, total-x.rate)})
	}
	cuts = slices.DeleteFunc(cuts, func(c cut) bool { return c.most == 0 }) // one that has all terminals
	slices.SortStableFunc(cuts, func(a, b cut) int { return compare(a.out, b.most, b.out, a.most) })
	return cuts
}

// spread lets the traffic of each two switches take the shortest ways, splitting at every switch in proportion to what each
// next cable can carry on, and has the largest channel load under the worst traffic, 1 at least, or a proved bound above it.
// If x is the part of the traffic from s to d that a cable has, its load is at most the sum over s of the rate of s times
// the largest x over d, and likewise with s and d changed. It is nil if there is too much to work out.
func (f *Fabric) spread(g *graph, leaves []int32) *big.Rat {
	if len(leaves)*len(g.to) > 2*spreadWork {
		return nil
	}
	end := g.work + spreadWork
	did := func(x *big.Rat) { // the time goes into common divisors, by the square of the digits
		words := int64(len(x.Num().Bits()) + len(x.Denom().Bits()))
		g.work += 1 + words*words/8
	}
	bySource := make([][]*big.Rat, len(leaves)) // the largest part of each arc, over all goals
	for i := range bySource {
		bySource[i] = make([]*big.Rat, len(g.to))
	}
	byGoal := make([]*big.Rat, len(g.to)) // the sum over goals of the largest part over all sources
	raise := func(at []*big.Rat, e int32, x *big.Rat) {
		if at[e] == nil || at[e].Cmp(x) < 0 {
			at[e] = x
		}
	}
	add := func(at []*big.Rat, e int, rate int64, x *big.Rat) {
		if at[e] == nil {
			at[e] = new(big.Rat)
		}
		did(at[e].Add(at[e], new(big.Rat).Mul(x, new(big.Rat).SetInt64(rate))))
	}
	width := make([]int64, len(g.dist))
	for _, d := range leaves {
		g.search(g.exit(d), 1, g.capacity)
		clear(width)
		width[g.exit(d)] = endless
		for _, v := range g.queue[1:] {
			for _, e := range g.arc[g.start[v]:g.start[v+1]] {
				if u := g.to[e]; g.capacity[e] > 0 && g.dist[u] == g.dist[v]-1 {
					width[v] += min(g.capacity[e], width[u])
				}
			}
		}
		largest := make([]*big.Rat, len(g.to))
		for i, s := range leaves {
			if s == d {
				continue
			}
			here := map[int32]*big.Rat{s: big.NewRat(1, 1)}
			for queue := []int32{s}; len(queue) > 0; queue = queue[1:] {
				v := queue[0]
				for _, e := range g.arc[g.start[v]:g.start[v+1]] {
					u := g.to[e]
					if g.capacity[e] == 0 || g.dist[u] != g.dist[v]-1 {
						continue
					}
					x := big.NewRat(min(g.capacity[e], width[u]), width[v])
					if did(x.Mul(x, here[v])); g.work > end {
						return nil
					}
					raise(bySource[i], e, x)
					raise(largest, e, x)
					if here[u] == nil {
						here[u] = new(big.Rat)
						queue = append(queue, u)
					}
					did(here[u].Add(here[u], x))
				}
			}
		}
		for e, x := range largest {
			if x != nil {
				add(byGoal, e, f.rate[d], x)
			}
		}
	}
	worst := big.NewRat(1, 1)
	for e, goals := range byGoal {
		if g.work > end {
			return nil
		}
		if goals == nil {
			continue
		}
		sources := make([]*big.Rat, 1)
		for i, s := range leaves {
			if x := bySource[i][e]; x != nil {
				add(sources, 0, f.rate[s], x)
			}
		}
		if goals.Cmp(sources[0]) > 0 {
			goals = sources[0]
		}
		if load := goals.Quo(goals, new(big.Rat).SetInt64(g.capacity[e])); load.Cmp(worst) > 0 {
			worst = load
		}
	}
	return worst
}
