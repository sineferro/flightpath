// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// Two leaves with 3 terminals each and one spine. By hand: t0 and t1 send to t3 and t4 over the one cable up and t2 within its
// leaf to t1; t5 sends to t3 too.
func TestFairByHand(t *testing.T) {
	n := network(t, fatTree(2, 3, 1).Parts)
	flows := []Flow{{From: 0, To: 3}, {From: 1, To: 4}, {From: 2, To: 1}, {From: 5, To: 3}, {From: 0, To: 4}}
	got, err := n.Fair(flows)
	if err != nil {
		t.Fatal(err)
	}
	// The cable up has three flows, so a third each. t5 has then what they leave at t3.
	if want := []string{"1/3", "1/3", "1", "2/3", "1/3"}; !slices.Equal(rats(got.Rates), want) {
		t.Errorf("rates %v, want %v", rats(got.Rates), want)
	}
	up := Channel{End{"l0", 4}, End{"s0", 1}}
	want := []Channel{up, up, {End{"t2", 1}, End{"l0", 3}}, {End{"l1", 1}, End{"t3", 1}}, up}
	if !slices.Equal(got.Bottlenecks, want) {
		t.Errorf("bottlenecks %v", got.Bottlenecks)
	}
	l, err := n.Load(slices.Values(flows))
	if err != nil {
		t.Fatal(err)
	}
	down := Channel{End{"s0", 2}, End{"l1", 4}}
	most := []Use{{up, 3, q("1/3")}, {down, 3, q("1/3")}, {Channel{End{"t0", 1}, End{"l0", 1}}, 2, q("1/2")}}
	if got := l.Worst(3); !reflect.DeepEqual(got, most) {
		t.Errorf("worst %v", got)
	}
	if got := l.Worst(-1); len(got) != 0 {
		t.Errorf("fewer than none: %v", got)
	}
	// t0 sends two flows, so its own cable allows half: the routes keep 2/3 of that.
	if l.Equal().RatString() != "1/3" || l.Kept().RatString() != "2/3" {
		t.Errorf("equal %v, kept %v", l.Equal(), l.Kept())
	}
}

// Two leaves of 2 with one spine. t0 and t1 send to t2 and t3 over one cable, so each has 1/2. Then t0 gets a cable of 1/2, which
// is all that it sends, and Equal is 1/2 over 1/2. But t1 has still half of what its own cables would give it.
func TestSlowTerminal(t *testing.T) {
	b := fatTree(2, 2, 1)
	flows := []Flow{{From: 0, To: 2}, {From: 1, To: 3}}
	for _, c := range []struct{ rate, kept, worst string }{{"1", "1/2", "1/2"}, {"1/2", "1", "1/2"}} {
		b.Cables[0].Rate = q(c.rate)
		n := network(t, b.Parts)
		l, err := n.Load(slices.Values(flows))
		if err != nil {
			t.Fatal(err)
		}
		if got, err := n.KeptByWorst(slices.Values(flows)); err != nil || l.Kept().RatString() != c.kept ||
			got.RatString() != c.worst {
			t.Errorf("t0 at %s: kept %v, by the worst %v, %v", c.rate, l.Kept(), got, err)
		}
	}
	if got, err := network(t, b.Parts).KeptByWorst(slices.Values([]Flow(nil))); got != nil || err != nil {
		t.Errorf("no flow: %v, %v", got, err)
	}
}

func TestThrough(t *testing.T) {
	n := network(t, fatTree(2, 2, 1).Parts)
	flows := []Flow{{From: 0, To: 1}, {From: 0, To: 2}, {From: 2, To: 0}, {From: 1, To: 3}}
	up := Channel{End{"l0", 3}, End{"s0", 1}}
	if got := slices.Collect(n.Through(up, slices.Values(flows))); !slices.Equal(got, []Flow{flows[1], flows[3]}) {
		t.Errorf("%v go up", got)
	}
	for f := range n.Through(up, slices.Values(flows)) {
		if f != flows[1] {
			t.Errorf("%v after a stop", f)
		}
		break
	}
}

// The worst flow never keeps more than Kept, just that where all terminals allow the same, and has at least that part at its fair
// rate. A slower terminal changes no other flow.
func TestKeptByWorst(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	lower := 0
	for range 500 {
		p := randomParts(r)
		n := network(t, p)
		flows := randomFlows(r, len(p.Terminals), 12)
		if len(flows) == 0 {
			continue
		}
		all := columns(t, n, p, flows)
		fair, err := n.Fair(flows)
		if err != nil {
			t.Fatal(err)
		}
		var want *big.Rat
		alike, first := true, (*big.Rat)(nil)
		owns := make([]*big.Rat, len(flows))
		for i, f := range flows {
			way, _ := n.Way(f)
			full, own := (*big.Rat)(nil), (*big.Rat)(nil)
			for at, c := range way {
				share := new(big.Rat).Quo(all[c].capacity, big.NewRat(int64(len(all[c].flows)), 1))
				if full == nil || share.Cmp(full) < 0 {
					full = share
				}
				if (at == 0 || at == len(way)-1) && (own == nil || share.Cmp(own) < 0) {
					own = share
				}
			}
			if owns[i] = own; first == nil {
				first = own
			}
			alike = alike && own.Cmp(first) == 0
			if part := new(big.Rat).Quo(full, own); want == nil || part.Cmp(want) < 0 {
				want = part
			}
		}
		got, err := n.KeptByWorst(slices.Values(flows))
		if err != nil || got.Cmp(want) != 0 {
			t.Fatalf("%v, %v, want %v", got, err, want)
		}
		for i, rate := range fair.Rates {
			if rate.Cmp(new(big.Rat).Mul(got, owns[i])) < 0 {
				t.Fatalf("%v is less than %v of %v", rate, got, owns[i])
			}
		}
		l, _ := n.Load(slices.Values(flows))
		if c := got.Cmp(l.Kept()); c > 0 || alike && c != 0 {
			t.Fatalf("the worst keeps %v, and all %v", got, l.Kept())
		} else if c < 0 {
			lower++
		}
	}
	if lower == 0 {
		t.Error("both figures are the same everywhere")
	}
}

// The rounds take 1, 2 and 4 with one cable up, and would take 1, 1 and 2 by the terminals alone: each sends twice in the last.
func TestInStep(t *testing.T) {
	n := network(t, fatTree(2, 2, 1).Parts)
	rounds := [][]Flow{{{From: 0, To: 1}}, nil, {{From: 0, To: 2}, {From: 1, To: 3}},
		{{From: 0, To: 2}, {From: 0, To: 3}, {From: 1, To: 2}, {From: 1, To: 3}}}
	if got, err := n.InStep(slices.Values(rounds)); err != nil || got.RatString() != "4/7" {
		t.Errorf("%v, %v", got, err)
	}
	if got, err := n.InStep(slices.Values(rounds[1:2])); got != nil || err != nil {
		t.Errorf("no flow: %v, %v", got, err)
	}
}

// Three terminals share one cable up, which no routing betters. With two cables the routes put two flows on one, which keeps 1/2,
// where ideal routing keeps 2/3 of anything.
func TestOfIdeal(t *testing.T) {
	for _, c := range []struct {
		spines int
		flows  []Flow
		want   string
	}{{1, []Flow{{From: 0, To: 3}, {From: 1, To: 4}, {From: 2, To: 5}}, "1"},
		{2, []Flow{{From: 0, To: 3}, {From: 1, To: 5}}, "3/4"},
		{2, []Flow{{From: 0, To: 3}}, "1"}} { // all, where the worst case has 2/3
		l, err := network(t, fatTree(3, 3, c.spines).Parts).Load(slices.Values(c.flows))
		if err != nil {
			t.Fatal(err)
		}
		if got := l.OfIdeal(); got.RatString() != c.want {
			t.Errorf("%d spines, %v keep %v, which is %v of the ideal at most, want %s", c.spines, c.flows, l.Kept(), got, c.want)
		}
	}
	n := network(t, fatTree(2, 3, 1).Parts)
	none, err := n.Load(slices.Values([]Flow(nil)))
	if err != nil || none.Equal() != nil || none.Kept() != nil || len(none.Worst(3)) != 0 || none.OfIdeal() != nil {
		t.Error("figures without flows")
	}
	apart := network(t, fatTree(2, 3, 0).Parts)
	if l, err := apart.Load(slices.Values([]Flow{{From: 0, To: 1}})); err != nil || l.OfIdeal() != nil {
		t.Errorf("a fabric in pieces has an ideal, %v", err)
	}
}

// Where cables are as full as each other, a flow's bottleneck is that at a terminal, and the worst are those between switches.
func TestTies(t *testing.T) {
	b := fatTree(2, 2, 2)
	b.Cables[0].Rate = q("2")
	n := network(t, b.Parts)
	flows := []Flow{{From: 0, To: 2}}
	got, err := n.Fair(flows)
	if err != nil || got.Bottlenecks[0].To.Node != "t2" || got.Rates[0].RatString() != "1" {
		t.Errorf("%+v, %v", got, err)
	}
	l, err := n.Load(slices.Values(flows))
	if err != nil {
		t.Fatal(err)
	}
	if worst := l.Worst(3); worst[0].To.Node != "s0" || worst[1].To.Node != "l1" || worst[2].To.Node != "t2" {
		t.Errorf("%v", worst)
	}
}

// randomParts is a connected network with rates of several kinds and tables that take any port nearer to the receiver.
func randomParts(r *rand.Rand) Parts {
	b := &build{}
	rates := []string{"1", "2", "1/2", "3"}
	switches := 1 + r.IntN(6)
	for i := range switches {
		b.add(fmt.Sprint("s", i), 1+r.IntN(3), rates[r.IntN(4)])
		if i > 0 {
			b.join(fmt.Sprint("s", i), fmt.Sprint("s", r.IntN(i)), rates[r.IntN(4)])
		}
	}
	for range r.IntN(5) {
		if x, y := r.IntN(switches), r.IntN(switches); x != y {
			b.join(fmt.Sprint("s", x), fmt.Sprint("s", y), rates[r.IntN(4)])
		}
	}
	b.routes(func(_ string, _ int, ports []int) int { return ports[r.IntN(len(ports))] })
	return b.Parts
}

func randomFlows(r *rand.Rand, terminals, most int) (flows []Flow) {
	for range 1 + r.IntN(most) {
		if a, b := r.IntN(terminals), r.IntN(terminals); a != b {
			flows = append(flows, Flow{From: a, To: b})
		}
	}
	return flows
}

// column is a cable's capacity and the flows in it, found from the names alone.
type column struct {
	capacity *big.Rat
	flows    []int
}

func columns(t *testing.T, n *Network, p Parts, flows []Flow) map[Channel]*column {
	all := map[Channel]*column{}
	for i, f := range flows {
		way, err := n.Way(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range way {
			if all[c] == nil {
				all[c] = &column{}
				for _, cable := range p.Cables {
					if (Channel{cable.A, cable.B}) == c || (Channel{cable.B, cable.A}) == c {
						all[c].capacity = cable.Rate
					}
				}
			}
			all[c].flows = append(all[c].flows, i)
		}
	}
	return all
}

func sumOf(rates []*big.Rat, flows []int) *big.Rat {
	sum := new(big.Rat)
	for _, f := range flows {
		sum.Add(sum, rates[f])
	}
	return sum
}

// Rates are max-min fair exactly if none is more than a cable has, and each flow has a full cable in which none has more
// (Bertsekas and Gallager, Data Networks, 6.5.2). That is looked at from the names, and the bottleneck told has to be such a one.
func TestFairIsFair(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	for range 1500 {
		p := randomParts(r)
		n := network(t, p)
		flows := randomFlows(r, len(p.Terminals), 30)
		fair, err := n.Fair(flows)
		if err != nil {
			t.Fatal(err)
		}
		all := columns(t, n, p, flows)
		for c, in := range all {
			if sumOf(fair.Rates, in.flows).Cmp(in.capacity) > 0 {
				t.Fatalf("%v has more than its rate", c)
			}
		}
		for f, c := range fair.Bottlenecks {
			in := all[c]
			if in == nil || !slices.Contains(in.flows, f) || sumOf(fair.Rates, in.flows).Cmp(in.capacity) != 0 ||
				slices.ContainsFunc(in.flows, func(g int) bool { return fair.Rates[g].Cmp(fair.Rates[f]) > 0 }) {
				t.Fatalf("flow %d: %v is no bottleneck", f, c)
			}
		}
		l, err := n.Load(slices.Values(flows))
		if err != nil {
			t.Fatal(err)
		}
		if len(flows) > 0 && slices.MinFunc(fair.Rates, (*big.Rat).Cmp).Cmp(l.Equal()) != 0 {
			t.Fatalf("the slowest of %v has not %v", rats(fair.Rates), l.Equal())
		}
	}
}

// A search through all rates in twelfths for those that come last when each is sorted from the least up.
func TestFairBySearch(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4))
	for range 60 {
		p := randomParts(r)
		for i := range p.Cables {
			p.Cables[i].Rate = q("1")
		}
		n := network(t, p)
		flows := randomFlows(r, len(p.Terminals), 4)
		var limits [][]int
		for _, in := range columns(t, n, p, flows) {
			limits = append(limits, in.flows)
		}
		var best, bestSorted []int
		rates := make([]int, len(flows))
		var try func(i int)
		try = func(i int) {
			for _, in := range limits {
				sum := 0
				for _, f := range in {
					sum += rates[f]
				}
				if sum > 12 {
					return
				}
			}
			if i == len(rates) {
				if sorted := slices.Sorted(slices.Values(rates)); slices.Compare(sorted, bestSorted) > 0 {
					best, bestSorted = slices.Clone(rates), sorted
				}
				return
			}
			for rates[i] = 12; rates[i] > 0; rates[i]-- {
				try(i + 1)
			}
		}
		try(0)
		var want []string
		for _, x := range best {
			want = append(want, big.NewRat(int64(x), 12).RatString())
		}
		if got, err := n.Fair(flows); err != nil || !slices.Equal(rats(got.Rates), want) {
			t.Fatalf("%v, %v, want %v", got, err, want)
		}
	}
}

// Linear shift keeps all of a full fat-tree if leaves go up by the number of the receiver and ranks lie leaf by leaf (Zahavi
// and others 2010). With three leaves or more two ranks exchanged are enough to spoil it, unless they are at the same place in
// their leaves. With two leaves one of any two flows that would meet stays in its leaf.
func TestShiftOnAFatTree(t *testing.T) {
	for _, c := range []struct{ leaves, size int }{{2, 2}, {2, 3}, {3, 2}, {4, 3}} {
		n := network(t, fatTree(c.leaves, c.size, c.size).Parts)
		exchanged(t, n, c.leaves*c.size, func(a, b int) bool { return c.leaves == 2 || a%c.size == b%c.size })
	}
}

// On three tiers the same place in two leaves is not enough: the leaves have to be at the same place in their pods too.
func TestShiftOnThreeTiers(t *testing.T) {
	exchanged(t, network(t, kary(4).Parts), 16, func(a, b int) bool { return a%4 == b%4 })
}

// exchanged holds each round of a shift to all that its terminals can do, and to all or half of it with two ranks exchanged.
func exchanged(t *testing.T, n *Network, ranks int, free func(a, b int) bool) {
	t.Helper()
	worst := func(order []int) string {
		least := q("1")
		for flows := range Rounds(Shift(ranks), order) {
			l, err := n.Load(slices.Values(flows))
			if err != nil {
				t.Fatal(err)
			}
			if k := l.Kept(); k.Cmp(least) < 0 {
				least = k
			}
		}
		return least.RatString()
	}
	if got := worst(upTo(ranks)); got != "1" {
		t.Errorf("%d ranks leaf by leaf: %s", ranks, got)
	}
	for a := range ranks {
		for b := range a {
			want := "1/2"
			if free(a, b) {
				want = "1"
			}
			order := upTo(ranks)
			order[a], order[b] = order[b], order[a]
			if got := worst(order); got != want {
				t.Errorf("of %d ranks %d and %d exchanged: %s, want %s", ranks, b, a, got, want)
			}
		}
	}
}

// By hand: on 2 leaves of 2 with one spine the halves {t0,t1} and {t2,t3} put 2 pairs on each cable, all others none or one.
func TestEffectiveBisection(t *testing.T) {
	n := network(t, fatTree(2, 2, 1).Parts)
	b, err := n.EffectiveBisection(upTo(4), 3000, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Of 6 halves 2 are the leaves, with 1/2. In the others both pairs cross with 1/2, in opposite directions and so at 1, or
	// neither does. So 1/3 of 1/2 and 2/3 of 1.
	if e := b.Effective; e.Least.RatString() != "1/2" || e.Most.RatString() != "1" {
		t.Errorf("%v to %v", e.Least, e.Most)
	}
	mean, _ := b.Effective.Mean.Float64()
	variance, _ := b.Effective.Variance.Float64()
	if mean < 0.815 || mean > 0.852 || variance < 0.05 || variance > 0.06 {
		t.Errorf("mean %f for 5/6, variance %f for 1/18", mean, variance)
	}
	again, _ := n.EffectiveBisection(upTo(4), 3000, 1)
	if !reflect.DeepEqual(b, again) {
		t.Error("the same seed gives another")
	}
	if one, _ := n.EffectiveBisection(upTo(4), 1, 5); one.Fair.Variance.Sign() != 0 || one.Fair.Mean.Cmp(one.Fair.Most) != 0 {
		t.Errorf("one bisection: %+v", one)
	}
	for _, c := range []struct {
		order   []int
		samples int
	}{{upTo(4), 0}, {upTo(1), 5}, {[]int{0, 9}, 5}, {[]int{0, 0}, 1}, {[]int{0, 1, 2, 0}, 5}} {
		if _, err := n.EffectiveBisection(c.order, c.samples, 1); !errors.Is(err, ErrInput) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

// The best of two routings that lie close to each other shows only over many bisections: by more than four standard errors here.
func TestCloseBisections(t *testing.T) {
	t.Parallel()
	mean := func(name, want string) (mean, square float64) {
		p := kept(t, name).parts(t)
		b, err := network(t, p).EffectiveBisection(byName(p, 72), 10000, 1)
		if err != nil {
			t.Fatal(err)
		}
		if got := b.Effective.Mean.FloatString(3); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
		mean, _ = b.Effective.Mean.Float64()
		variance, _ := b.Effective.Variance.Float64()
		return mean, variance / 10000
	}
	a, squareA := mean("72-cut-minhop", "0.818")
	b, squareB := mean("72-cut-dfsssp", "0.814")
	if (a-b)*(a-b) < 16*(squareA+squareB) || a < b {
		t.Errorf("%f and %f, with squared errors %g and %g", a, b, squareA, squareB)
	}
}

// A pair is measured by the slower of its terminals.
func TestBisectionOfTwoRates(t *testing.T) {
	b := &build{}
	b.add("x", 2, "1")
	b.Cables[1].Rate = q("2")
	b.routes(dModK)
	got, err := network(t, b.Parts).EffectiveBisection(upTo(2), 4, 1)
	if err != nil || got.Effective.Mean.RatString() != "1" || got.Fair.Least.RatString() != "1" {
		t.Errorf("%+v, %v", got, err)
	}
}

// What the pairs get by the flows in their worst cable is never more than at fair rates, and neither is more than the maximum
// flow between the halves.
func TestBisectionBounds(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	lower := 0
	for i := range 200 {
		p := randomParts(r)
		if len(p.Terminals) < 2 {
			continue
		}
		n := network(t, p)
		order := upTo(len(p.Terminals))
		b, err := n.EffectiveBisection(order, 1, uint64(i))
		if err != nil {
			t.Fatal(err)
		}
		if c := b.Effective.Mean.Cmp(b.Fair.Mean); c > 0 {
			t.Fatalf("%v is above %v", b.Effective.Mean, b.Fair.Mean)
		} else if c < 0 {
			lower++
		}
		var from, to []string
		var flows []Flow
		could := new(big.Rat)
		for _, pair := range bisect(len(order), &splitMix{uint64(i)}) {
			from, to = append(from, p.Terminals[pair.From].Name), append(to, p.Terminals[pair.To].Name)
			flows = append(flows, Flow{From: pair.From, To: pair.To})
			a, z := n.rates[n.rate[pair.From]], n.rates[n.rate[pair.To]]
			if a.Cmp(z) > 0 {
				a = z
			}
			could.Add(could, a)
		}
		f, err := n.Fabric()
		if err != nil {
			t.Fatal(err)
		}
		most, err := f.Flow(topology.AnyWay, from, to)
		if err != nil {
			t.Fatal(err)
		}
		fair, err := n.Fair(flows)
		if err != nil {
			t.Fatal(err)
		}
		l, err := n.Load(slices.Values(flows))
		if err != nil {
			t.Fatal(err)
		}
		rates, shares := new(big.Rat), new(big.Rat)
		for i, f := range flows {
			rates.Add(rates, fair.Rates[i])
			way, err := n.lay(nil, f)
			if err != nil {
				t.Fatal(err)
			}
			shares.Add(shares, l.share(slices.MinFunc(way, l.less)))
		}
		if rates.Quo(rates, could).Cmp(b.Fair.Mean) != 0 || shares.Quo(shares, could).Cmp(b.Effective.Mean) != 0 {
			t.Fatalf("%v and %v, where the flows have %v and %v", b.Fair.Mean, b.Effective.Mean, rates, shares)
		}
		if got := could.Mul(could, b.Fair.Mean); got.Cmp(most.Rate) > 0 {
			t.Fatalf("%v is above the maximum flow %v", got, most.Rate)
		}
	}
	if lower == 0 {
		t.Error("both figures are the same everywhere")
	}
}

func TestBrokenFlows(t *testing.T) {
	b := fatTree(2, 2, 2)
	b.route("s0", 2, NoPort)
	n := network(t, b.Parts)
	flows := []Flow{{From: 0, To: 3}, {From: 0, To: 2}}
	if _, err := n.Load(slices.Values(flows)); !errors.Is(err, ErrNoWay) {
		t.Error(err)
	}
	if _, err := n.KeptByWorst(slices.Values(flows)); !errors.Is(err, ErrNoWay) {
		t.Error(err)
	}
	if _, err := n.InStep(slices.Values([][]Flow{flows})); !errors.Is(err, ErrNoWay) {
		t.Error(err)
	}
	if _, err := n.Fair(flows); !errors.Is(err, ErrNoWay) {
		t.Error(err)
	}
	if _, err := n.EffectiveBisection(upTo(4), 50, 1); !errors.Is(err, ErrNoWay) {
		t.Error(err)
	}
}
