// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"math"
	"math/big"
	"slices"
)

// The figures by other methods than the package's, straight from the parts: cuts by going through all sets of switches,
// ways by following cables, and the worst traffic by going through all of it, each by a linear program.

type naive struct {
	p         Parts
	links     []naiveLink // those that are up
	terminals []naiveTerminal
}

// naiveLink and naiveTerminal have their rates in twelfths.
type naiveLink struct {
	a, b int
	rate int64
}

type naiveTerminal struct {
	name string
	at   int
	rate int64
}

func twelfths(r *big.Rat) int64 {
	x := new(big.Rat).Mul(r, big.NewRat(12, 1))
	if !x.IsInt() {
		panic(r)
	}
	return x.Num().Int64()
}

func newNaive(p Parts) *naive {
	n, at := &naive{p: p}, map[string]int{}
	for i, s := range p.Switches {
		at[s.Name] = i
	}
	for _, l := range p.Links {
		if !l.Down {
			n.links = append(n.links, naiveLink{at[l.A], at[l.B], twelfths(l.Rate)})
		}
	}
	for _, t := range p.Terminals {
		if !t.Down {
			n.terminals = append(n.terminals, naiveTerminal{t.Name, at[t.Switch], twelfths(t.Rate)})
		}
	}
	return n
}

func (n *naive) level(s int) int { return n.p.Switches[s].Level }

// states goes through all ways to give each switch one of k states.
func states(switches, k int, each func([]int)) {
	state := make([]int, switches)
	for {
		each(state)
		i := 0
		for ; i < switches; i++ {
			if state[i]++; state[i] < k {
				break
			}
			state[i] = 0
		}
		if i == switches {
			return
		}
	}
}

// cutTable is, for each state of the switches, what the cables between them cost. State 0 is outside, 1 inside, and for up
// and then down 2 is a switch that only traffic on its way down has reached.
type cutTable struct {
	state [][]int8
	cost  []int64
}

func (n *naive) cuts(w Ways) (t cutTable) {
	k := 2
	if w == UpDown {
		k = 3
	}
	states(len(n.p.Switches), k, func(state []int) {
		cost, row := int64(0), make([]int8, len(state))
		for i, s := range state {
			row[i] = int8(s)
		}
		for _, l := range n.links {
			a, b := l.a, l.b
			if w == AnyWay {
				if state[a] != state[b] {
					cost += l.rate
				}
				continue
			}
			if n.level(a) > n.level(b) {
				a, b = b, a
			}
			if state[a] == 1 && state[b] != 1 {
				cost += l.rate
			}
			if state[b] != 0 && state[a] == 0 {
				cost += l.rate
			}
		}
		t.state, t.cost = append(t.state, row), append(t.cost, cost)
	})
	return t
}

// flow is the least cut between the terminals of side 1 and those of side 2.
func (n *naive) flow(t cutTable, side []int) *big.Rat { return big.NewRat(n.least(t, side), 12) }

func (n *naive) least(t cutTable, side []int) int64 {
	least := int64(math.MaxInt64)
	for i, state := range t.state {
		cost := t.cost[i]
		for j, x := range n.terminals {
			if s := state[x.at]; side[j] == 1 && s != 1 || side[j] == 2 && s != 0 {
				cost += x.rate
			}
		}
		least = min(least, cost)
	}
	return least
}

func (n *naive) halves(each func(side []int)) {
	states(len(n.terminals), 2, func(state []int) {
		inside := 0
		side := make([]int, len(state))
		for i, s := range state {
			inside += s
			side[i] = 2 - s
		}
		if inside == len(state)/2 {
			each(side)
		}
	})
}

func (n *naive) bisection(w Ways) *big.Rat {
	t, least := n.cuts(w), int64(math.MaxInt64)
	n.halves(func(side []int) { least = min(least, n.least(t, side)) })
	return big.NewRat(least, 12)
}

// bisectionOfAll takes the definition by its words: the whole and the terminals each in two parts, of which the first has as
// many as the second or one more.
func (n *naive) bisectionOfAll() *big.Rat {
	t, least := n.cuts(AnyWay), int64(math.MaxInt64)
	states(len(n.terminals), 2, func(first []int) {
		for i, state := range t.state {
			terminals, all := 0, 0
			for _, x := range first {
				terminals += x
			}
			for _, x := range state {
				all += int(x)
			}
			all += terminals
			if d := 2*terminals - len(first); d < 0 || d > 1 {
				continue
			}
			if d := 2*all - len(first) - len(state); d < 0 || d > 1 {
				continue
			}
			cost := t.cost[i]
			for j, x := range n.terminals {
				if int(state[x.at]) != first[j] {
					cost += x.rate
				}
			}
			least = min(least, 2*cost)
		}
	})
	return big.NewRat(least, 12)
}

// ways has every way from one switch to another that passes no switch twice, as the directed cables 2*link or 2*link+1.
func (n *naive) ways(w Ways, from, to int) (ways [][]int) {
	var walk func(at int, down bool, seen []int, way []int)
	walk = func(at int, down bool, seen, way []int) {
		if at == to {
			ways = append(ways, slices.Clone(way))
			return
		}
		for i, l := range n.links {
			for back, ends := range [][2]int{{l.a, l.b}, {l.b, l.a}} {
				if ends[0] != at || slices.Contains(seen, ends[1]) {
					continue
				}
				falls := n.level(ends[1]) < n.level(at)
				if w == UpDown && down && !falls {
					continue
				}
				walk(ends[1], falls, append(slices.Clone(seen), ends[1]), append(slices.Clone(way), 2*i+back))
			}
		}
	}
	walk(from, false, []int{from}, nil)
	return ways
}

const maxPatterns, maxWays = 100, 60

// worst is the worst-case throughput. The part of a pattern that can be carried is least at a corner of the patterns, and
// those are whole numbers if the rates are. Rates have to be whole here. It is nil if there are too many patterns or ways.
func (n *naive) worst(w Ways) *big.Rat {
	var leaves []int
	rate := map[int]int{}
	for _, t := range n.terminals {
		if rate[t.at] == 0 {
			leaves = append(leaves, t.at)
		}
		rate[t.at] += int(t.rate / 12)
	}
	type pair struct{ s, d int }
	var pairs []pair
	ways := map[pair][][]int{}
	for _, s := range leaves {
		for _, d := range leaves {
			if s != d {
				pairs = append(pairs, pair{s, d})
				ways[pair{s, d}] = n.ways(w, s, d)
			}
		}
	}
	total := 0
	for _, w := range ways {
		total += len(w)
	}
	if total > maxWays {
		return nil
	}
	worst, patterns := big.NewRat(1, 1), 0
	demand := map[pair]int{}
	out, in := map[int]int{}, map[int]int{}
	var fill func(i int)
	fill = func(i int) {
		if patterns > maxPatterns {
			return
		}
		if i < len(pairs) {
			p := pairs[i]
			for x := min(rate[p.s]-out[p.s], rate[p.d]-in[p.d]); x >= 0; x-- {
				demand[p], out[p.s], in[p.d] = x, out[p.s]+x, in[p.d]+x
				fill(i + 1)
				out[p.s], in[p.d] = out[p.s]-x, in[p.d]-x
			}
			return
		}
		for _, p := range pairs {
			if out[p.s] < rate[p.s] && in[p.d] < rate[p.d] {
				return // more could be sent
			}
		}
		patterns++
		var lp [][]*big.Rat // a row for each pair and each directed cable: t, the ways, the bound
		width := 2
		for _, p := range pairs {
			if demand[p] > 0 {
				width += len(ways[p])
			}
		}
		row := func() []*big.Rat {
			r := make([]*big.Rat, width)
			for i := range r {
				r[i] = new(big.Rat)
			}
			return r
		}
		cables := make([][]*big.Rat, 2*len(n.links))
		for i := range cables {
			cables[i] = row()
			cables[i][width-1].SetFrac64(n.links[i/2].rate, 12)
		}
		column := 1
		for _, p := range pairs {
			if demand[p] == 0 {
				continue
			}
			r := row()
			r[0].SetInt64(int64(demand[p]))
			for _, way := range ways[p] {
				r[column].SetInt64(-1)
				for _, c := range way {
					cables[c][column].SetInt64(1)
				}
				column++
			}
			lp = append(lp, r)
		}
		if len(lp) == 0 {
			return // nothing to send
		}
		if t := simplex(append(lp, cables...)); t != nil && t.Cmp(worst) < 0 {
			worst = t
		}
	}
	fill(0)
	if patterns > maxPatterns {
		return nil
	}
	return worst
}

// simplex is the largest first variable with every row's sum at most its last entry, by Bland's rule; nil for no bound.
func simplex(rows [][]*big.Rat) *big.Rat {
	columns := len(rows[0]) - 1
	basis := make([]int, len(rows))
	for i := range rows { // a slack for each row
		slack := make([]*big.Rat, len(rows))
		for j := range slack {
			slack[j] = new(big.Rat)
		}
		slack[i].SetInt64(1)
		rows[i] = append(append(slices.Clone(rows[i][:columns]), slack...), rows[i][columns])
		basis[i] = columns + i
	}
	width := columns + len(basis)
	goal := make([]*big.Rat, width+1)
	for i := range goal {
		goal[i] = new(big.Rat)
	}
	goal[0].SetInt64(-1)
	for {
		enter := slices.IndexFunc(goal[:width], func(x *big.Rat) bool { return x.Sign() < 0 })
		if enter < 0 {
			return goal[width]
		}
		leave, least := -1, new(big.Rat)
		for i, r := range rows {
			if r[enter].Sign() <= 0 {
				continue
			}
			x := new(big.Rat).Quo(r[width], r[enter])
			if c := x.Cmp(least); leave < 0 || c < 0 || c == 0 && basis[i] < basis[leave] {
				leave, least = i, x
			}
		}
		if leave < 0 {
			return nil
		}
		by := new(big.Rat).Set(rows[leave][enter])
		for _, x := range rows[leave] {
			x.Quo(x, by)
		}
		basis[leave] = enter
		for _, r := range append(slices.Clone(rows), goal) {
			if &r[0] == &rows[leave][0] || r[enter].Sign() == 0 {
				continue
			}
			by := new(big.Rat).Set(r[enter])
			for j, x := range r {
				x.Sub(x, new(big.Rat).Mul(by, rows[leave][j]))
			}
		}
	}
}
