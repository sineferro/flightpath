// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"fmt"
	"maps"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// follow sends traffic from switch to switch, one pair at a time, over all that is up, and adds up what each direction of a
// trunk has. It is the rule of the bounds from below by its words.
type follow struct {
	told     map[string]string
	capacity map[[2]string]*big.Rat
	load     map[[2]string]*big.Rat
	rate     map[string]*big.Rat
	failed   bool
}

func newFollow(x parts) *follow {
	f := &follow{x.told, map[[2]string]*big.Rat{}, map[[2]string]*big.Rat{}, map[string]*big.Rat{}, false}
	for _, l := range x.p.Links {
		for _, key := range [][2]string{{l.A, l.B}, {l.B, l.A}} {
			if !l.Down {
				raise(f.capacity, key, l.Rate)
			}
		}
	}
	for _, t := range x.p.Terminals {
		if !t.Down {
			raise(f.rate, t.Switch, t.Rate)
		}
	}
	return f
}

func raise[K comparable](to map[K]*big.Rat, key K, by *big.Rat) {
	if to[key] == nil {
		to[key] = new(big.Rat)
	}
	to[key].Add(to[key], by)
}

func added(of map[[2]string]*big.Rat) *big.Rat {
	all := new(big.Rat)
	for _, x := range of {
		all.Add(all, x)
	}
	return all
}

// between has the trunks from one group to another.
func (f *follow) between(a, b string) map[[2]string]*big.Rat {
	out := map[[2]string]*big.Rat{}
	for key, c := range f.capacity {
		if f.told[key[0]] == a && f.told[key[1]] == b {
			out[key] = c
		}
	}
	return out
}

// inside takes the ways with the fewest cables inside a group. What each switch can carry on is found from the goal back.
func (f *follow) inside(from, to string, x *big.Rat) {
	if from == to || x.Sign() == 0 {
		return
	}
	near := map[string]*big.Rat{to: nil} // what each switch can carry on, none for without limit
	for last := near; near[from] == nil; {
		if len(last) == 0 {
			f.failed = true
			return
		}
		found := map[string]*big.Rat{}
		for key, c := range f.capacity {
			on, is := last[key[1]]
			if _, seen := near[key[0]]; seen || !is || f.told[key[0]] != f.told[to] {
				continue
			}
			if on == nil || c.Cmp(on) < 0 {
				on = c
			}
			raise(found, key[0], on)
		}
		maps.Copy(near, found)
		last = found
		if on := found[from]; on != nil {
			break
		}
	}
	steps := map[string]*big.Rat{}
	for key, c := range f.capacity {
		if on, is := near[key[1]]; key[0] == from && is && f.told[key[1]] == f.told[to] && f.away(key[1],
			to) == f.away(from, to)-1 {
			if on == nil || c.Cmp(on) < 0 {
				on = c
			}
			steps[key[1]] = on
		}
	}
	for next, by := range steps {
		part := new(big.Rat).Quo(mul(x, by), near[from])
		raise(f.load, [2]string{from, next}, part)
		f.inside(next, to, part)
	}
}

func (f *follow) away(from, to string) int {
	reached := map[string]bool{to: true}
	for n := 0; ; n++ {
		if reached[from] {
			return n
		}
		before := maps.Clone(reached)
		for key := range f.capacity {
			if before[key[1]] && f.told[key[0]] == f.told[to] {
				reached[key[0]] = true
			}
		}
	}
}

// send takes x from a switch to another by at most one global cable, or two where there is no other way.
func (f *follow) send(from, to string, x *big.Rat) {
	a, b := f.told[from], f.told[to]
	if a == b {
		f.inside(from, to, x)
		return
	}
	hop := func(from string, group string, x *big.Rat, then func(at string, x *big.Rat)) {
		all := f.between(f.told[from], group)
		for key, c := range all {
			part := new(big.Rat).Quo(mul(x, c), added(all))
			f.inside(from, key[0], part)
			raise(f.load, key, part)
			then(key[1], part)
		}
	}
	last := func(at string, x *big.Rat) { f.inside(at, to, x) }
	if len(f.between(a, b)) > 0 {
		hop(from, b, x, last)
		return
	}
	thirds, all := map[string]*big.Rat{}, new(big.Rat)
	for _, m := range f.told {
		in, out := added(f.between(a, m)), added(f.between(m, b))
		if in.Cmp(out) > 0 {
			in = out
		}
		if thirds[m] == nil && in.Sign() > 0 {
			thirds[m] = in
			all.Add(all, in)
		}
	}
	f.failed = f.failed || len(thirds) == 0
	for m, by := range thirds {
		hop(from, m, new(big.Rat).Quo(mul(x, by), all), func(at string, x *big.Rat) { hop(at, b, x, last) })
	}
}

func (f *follow) worst() *big.Rat {
	worst := new(big.Rat)
	for key, x := range f.load {
		if l := new(big.Rat).Quo(x, f.capacity[key]); l.Cmp(worst) > 0 {
			worst = l
		}
	}
	return worst
}

// The bounds from below are those of the rule, followed for each pair of switches by itself, on cables of all kinds and damage.
func TestBoundsFollowTheirRule(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(13, 2))
	rates := []*big.Rat{one, q("2"), q("1/2")}
	detours, failed := 0, 0
	for i := range 100 {
		x := []parts{of(classic(1, 3, 1, 4)), of(classic(1, 4, 2, 5)), of(plus(1, 3, 2, 2, 5)), of(plus(2, 2, 3, 1, 4))}[i%4]
		like := i%8 < 4
		for i := range x.p.Links {
			x.p.Links[i].Down = r.IntN(9) == 0
			x.p.Links[i].Rate = rates[r.IntN(3)]
			if like { // inside the groups, so that these differ by their terminals and by what passes
				x.p.Links[i].Down = x.told[x.p.Links[i].A] != x.told[x.p.Links[i].B] && r.IntN(4) == 0
				x.p.Links[i].Rate = one
			}
		}
		for i := range x.p.Terminals {
			x.p.Terminals[i].Rate = rates[r.IntN(3)]
			x.p.Terminals[i].Down = r.IntN(9) == 0
		}
		d := read(t, x.p, x.told)
		want, holds := byRule(x)
		for i := range d.members {
			for j := range i {
				if d.between[i][j] == 0 {
					detours++
				}
			}
		}
		low, err := d.twoPhase()
		if err != nil {
			failed++
			if holds {
				t.Errorf("%d: %v", i, err)
			}
			continue
		}
		if !holds || low.Cmp(want) != 0 {
			t.Errorf("%d: by a random switch %v, and by the rule %v", i, low, want)
		}
		followMinimal(t, x, d)
	}
	if detours < 20 || failed > 30 {
		t.Errorf("%d pairs of groups without a cable, and %d without a bound", detours, failed)
	}
}

// byRule is false where some way is missing.
func byRule(x parts) (*big.Rat, bool) {
	f, all, group := newFollow(x), new(big.Rat), map[string]*big.Rat{}
	for s, x := range f.rate {
		raise(group, f.told[s], x)
	}
	f.told = map[string]string{} // what does not hang together is several groups
	for s := range x.told {
		f.told[s] = s
	}
	for range x.told {
		for key := range f.capacity {
			if x.told[key[0]] == x.told[key[1]] {
				f.told[key[0]] = min(f.told[key[0]], f.told[key[1]])
			}
		}
	}
	piece, place := map[string]*big.Rat{}, map[string]*big.Rat{}
	for s, x := range f.rate {
		raise(piece, f.told[s], x)
	}
	for s, rate := range f.rate {
		if piece[f.told[s]].Cmp(group[x.told[s]]) == 0 {
			place[s] = rate
			all.Add(all, rate)
		}
	}
	if len(place) == 0 {
		place = f.rate
		for _, x := range f.rate {
			all.Add(all, x)
		}
	}
	for s, a := range f.rate {
		for m, b := range place {
			f.send(s, m, new(big.Rat).Quo(mul(a, b), all))
			f.send(m, s, new(big.Rat).Quo(mul(a, b), all))
		}
	}
	return atMost1(new(big.Rat).Inv(f.worst())), !f.failed
}

// Traffic from g2 to g3 and from g4 to g5 passes g0 and g1. All cables of the two have the same, and only in g1 does what comes
// by one router leave by the other.
func TestPassedUnlike(t *testing.T) {
	x := of(classic(1, 2, 0, 6))
	for i := range x.p.Links {
		x.p.Links[i].Rate = q("1/20")
	}
	for _, l := range []string{"g0r0 g1r0", "g0r0 g2r0", "g0r0 g3r0", "g0r1 g4r0", "g0r1 g5r0", "g1r0 g2r1", "g1r1 g3r1",
		"g1r0 g4r1", "g1r1 g5r1", "g2r0 g4r0", "g2r1 g5r0", "g3r0 g4r1", "g3r1 g5r1"} {
		x.p.Links = append(x.p.Links, link(l[:4], l[5:], 1, one)...)
	}
	for i := range x.p.Links { // so that it is what counts
		if l := &x.p.Links[i]; l.A[:2] == l.B[:2] && l.A[:2] > "g1" {
			l.Rate = one
		}
	}
	want, holds := byRule(x)
	low, err := read(t, x.p, x.told).twoPhase()
	if err != nil || !holds || low.Cmp(want) != 0 {
		t.Errorf("%v, %v, and by the rule %v", low, err, want)
	}
}

// Groups in two pieces that only others join, with local cables so slow that they are the narrowest: one of five groups, where
// the random switch is in the others, and all of two.
func TestPieces(t *testing.T) {
	one5, all2 := of(classic(1, 4, 4, 5)), of(classic(1, 4, 4, 2))
	all2.p.Links = slices.DeleteFunc(all2.p.Links, func(l topology.Link) bool { return all2.told[l.A] != all2.told[l.B] })
	lay(&all2.p, 2, 16, func(g, n int) string { return fmt.Sprintf("g%dr%d", g, []int{n % 4, n / 4}[g]) })
	for name, x := range map[string]parts{"one": one5, "all": all2} {
		for i, l := range x.p.Links {
			if x.told[l.A] != x.told[l.B] || name == "one" && x.told[l.A] != "g0" {
				continue
			}
			x.p.Links[i].Down = l.A[3] < '2' != (l.B[3] < '2')
			x.p.Links[i].Rate = q("1/20")
		}
		want, holds := byRule(x)
		low, err := read(t, x.p, x.told).twoPhase()
		if err != nil || !holds || low.Cmp(want) != 0 || low.Cmp(q("1/8")) > 0 {
			t.Errorf("%s: %v, %v, and by the rule %v", name, low, err, want)
		}
	}
}

// Two pairs of groups without a cable, whose traffic passes group 1 from one router to the other in either order.
func TestDetoursBothWays(t *testing.T) {
	x := of(classic(1, 2, 2, 5))
	for i, l := range x.p.Links {
		a, b := x.told[l.A], x.told[l.B]
		x.p.Links[i].Down = a == "g2" && b == "g4" || a == "g0" && b == "g3"
	}
	want, holds := byRule(x)
	low, err := read(t, x.p, x.told).twoPhase()
	if err != nil || !holds || low.Cmp(want) != 0 {
		t.Errorf("%v, %v, and by the rule %v", low, err, want)
	}
}

// No cable from any group to the second after it: then all uses two global cables, 20 by direction for 5 x 8.
func TestWorstNeighbour(t *testing.T) {
	x := of(classic(2, 4, 2, 5))
	for i, l := range x.p.Links {
		apart := int(l.B[1]) - int(l.A[1])
		x.p.Links[i].Down = apart == 2 || apart == 3
	}
	all, err := read(t, x.p, x.told).Neighbours()
	if err != nil || all.Any.High.Cmp(q("1/4")) != 0 || all.Minimal.High.Sign() != 0 || all.To[0] != "g2r0" {
		t.Errorf("%+v, %v", all, err)
	}
}

func followMinimal(t *testing.T, x parts, d *Dragonfly) {
	t.Helper()
	p, err := d.Neighbours()
	if err != nil || p.Minimal.High.Sign() == 0 || p.Minimal.Low == nil {
		return
	}
	f := newFollow(x)
	group := map[string]*big.Rat{}
	for s, x := range f.rate {
		raise(group, f.told[s], x)
	}
	worst := new(big.Rat)
	for i := range p.From {
		a, b := f.told[p.From[i]], f.told[p.To[i]]
		all := f.between(a, b)
		sends := group[a]
		if group[b].Cmp(sends) < 0 {
			sends = group[b]
		}
		if x := new(big.Rat).Quo(sends, added(all)); x.Cmp(worst) > 0 {
			worst = x
		}
		for key, c := range all {
			part := new(big.Rat).Quo(c, added(all))
			for s, x := range f.rate {
				switch f.told[s] {
				case a:
					f.inside(s, key[0], mul(x, part))
				case b:
					f.inside(key[1], s, mul(x, part))
				}
			}
		}
	}
	if x := f.worst(); x.Cmp(worst) > 0 {
		worst = x
	}
	if want := atMost1(worst.Inv(worst)); p.Minimal.Low.Cmp(want) != 0 {
		t.Errorf("minimal ways %v, and by the rule %v", p.Minimal.Low, want)
	}
}

// A group with one global cable left keeps 1/8, which neither its routers nor all global cables show.
func TestNarrowGroup(t *testing.T) {
	x := of(classic(2, 4, 2, 5))
	left := 0
	for i, l := range x.p.Links {
		if (x.told[l.A] == "g2") != (x.told[l.B] == "g2") {
			left++
			x.p.Links[i].Down = left > 1
		}
	}
	d := read(t, x.p, x.told)
	tp, err := d.Throughput()
	if err != nil || tp.High.Cmp(q("1/8")) != 0 || tp.HighBy != topology.ByCut ||
		!slices.Equal(tp.Cut.Of, []string{"g2r0", "g2r1", "g2r2", "g2r3"}) || tp.Cut.Against != nil ||
		tp.Cut.Flow.Rate.Cmp(one) != 0 {
		t.Errorf("%+v, %v", tp, err)
	}
	// A group sends as much as the other can take, so that the pairs with a small group are not the narrowest.
	for i := range x.p.Links {
		x.p.Links[i].Down = false
	}
	for i, s := range x.p.Terminals {
		x.p.Terminals[i].Down = x.told[s.Switch] == "g1" && s.Name != "g1r0-t0"
	}
	pair, err := read(t, x.p, x.told).Pair()
	bracket(t, "a pair of full groups", pair.Minimal, err, "1/4")
	if slices.Contains(append(pair.From, pair.To...), "g1r0") {
		t.Errorf("the pair %v and %v", pair.From, pair.To)
	}
}

// Groups 0 and 1 have four cables between them, the six others eight from one to the next, and one cable joins the two parts.
// Each group has cables enough, and so has each half.
func TestNarrowPair(t *testing.T) {
	x := of(classic(1, 2, 4, 8))
	x.p.Links = slices.DeleteFunc(x.p.Links, func(l topology.Link) bool { return x.told[l.A] != x.told[l.B] })
	x.p.Links = append(x.p.Links, link("g0r0", "g1r0", 4, one)...)
	for g := 2; g < 7; g++ {
		for _, r := range []string{"r0", "r1"} {
			x.p.Links = append(x.p.Links, link(fmt.Sprint("g", g, r), fmt.Sprint("g", g+1, r), 4, one)...)
		}
	}
	x.p.Links = append(x.p.Links, link("g1r1", "g3r1", 1, one)...)
	tp, err := read(t, x.p, x.told).Throughput()
	if err != nil || tp.High.Cmp(q("1/2")) != 0 || !slices.Equal(tp.Cut.Of, []string{"g0r0", "g0r1"}) ||
		!slices.Equal(tp.Cut.Against, []string{"g2r0", "g2r1"}) {
		t.Errorf("%+v, %v", tp, err)
	}
}

// Half of the terminals is the slower half: 6 of rate 1, and not those of rate 2, which come first.
func TestBisectionOfUnlikeRates(t *testing.T) {
	x := of(classic(1, 3, 1, 4))
	for i := range 6 {
		x.p.Terminals[i].Rate = q("2")
	}
	d := read(t, x.p, x.told)
	tp, err := d.Throughput()
	if err != nil {
		t.Fatal(err)
	}
	b, err := d.Bisection()
	if err != nil {
		t.Fatal(err)
	}
	least := q("99")
	for half := range 1 << 12 {
		var side [2][]string
		for i, t := range x.p.Terminals {
			side[half>>i&1] = append(side[half>>i&1], t.Name)
		}
		if len(side[0]) != 6 {
			continue
		}
		f, err := d.Fabric.Flow(topology.AnyWay, side[0], side[1])
		if err != nil {
			t.Fatal(err)
		}
		if f.Rate.Cmp(least) < 0 {
			least = f.Rate
		}
	}
	if b.Low.Cmp(least) > 0 || b.High.Cmp(least) < 0 {
		t.Errorf("bisection from %v to %v, and it is %v", b.Low, b.High, least)
	}
	// 6 x 1/4 is 1 1/2, and all capacities are whole.
	if tp.Low.Cmp(q("1/4")) != 0 || b.Low.Cmp(q("2")) != 0 {
		t.Errorf("throughput from %v, bisection from %v", tp.Low, b.Low)
	}
}

// The local cables of one router are down, and not its global ones: it counts as a group by itself, and the bound holds on.
func TestRouterApart(t *testing.T) {
	x := of(classic(2, 4, 2, 9))
	for i, l := range x.p.Links {
		x.p.Links[i].Down = (l.A == "g0r0" || l.B == "g0r0") && x.told[l.A] == x.told[l.B]
	}
	tp, err := read(t, x.p, x.told).Throughput()
	// Of the 9 groups 8 take what passes, which is (9 - 1) / (2 x 9). From above it is 9 / (2 x 8), as for a whole one.
	if err != nil || tp.LowBy != ByRandom || tp.Low.Cmp(q("4/9")) != 0 || tp.High.Cmp(q("9/16")) != 0 {
		t.Errorf("%v to %v, by %q, %v", tp.Low, tp.High, tp.LowBy, err)
	}
}

// A group with too many routers for its loads to be worked out: from below there is nothing then, and the reason is told.
func TestLoadsGivenUp(t *testing.T) {
	sized(t)
	t.Parallel()
	const routers = 260
	x := of(classic(0, routers, 1, 2))
	x.p.Terminals = append(hosts("g0r0", 1), hosts("g1r9", 1)...)
	pair, err := read(t, x.p, x.told).Pair()
	if err != nil || pair.Minimal.Low != nil || pair.Minimal.LowBy != topology.TooLarge || pair.Minimal.High.Cmp(one) != 0 {
		t.Errorf("%+v, %v", pair, err)
	}
}

// 60 groups in a ring, of which most are more than two global cables apart, and too many routers for a bound pair by pair.
func TestNoWay(t *testing.T) {
	sized(t)
	t.Parallel()
	x := of(classic(1, 20, 0, 60))
	for i := range 60 {
		x.p.Links = append(x.p.Links, link(fmt.Sprintf("g%dr0", i), fmt.Sprintf("g%dr1", (i+1)%60), 1, one)...)
	}
	d := read(t, x.p, x.told)
	tp, err := d.Throughput()
	if err != nil || tp.Low != nil || tp.LowBy != NoWay {
		t.Errorf("throughput %+v, %v", tp, err)
	}
	pair, err := d.Pair()
	if err != nil || pair.Any.Low != nil || pair.Any.LowBy != NoWay {
		t.Errorf("a pair %+v, %v", pair, err)
	}
}

// Two groups without a cable, and five more cables down, one on each group to the second after it: that is the worst by all ways,
// and by minimal ways it is the next group. Pair has what no shift goes below.
func TestAnotherShift(t *testing.T) {
	x := of(classic(2, 4, 2, 5))
	for _, two := range []string{"g0 g1", "g0 g1", "g0 g2", "g1 g3", "g2 g4", "g0 g3", "g1 g4"} {
		i := slices.IndexFunc(x.p.Links, func(l topology.Link) bool { return !l.Down && x.told[l.A]+" "+x.told[l.B] == two })
		x.p.Links[i].Down = true
	}
	d := read(t, x.p, x.told)
	all, err := d.Neighbours()
	if err != nil || all.To[0] != "g2r0" || all.Minimal.High.Cmp(q("1/8")) != 0 {
		t.Errorf("all groups %+v, %v", all, err)
	}
	if pair, err := d.Pair(); err != nil || pair.Minimal.High.Sign() != 0 {
		t.Errorf("a pair %+v, %v", pair, err)
	}
}
