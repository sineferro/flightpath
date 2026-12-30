// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
)

func (p *Parts) link(a, b string) *Link {
	i := slices.IndexFunc(p.Links, func(l Link) bool { return l.A == a && l.B == b })
	return &p.Links[i]
}

func (p *Parts) terminal(name, at string, rate *big.Rat) {
	p.Terminals = append(p.Terminals, Terminal{Name: name, Switch: at, Rate: rate})
}

func without(p Parts, a, b string) Parts {
	p.link(a, b).Down = true
	return p
}

// What the trees carry, worked out by hand: the least over the cables of each tree, added up. 0 is for no tree.
func TestPacked(t *testing.T) {
	change := func(p Parts, f func(*Parts)) Parts {
		f(&p)
		return p
	}
	regular := func() Parts { return tree3(2, 2, 2, 2, 2, 1) }
	down := func(cables ...string) Parts {
		p := regular()
		for i := 0; i < len(cables); i += 2 {
			p.link(cables[i], cables[i+1]).Down = true
		}
		return p
	}
	for name, c := range map[string]struct {
		p    Parts
		want string
	}{
		"regular":               {regular(), "1"},
		"one switch":            {alike([]int{3}, 1), "1"},
		"four tiers":            {fourTiers(), "1/2"},
		"2:1 above the pods":    {tree3(2, 2, 2, 2, 1, 1), "1/2"},
		"with trunks":           {tree3(6, 2, 2, 2, 6, 2), "2/3"},
		"terminals of any rate": {change(regular(), func(p *Parts) { p.Terminals[0].Rate = q("7/3") }), "3/5"},
		"most terminals in one pod": {change(tree3(2, 2, 2, 2, 1, 1), func(p *Parts) {
			p.Terminals = p.Terminals[:5]
		}), "1"}, // one terminal is all that the first pod can send to
		"a leaf without terminals, cut off": {change(down("p1l1", "p1m1", "p1l1", "p1m2"), func(p *Parts) {
			p.Terminals = p.Terminals[2:]
		}), "1"},
		"a leaf without its cable":       {down("p1l1", "p1m1"), "1/2"},
		"a pod without a cable to cores": {down("p1m1", "m1c1"), "3/4"},
		"two pods, one core each":        {down("p1m1", "m1c1", "p2m2", "m2c1"), "1/2"},
		"two pods, the same core":        {down("p1m1", "m1c1", "p2m1", "m1c1"), "3/4"},
		"spines of unlike rate": {change(alike(times(3, 4), 1, 1), func(p *Parts) {
			for i := range 3 {
				p.link(fmt.Sprintf("l%d", i+1), "s2").Rate = q("5/2")
			}
		}), "7/8"},
		"a terminal on a spine":        {change(regular(), func(p *Parts) { p.terminal("x", "p1m1", one) }), "1/2"},
		"a cable past a level":         {change(regular(), func(p *Parts) { p.join("p1l1", "m1c1", 1, one) }), "1"},
		"trunks that do not come even": {leafSpine(times(3, 3), [][]int{{2, 1}, {1, 2}, {2, 1}}), "2/3"},
		"in two pieces":                {leafSpine(times(2, 1), [][]int{{1, 0}, {0, 1}}), "0"},
		"each core to both switches of a pod": {change(twice(), func(p *Parts) {
			p.terminal("x", "p1l", q("2"))
			p.terminal("y", "p2l", q("2"))
		}), "2/3"},
		"a spine told to be a core": {deadEnds(), "1/2"},
		"two of three spines told to be cores": {change(alike(times(3, 3), 1, 1, 1), func(p *Parts) {
			p.Switches[4].Level, p.Switches[5].Level = 3, 3
			p.link("l1", "s2").Down, p.link("l2", "s3").Down = true, true
		}), "1/3"},
	} {
		f := build(t, c.p)
		g, err := f.graph(UpDown)
		if err != nil {
			t.Fatal(err)
		}
		same(t, name, f.packed(g, f.forest()), c.want)
	}
}

// deadEnds is two leaves on one spine, each with a cable to a higher switch of its own that leads nowhere.
func deadEnds() (p Parts) {
	p.add("l1", 1, 2, one)
	p.add("l2", 1, 2, one)
	p.add("s", 2, 0, nil)
	p.add("c1", 3, 0, nil)
	p.add("c2", 3, 0, nil)
	for _, ends := range [][2]string{{"l1", "s"}, {"l2", "s"}, {"l1", "c1"}, {"l2", "c2"}} {
		p.join(ends[0], ends[1], 1, one)
	}
	return p
}

// Where the narrow place is above the pods, trees lose more by a cable that one leaf lacks than the spread over shortest ways.
func TestSpreadBeatsTrees(t *testing.T) {
	p := without(tree3(3, 2, 2, 3, 1, 1), "p1l1", "p1m1")
	f := build(t, p)
	g, _ := f.graph(UpDown)
	same(t, "trees", f.packed(g, f.forest()), "1/3")
	tp, err := f.Throughput(UpDown)
	if err != nil || tp.LowBy != ByShortest {
		t.Errorf("%+v, %v", tp.Bracket, err)
	}
	same(t, "shortest ways", tp.Low, "2/5")
}

// A switch above the leaves that has terminals is a narrow place by itself.
func TestTerminalsOnSpine(t *testing.T) {
	p := alike(times(4, 1), 1, 1)
	for i, l := range p.Links {
		if l.B == "s1" {
			p.Links[i].Rate = q("1/2")
		}
	}
	for i := range 4 {
		p.terminal(fmt.Sprint(i), "s1", one)
	}
	tp, err := build(t, p).Throughput(UpDown)
	if err != nil || !slices.Equal(tp.Cut.Of, []string{"s1"}) {
		t.Errorf("the narrowest place: %+v, %v", tp.Cut, err)
	}
	same(t, "at most", tp.High, "1/2")
}

// A cable that is no way on is no capacity, however it is told.
func TestDeadEnds(t *testing.T) {
	f := build(t, deadEnds())
	if b, err := f.BisectionOfAll(); err != nil || b.LowBy != ByBoth {
		t.Errorf("bisection of all: %+v, %v", b, err)
	}
	for _, w := range []Ways{AnyWay, UpDown} {
		tp, err := f.Throughput(w)
		bracket(t, "throughput", tp.Bracket, err, "1/2")
		b, err := f.Bisection(w)
		bracket(t, "bisection", b, err, "1")
	}
}

// fourTiers is two trees of three tiers under two switches for each core.
func fourTiers() (p Parts) {
	for half := range 2 {
		t := tree3(1, 2, 2, 1, 1, 1)
		for _, s := range t.Switches {
			s.Name = fmt.Sprint(half, s.Name)
			p.Switches = append(p.Switches, s)
		}
		for _, x := range t.Terminals {
			p.terminal(fmt.Sprint(half, x.Name), fmt.Sprint(half, x.Switch), one)
		}
		for _, l := range t.Links {
			p.join(fmt.Sprint(half, l.A), fmt.Sprint(half, l.B), 1, one)
		}
	}
	p.add("top1", 4, 0, nil)
	p.add("top2", 4, 0, nil)
	for _, core := range []string{"0m1c1", "1m1c1"} {
		p.join(core, "top1", 1, one)
		p.join(core, "top2", 1, one)
	}
	return p
}

// The worst traffic, gone through pattern by pattern, on trees whose cables have the same proportions throughout and unlike
// rates, and on the same trees with one cable changed.
func TestTreesAgainstAllTraffic(t *testing.T) {
	t.Parallel()
	evenly, narrow, unlike := 0, 0, 0
	for seed := range uint64(40) {
		r := rand.New(rand.NewPCG(seed, 3))
		p := tree3(1, 1+r.IntN(2), 2, 2, 1, 1)
		pod := []int64{1 + r.Int64N(2), 1 + r.Int64N(2)}
		plane := []int64{1, 1 + r.Int64N(3)}
		for i, l := range p.Links {
			m := l.A[3] - '1'
			if l.A[2] == 'l' {
				p.Links[i].Rate = big.NewRat(plane[l.B[3]-'1'], 2)
			} else {
				p.Links[i].Rate = big.NewRat(pod[l.A[1]-'1']*plane[m], 2)
			}
		}
		for i := range p.Terminals {
			p.Terminals[i].Rate = big.NewRat(1+r.Int64N(2), 1)
		}
		f := build(t, p)
		tp, err := f.Throughput(UpDown)
		if err != nil || tp.LowBy != ByTrees {
			t.Fatalf("%+v, %v", tp, err)
		}
		truth := newNaive(p).worst(UpDown)
		if truth == nil {
			continue
		}
		evenly++
		if x, exact := tp.Exact(); !exact || x.Cmp(truth) != 0 {
			t.Fatalf("seed %d: %v to %v, and it is %v", seed, tp.Low, tp.High, truth)
		}
		if truth.Cmp(one) < 0 {
			narrow++
		}
		l := &p.Links[r.IntN(len(p.Links))]
		l.Rate = new(big.Rat).Mul(l.Rate, q("1/2"))
		if tp, err = build(t, p).Throughput(UpDown); err != nil {
			t.Fatal(err)
		}
		if truth = newNaive(p).worst(UpDown); truth != nil {
			unlike++
			within(t, "with one cable of half the rate", tp.Bracket, truth, p)
		}
	}
	if evenly < 15 || narrow < 8 || unlike < 15 {
		t.Errorf("%d trees, %d of them narrow, %d changed: too few", evenly, narrow, unlike)
	}
}

// The count over leaves and terminals is only for fabrics where every spine serves all leaves alike.
func TestTwoTiers(t *testing.T) {
	change := func(f func(*Parts)) Parts {
		p := alike([]int{2, 3, 0}, 1, 2)
		f(&p)
		return p
	}
	for name, c := range map[string]struct {
		p              Parts
		anyWay, upDown bool
	}{
		"alike":                    {change(func(*Parts) {}), true, true},
		"a leaf with a cable less": {change(func(p *Parts) { p.link("l1", "s1").Down = true }), false, false},
		"a slower cable":           {change(func(p *Parts) { p.link("l2", "s1").Rate = q("1/2") }), false, false},
		"an empty leaf with less":  {change(func(p *Parts) { p.link("l3", "s1").Down = true }), false, true},
		"terminals of two rates":   {change(func(p *Parts) { p.Terminals[0].Rate = q("2") }), false, false},
		"a terminal on a spine":    {change(func(p *Parts) { p.terminal("x", "s1", one) }), false, false},
		"a third tier": {change(func(p *Parts) {
			p.add("c", 3, 0, nil)
			p.join("s1", "c", 1, one)
		}), false, false},
	} {
		f := build(t, c.p)
		if got := f.twoTiers(AnyWay) != nil; got != c.anyWay {
			t.Errorf("%s, any way: %v", name, got)
		}
		if got := f.twoTiers(UpDown) != nil; got != c.upDown {
			t.Errorf("%s, up and down: %v", name, got)
		}
	}
	if (&twoTiers{counts: make([]int64, 1<<14)}).sides(func(int64, int64) {}) {
		t.Error("a table without a bound")
	}
}

// Theorem 2: the count is the least over all halves and all cuts, with empty leaves, spines unlike each other and odd numbers.
func TestCountingAgainstBruteForce(t *testing.T) {
	counted := 0
	for seed := range uint64(150) {
		r := rand.New(rand.NewPCG(seed, 9))
		leaves := make([]int, 1+r.IntN(4))
		for i := range leaves {
			leaves[i] = r.IntN(4)
		}
		var p Parts
		for i, n := range leaves {
			p.add(fmt.Sprint("l", i), 1, n, one)
		}
		for s := range 1 + r.IntN(2) {
			spine, cables, rate := fmt.Sprint("s", s), 1+r.IntN(2), big.NewRat(int64(1+r.IntN(4)), 2)
			p.add(spine, 2, 0, nil)
			for i := range leaves {
				p.join(fmt.Sprint("l", i), spine, cables, rate)
			}
		}
		f, n := build(t, p), newNaive(p)
		if len(n.terminals) < 2 || len(n.terminals) > 7 {
			continue
		}
		look := func(what string, b Bracket, err error, truth *big.Rat) {
			if got, ok := b.Exact(); err != nil || !ok || b.LowBy != ByCounting || got.Cmp(truth) != 0 {
				t.Errorf("seed %d, %s: %+v, %v, and it is %v\n%+v", seed, what, b, err, truth, p)
			}
			counted++
		}
		for _, w := range []Ways{AnyWay, UpDown} {
			b, err := f.Bisection(w)
			look(fmt.Sprint("ways ", w), b, err, n.bisection(w))
		}
		b, err := f.BisectionOfAll()
		look("of all", b, err, n.bisectionOfAll())
	}
	if counted < 200 {
		t.Errorf("only %d looked at", counted)
	}
}

// The half that is tried takes the slowest terminals of the leaf that it has to divide.
func TestHalf(t *testing.T) {
	p := alike([]int{4}, 1)
	p.Terminals[0].Rate, p.Terminals[2].Rate = q("5"), q("7")
	if a, rest := build(t, p).half([]int32{0, 1}); a[0] != 2 || rest[0] != 12 {
		t.Errorf("half: %v and %v", a, rest)
	}
}

// Two switches that are joined to the same others are not as far from all if one is above those and one below.
func TestAboveAndBelow(t *testing.T) {
	var p Parts
	p.add("l", 1, 1, one)
	p.add("s", 2, 0, nil)
	p.add("top1", 3, 1, one)
	p.add("top2", 3, 1, one)
	for _, s := range []string{"l", "top1", "top2"} {
		p.join(s, "s", 1, one)
	}
	hopCounts(t, build(t, p), UpDown, 1, HopCount{3, 2})
}

func TestRelations(t *testing.T) {
	t.Parallel()
	compared := 0
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 4))
		p := anyFabric(r)
		f := build(t, p)
		var from, to []string
		for i, x := range p.Terminals {
			if i%2 == 0 {
				from = append(from, x.Name)
			} else {
				to = append(to, x.Name)
			}
		}

		mixed := Parts{slices.Clone(p.Switches), slices.Clone(p.Terminals), slices.Clone(p.Links)}
		r.Shuffle(len(mixed.Switches), reflect.Swapper(mixed.Switches))
		r.Shuffle(len(mixed.Terminals), reflect.Swapper(mixed.Terminals))
		r.Shuffle(len(mixed.Links), reflect.Swapper(mixed.Links))
		for i, l := range mixed.Links {
			mixed.Links[i].A, mixed.Links[i].B = l.B, l.A
		}
		if a, b := report(f), report(build(t, mixed)); a != b {
			t.Fatalf("seed %d: the order of the parts changes\n%s\nto\n%s", seed, a, b)
		}

		renamed := Parts{slices.Clone(p.Switches), slices.Clone(p.Terminals), slices.Clone(p.Links)}
		other := func(name string) string {
			return fmt.Sprint(len(p.Switches)-slices.IndexFunc(p.Switches, func(s Switch) bool { return s.Name == name }), name)
		}
		for i := range renamed.Switches {
			renamed.Switches[i].Name = other(renamed.Switches[i].Name)
		}
		for i := range renamed.Terminals {
			renamed.Terminals[i].Switch = other(renamed.Terminals[i].Switch)
		}
		for i, l := range renamed.Links {
			renamed.Links[i].A, renamed.Links[i].B = other(l.A), other(l.B)
		}
		for _, w := range []Ways{AnyWay, UpDown} {
			a, _ := f.Throughput(w)
			b, _ := build(t, renamed).Throughput(w)
			if a.High != nil && (a.Low.Cmp(b.Low) != 0 || a.High.Cmp(b.High) != 0) {
				t.Fatalf("seed %d: other names change %v to %v into %v to %v", seed, a.Low, a.High, b.Low, b.High)
			}
		}

		more, scaled := p, Parts{Switches: p.Switches}
		more.Links = slices.Clone(p.Links)
		if a, b := pick(r, p.Switches...), pick(r, p.Switches...); a.Level != b.Level {
			more.join(a.Name, b.Name, 1, q("1/2"))
		}
		for _, x := range p.Terminals {
			x.Rate = new(big.Rat).Mul(x.Rate, q("10/3"))
			scaled.Terminals = append(scaled.Terminals, x)
		}
		for _, l := range p.Links {
			l.Rate = new(big.Rat).Mul(l.Rate, q("10/3"))
			scaled.Links = append(scaled.Links, l)
		}
		g, s := build(t, more), build(t, scaled)
		for _, w := range []Ways{AnyWay, UpDown} {
			l, err := f.Flow(w, from, to)
			if err != nil {
				continue
			}
			compared++
			back, err := f.Flow(w, to, from)
			if err != nil || back.Rate.Cmp(l.Rate) != 0 {
				t.Fatalf("seed %d: %v one way and %v the other, %v", seed, l.Rate, back.Rate, err)
			}
			if m, err := g.Flow(w, from, to); err != nil || m.Rate.Cmp(l.Rate) < 0 {
				t.Fatalf("seed %d: a cable more and %v for %v, %v", seed, m.Rate, l.Rate, err)
			}
			if x, err := s.Flow(w, from, to); err != nil || x.Rate.Cmp(new(big.Rat).Mul(l.Rate, q("10/3"))) != 0 {
				t.Fatalf("seed %d: scaled by 10/3 it is %v for %v, %v", seed, x.Rate, l.Rate, err)
			}
		}
	}
	if compared < 300 {
		t.Errorf("only %d compared", compared)
	}
}

// report is every figure as text.
func report(f *Fabric) string {
	s := fmt.Sprintln(f.Tiers()) + fmt.Sprintln(f.Islands())
	for _, w := range []Ways{AnyWay, UpDown} {
		s += fmt.Sprintln(f.Hops(w)) + fmt.Sprintln(f.Throughput(w)) + fmt.Sprintln(f.Bisection(w))
	}
	s += fmt.Sprintln(f.BisectionOfAll()) + fmt.Sprintln(f.FatTree())
	for _, name := range f.names {
		s += fmt.Sprintln(f.Blocking(name)) + fmt.Sprintln(f.Radix(name))
	}
	return s
}

// Two halls with one cable between them are parted by no leaf and no subtree alone, but by their halves.
func TestHalvesAreCuts(t *testing.T) {
	var halls Parts
	for _, hall := range []string{"a", "b"} {
		p := alike(times(4, 4), 2, 2)
		for i := range p.Switches {
			p.Switches[i].Name = hall + p.Switches[i].Name
		}
		for i := range p.Links {
			p.Links[i].A, p.Links[i].B = hall+p.Links[i].A, hall+p.Links[i].B
		}
		for i := range p.Terminals {
			p.Terminals[i].Name, p.Terminals[i].Switch = hall+p.Terminals[i].Name, hall+p.Terminals[i].Switch
		}
		halls.Switches = append(halls.Switches, p.Switches...)
		halls.Links = append(halls.Links, p.Links...)
		halls.Terminals = append(halls.Terminals, p.Terminals...)
	}
	halls.join("as1", "bs1", 1, one)
	tp, err := build(t, halls).Throughput(AnyWay)
	bracket(t, "two halls", tp.Bracket, err, "1/16") // 16 terminals may send to the others over one cable
	of := slices.Sorted(slices.Values(tp.Cut.Of))
	if !slices.Equal(of, []string{"al1", "al2", "al3", "al4"}) || tp.Cut.Against != nil {
		t.Errorf("the narrowest place: %+v", tp.Cut)
	}

	var ring Parts // of which each half has two cables to the other
	for i := range 40 {
		ring.add(fmt.Sprint(i), 0, 1, one)
		ring.join(fmt.Sprint(i), fmt.Sprint((i+1)%40), 1, one)
	}
	tp, err = build(t, ring).Throughput(AnyWay)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "a ring, at most", tp.High, "1/10")
}

// What the bisection proves of the throughput is never better than what that says itself, also where its halves share a switch.
func TestNoHalfIsNarrower(t *testing.T) {
	t.Parallel()
	shared := 0
	for seed := range uint64(3000) {
		f := build(t, anyFabric(rand.New(rand.NewPCG(seed, 9))))
		for _, w := range []Ways{AnyWay, UpDown} {
			tp, err := f.Throughput(w)
			if err != nil {
				continue
			}
			g, _ := f.graph(w)
			var all []subtree
			if f.levelled() == nil {
				all = f.forest().all
			}
			for _, order := range f.orders(all) {
				a, rest := f.half(order)
				if l := f.between(g, a, rest); l.Share().Cmp(tp.High) < 0 {
					t.Errorf("seed %d, ways %d: at most %v, and two halves have %v", seed, w, tp.High, l.Share())
				}
				if slices.ContainsFunc(order, func(s int32) bool { return a[s] > 0 && rest[s] > 0 }) {
					shared++
				}
			}
		}
	}
	if shared < 100 {
		t.Errorf("only %d halves share a switch", shared)
	}
}
