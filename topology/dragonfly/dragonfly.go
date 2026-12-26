// SPDX-License-Identifier: Apache-2.0

// Package dragonfly reads a fabric as a dragonfly (Kim, Dally, Scott and Abts, ISCA 2008) or a Dragonfly+, names what does not
// fit, works out its figures from the cables as they are, and plans one. Arithmetic is exact. docs/math/dragonfly.md has the
// definitions and the proofs. All figures are capacities: a routing in use can do less, and never better.
package dragonfly

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"sync"

	"github.com/sineferro/flightpath/internal/union"
	"github.com/sineferro/flightpath/topology"
)

// The bounds on what Read takes and lists. Above them the error is topology.ErrSize, but for the list, which is cut.
const (
	MaxGroups  = 1 << 12
	MaxMisfits = 1 << 16
)

// The bounds on work: pairs of switches in groups, steps to find the groups, and fractions worked out for a figure.
const (
	readWork   = 1 << 30
	findWork   = 1 << 28
	spreadWork = 1 << 23
)

// Shape is what most of the fabric is like, also counting cables that are down.
type Shape struct {
	Plus      bool       // whether a group is leaves and spines
	Groups    [][]string // the switches of each
	Found     bool       // whether the cables told the groups, and nobody else
	Terminals int        // p, at a router or leaf
	Routers   int        // a, of a group; with spines its leaves
	Spines    int
	Trunk     int // the cables between two routers of a group, or between a leaf and a spine
	Global    int // h, the cables to other groups at a router or spine of most groups, the most of one if they are unlike
	Least     int // the fewest and the most cables between two groups
	Most      int
	Unfit     int               // how many things do not fit: Repair has how many cables to change
	Misfits   []topology.Misfit // the first MaxMisfits of them
}

// Whole says that the cables, also those that are down, are those of a dragonfly with all cables in place, and those between
// groups spread as evenly as their number allows. It says nothing of terminals but that they are at routers or leaves.
func (s Shape) Whole() bool { return s.Unfit == 0 }

// What does not fit. A group is named by its first switch.
const (
	OtherRouters topology.Why = "other-routers"
	OtherSpines  topology.Why = "other-spines"
	OtherTrunk   topology.Why = "other-trunk-in-group"
	NoPlace      topology.Why = "no-place"
	OtherRate    topology.Why = "other-rate-of-kind"
	OtherGlobal  topology.Why = "other-global"
	NotJoined    topology.Why = "groups-not-joined"
	Uneven       topology.Why = "uneven"
)

// Dragonfly is a fabric with its groups. It does not change.
type Dragonfly struct {
	Shape
	Fabric *topology.Fabric // for the figures of any fabric, by AnyWay

	division
	parts  topology.Parts
	unit   *big.Rat // what the whole numbers below count
	units  map[*big.Rat]int64
	names  []string
	level  []int
	at     []int   // the switch of each terminal
	rate   []int64 // of the terminals that are up, by switch
	total  int64
	up     [][]int  // the terminals that are up, by switch
	trunks []*trunk // by their switches
	rates  [2]int   // that most local and most global cables have
	room   int      // the ports of a group for cables to others, 0 for not told
	worst  func() (topology.Throughput, error)
}

// division is the switches in groups, and what is up in and between these.
type division struct {
	group, in []int     // of each switch, and its place there
	members   [][]int   // by name
	local     [][]joint // the cables inside the group, by switch
	ends      map[[2]int][]joint
	between   [][]int64 // from one group to another, as ends has them by switch
	inject    []int64   // rate, by group
}

// joint is what the cables between a switch and another, or a group, carry. to is a place in the group for local, the switch
// itself for ends.
type joint struct {
	to       int
	capacity int64
}

// trunk is all cables between two switches, a before b.
type trunk struct {
	a, b   int
	shared int // the switches that both are joined to, as find has it
	up     int64
	rates  []int64 // of all cables
}

// Read takes the group of each switch, or nil to find the groups, which it does only if there is exactly one division into
// groups by which the fabric is Whole with no port for a global cable left over, and it can tell so. A Dragonfly+ is one whose
// spines have the level 2 and whose leaves have the level 1; without levels, or with all alike, each switch is a router.
func Read(p topology.Parts, groups map[string]string) (*Dragonfly, error) {
	f, err := topology.New(p)
	if err != nil {
		return nil, err
	}
	p.Terminals, p.Links = slices.Clone(p.Terminals), slices.Clone(p.Links)
	d := &Dragonfly{Fabric: f, parts: p, unit: f.Unit(), units: map[*big.Rat]int64{}}
	d.worst = sync.OnceValues(d.throughput) // it takes long, and other figures need it
	index := map[string]int{}
	for i, s := range slices.SortedFunc(slices.Values(p.Switches), func(a, b topology.Switch) int {
		return cmp.Compare(a.Name, b.Name)
	}) {
		index[s.Name] = i
		d.names, d.level = append(d.names, s.Name), append(d.level, s.Level)
	}
	n := len(d.names)
	if n == 0 {
		return nil, fmt.Errorf("dragonfly: %w: no switch", topology.ErrInput)
	} else if low, high := slices.Min(d.level), slices.Max(d.level); low == 1 && high == 2 {
		d.Plus = true
	} else if low != high {
		return nil, fmt.Errorf("dragonfly: %w: from %d to %d, and not 1 for leaves and 2 for spines", topology.ErrLevels, low,
			high)
	}
	d.rate, d.up = make([]int64, n), make([][]int, n)
	for i, t := range p.Terminals {
		s := index[t.Switch]
		if d.at = append(d.at, s); !t.Down {
			d.rate[s] += d.whole(t.Rate)
			d.total += d.whole(t.Rate)
			d.up[s] = append(d.up[s], i)
		}
	}
	at := make(map[[2]int]*trunk, len(p.Links))
	for _, l := range p.Links {
		a, b := index[l.A], index[l.B]
		key := [2]int{min(a, b), max(a, b)}
		if at[key] == nil {
			at[key] = &trunk{a: key[0], b: key[1]}
		}
		t := at[key]
		if t.rates = append(t.rates, d.whole(l.Rate)); !l.Down {
			t.up += d.whole(l.Rate)
		}
	}
	d.trunks = slices.SortedFunc(maps.Values(at), func(x, y *trunk) int { return cmp.Or(x.a-y.a, x.b-y.b) })
	if groups == nil {
		return d, d.find()
	}
	set, number := make([]int, n), map[string]int{}
	for s, name := range d.names {
		group, known := groups[name]
		if !known {
			return nil, fmt.Errorf("dragonfly: the group of switch %q: %w", name, topology.ErrNotTold)
		}
		if number[group] == 0 {
			number[group] = len(number) + 1
		}
		set[s] = number[group]
	}
	if len(groups) != n {
		return nil, fmt.Errorf("dragonfly: %w: a switch that is told a group", topology.ErrUnknown)
	}
	return d, d.take(set)
}

func (d *Dragonfly) spine(s int) bool { return d.Plus && d.level[s] == 2 }

// whole is a rate in units.
func (d *Dragonfly) whole(r *big.Rat) int64 {
	if _, known := d.units[r]; !known {
		d.units[r] = new(big.Rat).Quo(r, d.unit).Num().Int64()
	}
	return d.units[r]
}

// find looks for the only division by which the fabric is Whole with no port for a global cable left over. With spines that is
// what hangs together without the cables between them. Without, two routers of a group share its others as neighbours, and two
// that a global cable joins share fewer if a is large enough: so for each number of shared neighbours, what hangs together by
// cables with as many or more is tried.
func (d *Dragonfly) find() error {
	n, values := len(d.names), map[int]bool{0: true}
	if d.Plus {
		for _, t := range d.trunks {
			t.shared = 3 - d.level[t.a] - d.level[t.b] // below 0 between spines
		}
	} else if err := d.share(values); err != nil {
		return err
	}
	for _, least := range slices.Sorted(maps.Keys(values)) {
		set := d.joined(func(t *trunk) bool { return t.shared >= least })
		groups, inside := 0, 0
		for s, first := range set {
			if s == first {
				groups++
			}
		}
		for _, t := range d.trunks {
			if set[t.a] == set[t.b] {
				inside++
			}
		}
		if size := n / groups; !d.Plus && (size < 2 || inside != n*(size-1)/2) {
			continue
		}
		if err := d.take(set); errors.Is(err, topology.ErrSize) {
			return err
		} else if err == nil && d.Whole() && d.full() && d.only() {
			d.Found = true
			return nil
		}
	}
	return fmt.Errorf("dragonfly: the groups, of which the cables do not show just one division: %w", topology.ErrNotTold)
}

// share counts the neighbours that the ends of each trunk share, and has the numbers that occur.
func (d *Dragonfly) share(values map[int]bool) error {
	next, mark, work := make([][]int, len(d.names)), make([]int, len(d.names)), 0
	for _, t := range d.trunks {
		next[t.a], next[t.b] = append(next[t.a], t.b), append(next[t.b], t.a)
	}
	for _, near := range next {
		work += len(near) * len(near)
	}
	for i, t := range d.trunks {
		if work > findWork {
			break
		}
		if i == 0 || d.trunks[i-1].a != t.a {
			for _, v := range next[t.a] {
				mark[v] = t.a + 1
			}
		}
		for _, v := range next[t.b] {
			if mark[v] == t.a+1 {
				t.shared++
			}
		}
		values[t.shared] = true
	}
	if work+len(values)*(len(d.trunks)+len(next)) > findWork {
		return fmt.Errorf("dragonfly: finding the groups: %w: tell them", topology.ErrSize)
	}
	return nil
}

// full says of a fabric that is Whole that no port for a global cable stays over: each two groups have as many, and so has each
// router.
func (s Shape) full() bool {
	return s.Least == s.Most && cmp.Or(s.Spines, s.Routers)*s.Global == s.Least*(len(s.Groups)-1)
}

// only says of a fabric that is Whole and full that its numbers leave no room for a second such division. A group
// of that would have k routers, of which there are no more than h and the root of the cables between two groups.
func (s Shape) only() bool {
	n, cables := len(s.Groups)*s.Routers, (s.Routers-1)*s.Trunk+s.Global
	for k := 2; !s.Plus && 2*k <= n && (k <= s.Global || (k-s.Global)*(k-s.Global) <= s.Most); k++ {
		for trunk := 1; n%k == 0 && trunk*(k-1) < cables; trunk++ {
			if k*(cables-trunk*(k-1))%(n/k-1) == 0 {
				return false
			}
		}
	}
	return true
}

// joined has for each switch the first one that it hangs together with over some of the trunks.
func (d *Dragonfly) joined(which func(t *trunk) bool) []int {
	set := union.New[int](len(d.names))
	for _, t := range d.trunks {
		if which(t) {
			set.Join(t.a, t.b)
		}
	}
	for s := range set {
		set[s] = set.Find(s)
	}
	return set
}

// take has the switches with the same number in one group.
func (d *Dragonfly) take(set []int) (err error) {
	if d.division, err = d.divide(set); err != nil {
		return err
	}
	d.Shape = Shape{Plus: d.Plus}
	for _, m := range d.members {
		var names []string
		for _, s := range m {
			names = append(names, d.names[s])
		}
		d.Groups = append(d.Groups, names)
	}
	return d.shape()
}

func (d *Dragonfly) divide(set []int) (v division, err error) {
	v.group, v.in = make([]int, len(set)), make([]int, len(set))
	at := map[int]int{}
	for s, root := range set {
		g, known := at[root]
		if !known {
			g = len(v.members)
			at[root], v.members = g, append(v.members, nil)
		}
		v.group[s], v.in[s] = g, len(v.members[g])
		v.members[g] = append(v.members[g], s)
	}
	n := len(v.members)
	if n > MaxGroups {
		return v, fmt.Errorf("dragonfly: %w: %d groups, and %d at most", topology.ErrSize, n, MaxGroups)
	}
	v.local, v.ends, v.between, v.inject = make([][]joint, len(set)), map[[2]int][]joint{}, grid[int64](n), make([]int64, n)
	for s, rate := range d.rate {
		v.inject[v.group[s]] += rate
	}
	place := map[[2]int]int{} // of a switch in ends, by the group that it is cabled to
	add := func(s, to int, capacity int64) {
		key := [2]int{v.group[s], to}
		v.between[key[0]][to] += capacity
		i, known := place[[2]int{s, to}]
		if !known {
			i = len(v.ends[key])
			place[[2]int{s, to}], v.ends[key] = i, append(v.ends[key], joint{to: s})
		}
		v.ends[key][i].capacity += capacity
	}
	for _, t := range d.trunks {
		if t.up == 0 {
			continue
		}
		if a, b := v.group[t.a], v.group[t.b]; a != b {
			add(t.a, b, t.up)
			add(t.b, a, t.up)
		} else {
			v.local[t.a] = append(v.local[t.a], joint{v.in[t.b], t.up})
			v.local[t.b] = append(v.local[t.b], joint{v.in[t.a], t.up})
		}
	}
	return v, nil
}

func grid[T any](n int) [][]T {
	rows := make([][]T, n)
	for i := range rows {
		rows[i] = make([]T, n)
	}
	return rows
}

func (d *Dragonfly) misfit(s int, to string, why topology.Why, have, want int) {
	if d.Unfit++; d.Unfit <= MaxMisfits {
		d.Misfits = append(d.Misfits, topology.Misfit{Switch: d.names[s], To: to, Why: why, Have: have, Want: want})
	}
}

// carriers is how many switches of a group have its cables to others.
func (d *Dragonfly) carriers() int {
	if d.Plus {
		return max(1, d.Spines)
	}
	return max(1, d.Routers)
}

// usual is what most have.
func usual(have []int) int {
	times := map[int]int{}
	for _, n := range have {
		times[n]++
	}
	return topology.Most(times)
}

// The kinds of cables.
const (
	local = iota
	global
	neither
)

func (d *Dragonfly) kind(t *trunk) int {
	switch a, b := d.spine(t.a), d.spine(t.b); {
	case d.group[t.a] == d.group[t.b] && (!d.Plus || a != b):
		return local
	case d.group[t.a] != d.group[t.b] && a == d.Plus && b == d.Plus:
		return global
	}
	return neither
}

// shape finds what is usual, and names what is not, first what has no place at all.
func (d *Dragonfly) shape() error {
	n, work := len(d.members), 0
	for _, m := range d.members {
		work += len(m) * len(m)
	}
	if work > readWork {
		return fmt.Errorf("dragonfly: groups of so many switches: %w", topology.ErrSize)
	}
	if n < 2 {
		return fmt.Errorf("dragonfly: %w: one group", topology.ErrInput)
	}
	routers, spines := make([]int, n), make([]int, n)
	between := wide{grid[int](n), make([]int, len(d.names))}
	after, row := make([][]*trunk, len(d.names)), make([]int, len(d.names))
	rates := [2]map[int]int{{}, {}}
	var perRouter, perTrunk, perPair []int
	terminals := make([]int, len(d.names))
	for i, s := range d.at {
		if terminals[s]++; d.spine(s) {
			d.misfit(s, d.parts.Terminals[i].Name, topology.AboveLeaves, 2, 1)
		}
	}
	for _, t := range d.trunks {
		kind := d.kind(t)
		switch kind {
		case local:
			perTrunk = append(perTrunk, len(t.rates))
			after[t.a] = append(after[t.a], t)
		case global:
			between.add(d, [2]int{t.a, t.b}, len(t.rates))
		default:
			d.misfit(t.a, d.names[t.b], NoPlace, len(t.rates), 0)
			continue
		}
		for _, rate := range t.rates {
			rates[kind][int(rate)]++
		}
	}
	for s, g := range d.group {
		if d.spine(s) {
			spines[g]++
		} else {
			routers[g]++
			perRouter = append(perRouter, terminals[s])
		}
	}
	d.Terminals, d.Routers, d.Spines = usual(perRouter), usual(routers), usual(spines)
	d.Trunk = usual(perTrunk)
	for i, row := range between.between {
		perPair = append(perPair, row[:i]...)
	}
	d.Least, d.Most = slices.Min(perPair), slices.Max(perPair)
	d.room = d.told()
	even := d.even(between)
	d.Global = even.global
	d.rates = [2]int{topology.Most(rates[local]), topology.Most(rates[global])}
	for _, t := range d.trunks {
		other, kind := 0, d.kind(t)
		for _, rate := range t.rates {
			if kind != neither && int(rate) != d.rates[kind] {
				other++
			}
		}
		if other > 0 {
			d.misfit(t.a, d.names[t.b], OtherRate, other, 0)
		}
	}
	var pairs []topology.Misfit
	d.unlike(between, even, func(s, want int) { d.misfit(s, "", OtherGlobal, between.held[s], want) }, func(i, j, want int) {
		why, have := Uneven, between.between[i][j]
		if have == 0 {
			why = NotJoined
		}
		pairs = append(pairs, topology.Misfit{Switch: d.names[d.members[j][0]], To: d.names[d.members[i][0]], Why: why,
			Have: have, Want: want})
	})
	for i, m := range d.members {
		if routers[i] != d.Routers {
			d.misfit(m[0], "", OtherRouters, routers[i], d.Routers)
		}
		if spines[i] != d.Spines {
			d.misfit(m[0], "", OtherSpines, spines[i], d.Spines)
		}
		for k, a := range m {
			for _, t := range after[a] {
				row[t.b] = len(t.rates)
			}
			for _, b := range m[k+1:] {
				if (row[b] == 0 || row[b] != d.Trunk) && (!d.Plus || d.level[a] != d.level[b]) {
					d.misfit(a, d.names[b], OtherTrunk, row[b], d.Trunk)
				}
				row[b] = 0
			}
		}
	}
	d.Unfit += len(pairs)
	d.Misfits = append(d.Misfits, pairs[:min(len(pairs), max(0, MaxMisfits-len(d.Misfits)))]...)
	return nil
}
