// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/internal/union"
)

// countWork bounds the table of the exact bisection, in words.
const countWork = 1 << 26

// Bisection is the bisection bandwidth in one direction: the least that half of the terminals that are up, by number and
// rounded down, can send to the others at once, over all such halves. The switches fall to the side where they cost least.
func (f *Fabric) Bisection(w Ways) (Bracket, error) {
	if f.sum() < 2 {
		return Bracket{}, fmt.Errorf("topology: the bisection bandwidth: %w", ErrNoTerminals)
	}
	g, err := f.graph(w)
	if err != nil {
		return Bracket{}, err
	}
	if t := f.twoTiers(w); t != nil {
		if b, ok := t.bisection(); ok {
			return Bracket{f.rat(b), f.rat(b), ByCounting, ByCounting}, nil
		}
	}
	rates := f.slowest()
	least := sum(rates[:len(rates)/2])
	b := Bracket{nil, f.rat(least), TooLarge, ByRate}
	t, all, err := f.carried(g)
	low := int64(-1)
	switch {
	case errors.Is(err, ErrCutOff):
		low, b.LowBy = 0, ByCutOff
	case err == nil && t.Low != nil:
		low, b.LowBy = rounded(t.Low, least), ByThroughput
	}
	high := least
	for _, order := range f.orders(all) {
		if low == high {
			break
		}
		a, rest := f.half(order)
		if x := g.flow(a, rest); x < high {
			high, b.HighBy = x, ByHalf
		}
	}
	b.High = f.rat(high)
	if low >= 0 {
		b.Low = f.rat(low)
	}
	return b, nil
}

// slowest has the rates of all terminals that are up, the slowest first.
func (f *Fabric) slowest() []int64 {
	return slices.Sorted(slices.Values(slices.Concat(f.ratesAt()...)))
}

// rounded is a part of some units. Every capacity is a whole number of these, and so is a flow: it can be rounded up.
func rounded(part *big.Rat, units int64) int64 {
	x := new(big.Rat).Mul(part, new(big.Rat).SetInt64(units))
	up := new(big.Int).Add(x.Num(), x.Denom())
	return up.Sub(up, big.NewInt(1)).Div(up, x.Denom()).Int64()
}

// BisectionOfAll is the bisection bandwidth of Dally and Towles (Principles and Practices of Interconnection Networks,
// 3.1.3): the least capacity, in both directions, of the cables between two halves of the whole network that have half of
// the terminals each too. It is twice that of Bisection or more, as there the switches need not be halved.
func (f *Fabric) BisectionOfAll() (Bracket, error) {
	if f.sum() < 2 {
		return Bracket{}, fmt.Errorf("topology: the bisection bandwidth: %w", ErrNoTerminals)
	}
	if t := f.twoTiers(AnyWay); t != nil {
		if b, ok := t.bisectionOfAll(); ok {
			return Bracket{f.rat(b), f.rat(b), ByCounting, ByCounting}, nil
		}
	}
	b, err := f.Bisection(AnyWay)
	if err != nil {
		return b, err
	}
	var all []subtree
	if f.levelled() == nil {
		all = f.forest().all
	}
	high := int64(endless)
	for _, order := range f.orders(all) {
		high = min(high, f.halved(order))
	}
	b.High, b.HighBy = f.rat(2*high), ByHalf
	if b.Low != nil {
		b.Low.Add(b.Low, b.Low)
		if b.LowBy == ByThroughput {
			b.LowBy = ByBoth
		}
	}
	return b, nil
}

func (f *Fabric) sum() int64 { return sum(f.count) }

// orders has all switches in some orders in which the first half may be a narrow cut: by the way from one to the next, and
// for each level by whole subtrees, the larger first, as many as half of the terminals have room for, and what is above.
func (f *Fabric) orders(all []subtree) (orders [][]int32) {
	g, _ := f.graph(AnyWay) // which fails only without levels, for the other ways
	seen := make([]bool, len(f.names))
	var near []int32
	for _, s := range append(f.active(), union.New[int32](len(f.names))...) {
		if seen[s] {
			continue
		}
		g.search(s, 0, g.capacity)
		for _, v := range g.queue {
			if v < g.switches && !seen[v] {
				seen[v] = true
				near = append(near, v)
			}
		}
	}
	orders = append(orders, near)
	for level := 1; len(all) > 0 && level <= all[len(all)-1].level; level++ {
		var here []subtree
		for _, x := range all {
			if x.level == level {
				here = append(here, x)
			}
		}
		slices.SortStableFunc(here, func(a, b subtree) int { return cmp.Compare(b.count, a.count) })
		rank, room := slices.Repeat([]int{len(here)}, len(seen)), f.sum()/2
		for i, x := range here {
			if x.count <= room {
				room -= x.count
			} else {
				i += len(here) + 1
			}
			for _, s := range x.switches {
				rank[s] = i
			}
		}
		order := union.New[int32](len(seen))
		slices.SortStableFunc(order, func(a, b int32) int { return cmp.Compare(rank[a], rank[b]) })
		orders = append(orders, order)
	}
	return orders
}

// half takes half of the terminals from the switches in their order, and of the last one the slowest.
func (f *Fabric) half(order []int32) (a, rest []int64) {
	a, rest = make([]int64, len(f.names)), slices.Clone(f.rate)
	at := f.ratesAt()
	room := f.sum() / 2
	for _, s := range order {
		n := min(room, f.count[s])
		a[s] = sum(at[s][:n])
		rest[s] -= a[s]
		room -= n
	}
	return a, rest
}

// ratesAt has the rates of the terminals that are up at each switch, the slowest first.
func (f *Fabric) ratesAt() [][]int64 {
	at := make([][]int64, len(f.names))
	for _, t := range f.terminals {
		if !t.down {
			at[t.at] = append(at[t.at], t.rate)
		}
	}
	for _, rates := range at {
		slices.Sort(rates)
	}
	return at
}

// halved is the capacity, one way, between the first half of the switches with half of the terminals and all else. Where both
// numbers are odd, the side with fewer switches has more terminals: neither side of the whole may be larger by more than 1.
func (f *Fabric) halved(order []int32) (capacity int64) {
	in := make([]bool, len(f.names))
	for _, s := range order[:(len(order)+1)/2] {
		in[s] = true
	}
	for _, t := range f.trunks {
		if in[t.a] != in[t.b] {
			capacity += t.rate
		}
	}
	var side [2][]int64
	for s, rates := range f.ratesAt() {
		i := 1
		if in[s] {
			i = 0
		}
		side[i] = append(side[i], rates...)
	}
	// The terminals too many on one side go to the other, away from their switch, the slowest first.
	over, move := side[0], len(side[0])-int(f.sum()/2)
	if move < 0 {
		over, move = side[1], -move
	}
	slices.Sort(over)
	return capacity + sum(over[:move])
}

// twoTiers is a fabric in which every spine has the same capacity to all leaves, whatever number of terminals of one rate
// each leaf has.
type twoTiers struct {
	counts []int64 // of terminals, by leaf
	spines []int64 // the capacity of each to any one leaf
	up     int64   // their sum
	rate   int64   // of a terminal
}

// twoTiers is nil if the cables or the terminals are not so. Up and then down no way leads over a leaf without terminals, so
// its cables do not matter there. By any way they do.
func (f *Fabric) twoTiers(w Ways) *twoTiers {
	if f.levelled() != nil {
		return nil
	}
	rates := slices.Concat(f.ratesAt()...)
	t := &twoTiers{rate: slices.Max(rates)}
	if slices.Min(rates) != t.rate {
		return nil
	}
	leaf := func(s int32) bool { return f.level[s] == 1 && (w == AnyWay || f.count[s] > 0) }
	for s := range int32(len(f.names)) { // #nosec G115 -- MaxSwitches
		if leaf(s) {
			t.counts = append(t.counts, f.count[s])
		} else if f.count[s] > 0 {
			return nil
		}
	}
	joined, each := make([]int, len(f.names)), make([]int64, len(f.names))
	for _, l := range f.trunks {
		if f.level[l.a] != 1 {
			return nil
		}
		if !leaf(l.a) {
			continue
		}
		if joined[l.b]++; joined[l.b] > 1 && each[l.b] != l.rate {
			return nil
		}
		each[l.b] = l.rate
	}
	for s, level := range f.level {
		if joined[s] > 0 && joined[s] != len(t.counts) {
			return nil
		}
		if level > 1 {
			t.spines = append(t.spines, each[s])
		}
	}
	t.up = sum(t.spines)
	slices.Sort(t.spines)
	return t
}

// sides yields each number of leaves that one side may have and the least number of terminals that then have to be parted from
// their switch, or false if the table would be too large.
func (t *twoTiers) sides(each func(leaves, parted int64)) bool {
	n, total := len(t.counts), sum(t.counts)
	if int64(n)*int64(n)*(total/64+1) > countWork {
		return false
	}
	can := make([]*big.Int, n+1) // bit m of can[k] says that some k leaves have m terminals
	for k := range can {
		can[k] = new(big.Int)
	}
	can[0].SetInt64(1)
	for i, c := range t.counts {
		for k := i; k >= 0; k-- {
			can[k+1].Or(can[k+1], new(big.Int).Lsh(can[k], uint(c))) // #nosec G115 -- a count
		}
	}
	for k, bits := range can {
		parted := total
		for m := range total + 1 {
			if bits.Bit(int(m)) == 1 {
				parted = min(parted, max(m-total/2, total/2-m))
			}
		}
		each(int64(k), parted)
	}
	return true
}

func (t *twoTiers) bisection() (least int64, ok bool) {
	least, n := int64(endless), int64(len(t.counts))
	ok = t.sides(func(leaves, parted int64) {
		least = min(least, min(leaves, n-leaves)*t.up+parted*t.rate)
	})
	return least, ok
}

// bisectionOfAll gives the side with half of the terminals, rounded down, half of the switches, rounded up: see halved.
func (t *twoTiers) bisectionOfAll() (least int64, ok bool) {
	least, n := int64(endless), int64(len(t.counts))
	ok = t.sides(func(leaves, parted int64) {
		spines := (n+int64(len(t.spines))+1)/2 - leaves
		if spines < 0 || spines > int64(len(t.spines)) {
			return
		}
		// A spine among them pays for the leaves that are not, and any other for those that are.
		here := t.spines[:spines]
		if 2*leaves > n {
			here = t.spines[int64(len(t.spines))-spines:]
		}
		least = min(least, leaves*t.up+(n-2*leaves)*sum(here)+parted*t.rate)
	})
	return 2 * least, ok
}
