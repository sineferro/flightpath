// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"errors"
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

// The fat-tree of radix 64 in 3 tiers: 65536 terminals, 5120 switches, and every figure of it.
func TestRadix64(t *testing.T) {
	t.Parallel()
	p := tree3(32, 32, 64, 32, 32, 1)
	f := build(t, p)
	want := []HopCount{{1, 1015808}, {3, 32505856}, {5, 2113929216}}
	hopCounts(t, f, UpDown, 0, want...)
	hopCounts(t, f, AnyWay, 0, want...)
	tp, err := f.Throughput(UpDown)
	bracket(t, "throughput", tp.Bracket, err, "1")
	b, err := f.Bisection(UpDown)
	bracket(t, "bisection", b, err, "32768")
	b, err = f.BisectionOfAll()
	bracket(t, "bisection of all", b, err, "65536")
	flow(t, f, UpDown, []string{"p1l1"}, nil, "32")
	if shape, err := f.FatTree(); err != nil || !shape.Proved {
		t.Errorf("shape: %v, %v", shape, err)
	}
	for _, s := range p.Switches {
		if s.Level == 1 {
			if b, err := f.Blocking(s.Name); err != nil || b.Cmp(one) != 0 {
				t.Fatalf("blocking of %s: %v, %v", s.Name, b, err)
			}
		}
	}
}

// The same with something down: the figures stay exact, and the narrowest place is named.
func TestRadix64Damaged(t *testing.T) {
	t.Parallel()
	cable := func(a, b string) func(Link) bool { return func(l Link) bool { return l.A == a && l.B == b } }
	of := func(s string) func(Link) bool { return func(l Link) bool { return l.A == s || l.B == s } }
	for name, c := range map[string]struct {
		down      []func(Link) bool
		want      string
		bisection string // at least
		cut       []string
	}{
		"leaf to middle":              {[]func(Link) bool{cable("p7l3", "p7m9")}, "31/32", "31744", []string{"p7l3"}},
		"middle to core":              {[]func(Link) bool{cable("p7m9", "m9c5")}, "1023/1024", "32736", nil},
		"two leaves, not one switch":  {[]func(Link) bool{cable("p7l3", "p7m9"), cable("p8l3", "p8m2")}, "15/16", "30720", nil},
		"a middle switch and a cable": {[]func(Link) bool{of("p7m9"), cable("p7l3", "p7m8")}, "15/16", "30720", []string{"p7l3"}},
		"a core":                      {[]func(Link) bool{of("m9c5")}, "1023/1024", "32736", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := tree3(32, 32, 64, 32, 32, 1)
			for i, l := range p.Links {
				p.Links[i].Down = slices.ContainsFunc(c.down, func(is func(Link) bool) bool { return is(l) })
			}
			f := build(t, p)
			tp, err := f.Throughput(UpDown)
			bracket(t, "throughput", tp.Bracket, err, c.want)
			if c.cut != nil && !slices.Equal(tp.Cut.Of, c.cut) {
				t.Errorf("the narrowest place: %v", tp.Cut.Of)
			}
			b, err := f.Bisection(UpDown)
			if err != nil {
				t.Fatal(err)
			}
			same(t, "bisection at least", b.Low, c.bisection)
		})
	}
}

// A leaf without cables cuts off its terminals, and is no matter without them.
func TestRadix64DeadLeaf(t *testing.T) {
	t.Parallel()
	p := tree3(32, 32, 64, 32, 32, 1)
	for i, l := range p.Links {
		p.Links[i].Down = l.A == "p7l3"
	}
	if _, err := build(t, p).Throughput(UpDown); !errors.Is(err, ErrCutOff) {
		t.Errorf("a leaf cut off: %v", err)
	}
	for i, x := range p.Terminals {
		p.Terminals[i].Down = x.Switch == "p7l3"
	}
	tp, err := build(t, p).Throughput(UpDown)
	bracket(t, "throughput without its terminals", tp.Bracket, err, "1")
}

// What is unkind but within the bounds of New is given up after so much work, and says so.
func TestBoundedWork(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 5))
	odd := func() *big.Rat { return big.NewRat(1+r.Int64N(1<<40), 1) }
	unlike := alike(times(60, 1), times(20, 1)...) // every cable with a rate of its own
	for i := range unlike.Links {
		unlike.Links[i].Rate = odd()
	}
	for i := range unlike.Terminals {
		unlike.Terminals[i].Rate = odd()
	}
	mesh := func(switches, cables int) (p Parts) { // without levels
		for i := range switches {
			p.add(fmt.Sprint(i), 0, 1, one)
		}
		for i := range switches {
			for range cables {
				if j := r.IntN(switches); i != j {
					p.join(fmt.Sprint(i), fmt.Sprint(j), 1, one)
				}
			}
		}
		return p
	}
	for name, c := range map[string]struct {
		p      Parts
		spread bool
		ways   error
	}{
		"like rates":     {alike(times(60, 1), times(20, 1)...), true, nil},
		"unlike rates":   {unlike, false, nil},
		"a mesh":         {mesh(1000, 4), false, nil},
		"a mesh of many": {mesh(9000, 10), false, ErrSize},
		"a dragonfly":    {dragonfly(4, 8, 4, 33), true, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := build(t, c.p)
			g, err := f.graph(AnyWay)
			if err != nil {
				t.Fatal(err)
			}
			if load := f.spread(g, f.active()); (load != nil) != c.spread || g.work > spreadWork+spreadWork/8 {
				t.Errorf("a spread: %v after work of %d", load, g.work)
			}
			if _, err := f.Hops(AnyWay); !errors.Is(err, c.ways) {
				t.Errorf("hops: %v, want %v", err, c.ways)
			}
			if c.ways != nil && g.work > 0 {
				t.Errorf("a spread that is given up after work of %d", g.work)
			}
			b, _, err := f.carried(g)
			if err != nil || (b.Low == nil) != (b.LowBy == TooLarge) || b.Low == nil && c.spread {
				t.Errorf("the throughput from below: %+v, %v", b, err)
			}
		})
	}
	// Pairs of a leaf and a spine: up and down it cannot be told what is cut off, and there is no lower bound.
	var pieces Parts
	for i := range 12000 {
		pieces.add(fmt.Sprint("l", i), 1, 1, one)
		pieces.add(fmt.Sprint("s", i), 2, 0, nil)
		pieces.join(fmt.Sprint("l", i), fmt.Sprint("s", i), 1, one)
	}
	apart := build(t, pieces)
	if _, err := apart.Throughput(UpDown); !errors.Is(err, ErrSize) {
		t.Errorf("throughput of too many pieces: %v", err)
	}
	if b, err := apart.Bisection(UpDown); err != nil || b.Low != nil || b.LowBy != TooLarge {
		t.Errorf("bisection of too many pieces: %+v, %v", b, err)
	}
	// Each core is joined to all switches of each pod, so that a tree looks at far more cables than it takes.
	p := tree3(1, 8, 4, 8, 1, 1)
	for pod := range 4 {
		for m := range 8 {
			for c := range 8 {
				if c != m {
					p.join(fmt.Sprintf("p%dm%d", pod+1, m+1), fmt.Sprintf("m%dc1", c+1), 1, one)
				}
			}
		}
	}
	f := build(t, p)
	g, _ := f.graph(UpDown)
	if low := f.packed(g, f.forest()); low.Cmp(one) != 0 || g.work > 1<<17 {
		t.Errorf("trees: %v after work of %d", low, g.work)
	}
	// Two pods with nine levels of eight switches, each level joined to the next in full and narrow at the leaves: there are 8^8
	// ways down from a switch at the top of a pod.
	var deep Parts
	name := func(pod, level, i int) string { return fmt.Sprintf("p%dv%ds%d", pod, level, i) }
	deep.add("top", 10, 0, nil)
	for pod := range 2 {
		for i := range 8 {
			deep.add(name(pod, 1, i), 1, 1, one)
			deep.join(name(pod, 9, i), "top", 1, one)
			for level := 2; level <= 9; level++ {
				deep.add(name(pod, level, i), level, 0, nil)
				for j := range 8 {
					rate := one
					if level == 2 {
						rate = q("1/100")
					}
					deep.join(name(pod, level-1, j), name(pod, level, i), 1, rate)
				}
			}
		}
	}
	f = build(t, deep)
	g, _ = f.graph(UpDown)
	if low := f.packed(g, f.forest()); low.Cmp(q("2/25")) != 0 || g.work > 1<<17 {
		t.Errorf("trees of many levels: %v after work of %d", low, g.work)
	}
}

// Switches in a ring that are told as two levels would need a cable from each leaf to each spine. Where those are more cables
// than a network may have, there is no repair, and nobody waits for one.
func TestNoRepairPastTheMostCables(t *testing.T) {
	t.Parallel()
	// A ring of 3000 would need 2250000 cables. A much larger one takes all memory where nothing refuses it.
	for n, want := range map[int]bool{200: true, 3000: false} {
		var p Parts
		for i := range n {
			p.add(fmt.Sprint(i), 1+i%2, 1-i%2, one)
			p.join(fmt.Sprint(i), fmt.Sprint((i+1)%n), 1, one)
		}
		if r, ok := build(t, p).Repair(0, 1); ok != want || ok != (r.Changes() > 0) {
			t.Errorf("a ring of %d: %d changes, %t", n, r.Changes(), ok)
		}
	}
}
