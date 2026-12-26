// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"testing"
)

// Every value here was worked out by hand.

func same(t *testing.T, what string, got *big.Rat, want string) {
	t.Helper()
	if got == nil || got.Cmp(q(want)) != 0 {
		t.Errorf("%s: %v, want %s", what, got, want)
	}
}

// bracket wants "x" for an exact figure and "x..y" for bounds that hold x..y between them and are not equal.
func bracket(t *testing.T, what string, b Bracket, err error, want string) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v", what, err)
		return
	}
	low, high, open := strings.Cut(want, "..")
	if !open {
		if x, exact := b.Exact(); !exact || x.Cmp(q(want)) != 0 {
			t.Errorf("%s: %v to %v, want %s", what, b.Low, b.High, want)
		}
	} else if x, exact := b.Exact(); exact || x != nil || b.Low == nil || b.Low.Cmp(q(low)) > 0 || b.High.Cmp(q(high)) < 0 {
		t.Errorf("%s: %v to %v, want bounds around %s", what, b.Low, b.High, want)
	}
}

func hopCounts(t *testing.T, f *Fabric, w Ways, cutOff int64, want ...HopCount) {
	t.Helper()
	if h, err := f.Hops(w); err != nil || !slices.Equal(h.Pairs, want) || h.CutOff != cutOff {
		t.Errorf("hops: %+v, %v, want %+v and %d cut off", h, err, want, cutOff)
	}
}

func flow(t *testing.T, f *Fabric, w Ways, from, to []string, want string) {
	t.Helper()
	a := at(f, from...)
	b := rest(f, a)
	if to != nil {
		b = at(f, to...)
	}
	l, err := f.Flow(w, a, b)
	if err != nil {
		t.Fatal(err)
	}
	same(t, fmt.Sprintf("flow %v to %v, ways %d", from, to, w), l.Rate, want)
}

// figures are those of a fabric with levels, as strings: "" for not looked at.
type figures struct {
	throughput, bisection, ofAll string
	leaves                       string // the blocking factors by terminals attached
}

func TestTrees(t *testing.T) {
	mixed := leafSpine([]int{0, 0, 0}, [][]int{{0, 0}, {0, 0}, {0, 0}})
	for i, rates := range [][]string{{"2", "2", "2", "2", "4", "4"}, {"4", "4", "4", "4"}, {"4", "4", "4", "4"}} {
		for j, r := range rates {
			mixed.terminal(fmt.Sprint(i, j), fmt.Sprintf("l%d", i+1), q(r))
		}
		for _, s := range []string{"s1", "s2"} {
			mixed.join(fmt.Sprintf("l%d", i+1), s, []int{1, 2, 2}[i], q([]string{"8", "4", "2"}[i]))
		}
	}
	trunkDown := alike(times(4, 4), 2, 2)
	trunkDown.Links[0].Down = true
	spineDown := alike(times(4, 4), 1, 1, 1, 1)
	for i := range spineDown.Links {
		spineDown.Links[i].Down = spineDown.Links[i].B == "s2"
	}
	big := alike(times(64, 32), times(32, 1)...)
	for i := range big.Links {
		big.Links[i].Down = big.Links[i].B == "s9"
	}
	for name, c := range map[string]struct {
		parts Parts
		want  figures
	}{
		"radix 64, 2 tiers":         {alike(times(64, 32), times(32, 1)...), figures{"1", "1024", "2048", "1"}},
		"one spine of them down":    {big, figures{"31/32", "992", "1984", "32/31"}},
		"radix 40":                  {alike(times(40, 20), times(20, 1)...), figures{"1", "400", "800", "1"}},
		"2:1 of radix 36":           {alike(times(36, 24), times(12, 1)...), figures{"1/2", "216", "432", "2"}},
		"3:1 of radix 40":           {alike(times(40, 30), times(10, 1)...), figures{"1/3", "200", "400", "3"}},
		"2:1 and again":             {tree3(4, 2, 2, 2, 1, 1), figures{"1/4", "2", "4", "2"}},
		"leaves 1:2, then 2:1":      {tree3(2, 2, 2, 4, 1, 1), figures{"1", "4", "8", "1/2"}},
		"leaves 2:1, then 1:2":      {tree3(4, 2, 2, 2, 4, 1), figures{"1/2", "4", "", "2"}},
		"3 leaves":                  {alike(times(3, 4), 1, 1), figures{"1/2", "4", "10", "2"}},
		"leaves that differ":        {alike([]int{2, 4, 6}, 2, 2), figures{"2/3", "4", "12", "1/2 1 3/2"}},
		"one spine of 4 down":       {spineDown, figures{"3/4", "6", "", "4/3"}},
		"partly filled, 1:1":        {alike([]int{4, 4, 3, 0}, 1, 1, 1, 1), figures{"1", "5", "", "1 1 3/4 0"}},
		"partly filled, 2:1":        {alike([]int{4, 4, 2, 0}, 1, 1), figures{"1/2", "3", "10", "2 2 1 0"}},
		"trunks":                    {alike(times(4, 4), 2, 2), figures{"1", "8", "16", "1"}},
		"without the trunks":        {alike(times(4, 4), 1, 1), figures{"1/2", "4", "8", "2"}},
		"a member of one down":      {trunkDown, figures{"", "7..7", "", "4/3 1 1 1"}},
		"5 leaves on 3 spines":      {alike(times(5, 4), 1, 1, 1), figures{"3/4", "8", "20", "4/3"}},
		"1:2":                       {alike(times(4, 2), 1, 1, 1, 1), figures{"1", "4", "16", "1/2"}},
		"spines of unlike capacity": {alike(times(4, 3), 2, 1), figures{"1", "6", "", "1"}},
		"trunks that do not come even": {leafSpine(times(3, 3),
			[][]int{{2, 1}, {1, 2}, {2, 1}}), figures{"2/3", "4..4", "", "1"}},
		"all uplinks on one spine": {leafSpine(times(4, 4),
			[][]int{{4, 0, 0, 0}, {1, 1, 1, 1}, {1, 1, 1, 1}, {1, 1, 1, 1}}), figures{"1/4", "5..5", "", "1"}},
		"mixed rates": {mixed, figures{"1/2", "14..14", "", "1 1 2"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := build(t, c.parts)
			for _, w := range []Ways{AnyWay, UpDown} {
				if c.want.throughput != "" && (w == UpDown || !strings.Contains(c.want.bisection, "..")) {
					b, err := f.Throughput(w)
					bracket(t, "throughput", b.Bracket, err, c.want.throughput)
				}
				b, err := f.Bisection(w)
				if want, _, open := strings.Cut(c.want.bisection, ".."); !open {
					bracket(t, "bisection", b, err, want)
				} else if err != nil || b.Low.Cmp(q(want)) > 0 || b.High.Cmp(q(want)) < 0 {
					t.Errorf("bisection: %v to %v, %v, want bounds around %s", b.Low, b.High, err, want)
				}
			}
			if c.want.ofAll != "" {
				b, err := f.BisectionOfAll()
				bracket(t, "bisection of all", b, err, c.want.ofAll)
			}
			factors := strings.Fields(c.want.leaves)
			i := 0
			for _, s := range c.parts.Switches {
				if s.Level == 1 {
					b, err := f.Blocking(s.Name)
					if err != nil {
						t.Fatal(err)
					}
					same(t, "blocking of "+s.Name, b, factors[min(i, len(factors)-1)])
					i++
				}
			}
		})
	}
}

func TestFlowsInTrees(t *testing.T) {
	pruned := build(t, tree3(4, 2, 2, 2, 1, 1))
	flow(t, pruned, UpDown, []string{"p1l1"}, nil, "2")
	flow(t, pruned, UpDown, []string{"p1l1", "p1l2"}, nil, "2")
	hopCounts(t, pruned, UpDown, 0, HopCount{1, 24}, HopCount{3, 32}, HopCount{5, 64})
	narrow := build(t, tree3(4, 2, 2, 2, 4, 1))
	flow(t, narrow, UpDown, []string{"p1l1", "p1l2"}, nil, "4")

	differ := build(t, alike([]int{2, 4, 6}, 2, 2))
	for leaf, want := range map[string]string{"l1": "2", "l2": "4", "l3": "4"} {
		flow(t, differ, UpDown, []string{leaf}, nil, want)
	}

	oneSpine := build(t, leafSpine(times(4, 4), [][]int{{4, 0, 0, 0}, {1, 1, 1, 1}, {1, 1, 1, 1}, {1, 1, 1, 1}}))
	flow(t, oneSpine, UpDown, []string{"l1"}, nil, "3")
	flow(t, oneSpine, UpDown, []string{"l1"}, []string{"l2"}, "1")
	flow(t, oneSpine, AnyWay, []string{"l1"}, []string{"l2"}, "3")
	flow(t, oneSpine, UpDown, []string{"l2"}, []string{"l3"}, "4")
	if tp, err := oneSpine.Throughput(UpDown); err != nil || !slices.Equal(tp.Cut.Of, []string{"l1"}) ||
		!slices.Equal(tp.Cut.Against, []string{"l2"}) || tp.Cut.Flow.Rate.Cmp(one) != 0 {
		t.Errorf("the narrowest place: %+v, %v", tp.Cut, err)
	}

	uneven := build(t, leafSpine(times(3, 3), [][]int{{2, 1}, {1, 2}, {2, 1}}))
	for _, leaf := range []string{"l1", "l2", "l3"} {
		flow(t, uneven, UpDown, []string{leaf}, nil, "3")
	}
	flow(t, uneven, UpDown, []string{"l1"}, []string{"l2"}, "2")
	flow(t, uneven, AnyWay, []string{"l1"}, []string{"l2"}, "3")
	flow(t, uneven, UpDown, []string{"l1"}, []string{"l3"}, "3")
	// 2/3 of 4 terminals is 8/3, and a flow is a whole number of cables.
	b, err := uneven.Bisection(UpDown)
	if err != nil {
		t.Fatal(err)
	}
	same(t, "bisection at least", b.Low, "3")
}

// An empty leaf is no place to turn at, and a spine with a terminal is still a spine: the levels are told.
func TestLevelsAreTold(t *testing.T) {
	p := leafSpine([]int{4, 4, 4, 4, 0}, [][]int{{4, 0, 0, 0}, {1, 1, 1, 1}, {1, 1, 1, 1}, {1, 1, 1, 1}, {1, 1, 1, 1}})
	flow(t, build(t, p), UpDown, []string{"l1"}, []string{"l2"}, "1")
	managed := alike(times(3, 2), 1, 1)
	managed.Terminals = append(managed.Terminals, Terminal{Name: "manager", Switch: "s1", Rate: one})
	flow(t, build(t, managed), UpDown, []string{"l1"}, []string{"l2"}, "2")
}

func TestInTwoPieces(t *testing.T) {
	f := build(t, leafSpine(times(4, 2), [][]int{{1, 1, 0, 0}, {1, 1, 0, 0}, {0, 0, 1, 1}, {0, 0, 1, 1}}))
	flow(t, f, UpDown, []string{"l1"}, nil, "2")
	flow(t, f, UpDown, []string{"l1"}, []string{"l3"}, "0")
	hopCounts(t, f, UpDown, 16, HopCount{1, 4}, HopCount{3, 8})
	for _, w := range []Ways{AnyWay, UpDown} {
		if _, err := f.Throughput(w); !errors.Is(err, ErrCutOff) {
			t.Errorf("throughput: %v", err)
		}
		b, err := f.Bisection(w)
		bracket(t, "bisection", b, err, "0")
	}
	if i := f.Islands(); len(i) != 2 || len(i[0]) != 4 || len(i[1]) != 4 || i[0][0] != "l1-t0" {
		t.Errorf("islands: %v", i)
	}
	if h, _ := f.Hops(AnyWay); h.CutOff != 16 {
		t.Errorf("%d pairs cut off", h.CutOff)
	} else if _, err := h.Largest(); !errors.Is(err, ErrCutOff) {
		t.Errorf("the largest hop count: %v", err)
	}
}

func TestJoinedButNotUpAndDown(t *testing.T) {
	f := build(t, leafSpine(times(3, 1), [][]int{{1, 0}, {0, 1}, {1, 1}}))
	flow(t, f, AnyWay, []string{"l1"}, []string{"l2"}, "1")
	flow(t, f, UpDown, []string{"l1"}, []string{"l2"}, "0")
	hopCounts(t, f, AnyWay, 0, HopCount{3, 2}, HopCount{5, 1})
	hopCounts(t, f, UpDown, 1, HopCount{3, 2})
	if len(f.Islands()) != 1 {
		t.Errorf("islands: %v", f.Islands())
	}
	if _, err := f.Throughput(UpDown); !errors.Is(err, ErrCutOff) {
		t.Errorf("throughput: %v", err)
	}
}

func TestDragonflies(t *testing.T) {
	small := build(t, dragonfly(1, 3, 1, 4))
	hopCounts(t, small, AnyWay, 0, HopCount{2, 18}, HopCount{3, 24}, HopCount{4, 24})
	flow(t, small, AnyWay, []string{"g0r0", "g0r1", "g0r2"}, nil, "3")
	flow(t, small, AnyWay, []string{"g0r0", "g0r1", "g0r2"}, []string{"g1r0", "g1r1", "g1r2"}, "3")
	b, err := small.Bisection(AnyWay)
	bracket(t, "bisection", b, err, "4..4")
	b, err = small.BisectionOfAll()
	bracket(t, "bisection of all", b, err, "8..8")
	tp, err := small.Throughput(AnyWay)
	bracket(t, "throughput", tp.Bracket, err, "2/3..2/3")
	if _, err := small.Flow(UpDown, at(small, "g0r0"), at(small, "g0r1")); !errors.Is(err, ErrLevels) {
		t.Errorf("up and down in a dragonfly: %v", err)
	}
	if _, err := small.Blocking("g0r0"); !errors.Is(err, ErrNoUplink) {
		t.Errorf("a blocking factor in a dragonfly: %v", err)
	}
	balanced := build(t, dragonfly(2, 4, 2, 9))
	group := []string{"g0r0", "g0r1", "g0r2", "g0r3"}
	flow(t, balanced, AnyWay, group, nil, "8")
	flow(t, balanced, AnyWay, group, []string{"g3r0", "g3r1", "g3r2", "g3r3"}, "8")
	b, err = balanced.Bisection(AnyWay)
	bracket(t, "bisection", b, err, "20..20")

	var petersen Parts
	for i := range 5 {
		petersen.add(fmt.Sprint("a", i), 1, 1, one)
		petersen.add(fmt.Sprint("b", i), 1, 1, one)
	}
	for i := range 5 {
		petersen.join(fmt.Sprint("a", i), fmt.Sprint("b", i), 1, one)
		petersen.join(fmt.Sprint("a", i), fmt.Sprint("a", (i+1)%5), 1, one)
		petersen.join(fmt.Sprint("b", i), fmt.Sprint("b", (i+2)%5), 1, one)
	}
	f := build(t, petersen)
	hopCounts(t, f, AnyWay, 0, HopCount{2, 15}, HopCount{3, 30})
	if h, _ := f.Hops(AnyWay); true {
		if n, err := h.Largest(); n != 3 || err != nil {
			t.Errorf("largest: %d, %v", n, err)
		}
	}
}

// Leaves of 2 and spines of 2 global cables, 5 groups: Dragonfly+ has cables between spines.
func TestDragonflyPlus(t *testing.T) {
	var p Parts
	for g := range 5 {
		for i := range 2 {
			p.add(fmt.Sprintf("g%dl%d", g, i), 1, 2, one)
			p.add(fmt.Sprintf("g%ds%d", g, i), 2, 0, nil)
		}
		for i := range 4 {
			p.join(fmt.Sprintf("g%dl%d", g, i/2), fmt.Sprintf("g%ds%d", g, i%2), 1, one)
		}
	}
	for g := range 5 {
		for k := range 4 {
			if to := (g + k + 1) % 5; g < to {
				p.join(fmt.Sprintf("g%ds%d", g, k/2), fmt.Sprintf("g%ds%d", to, (3-k)/2), 1, one)
			}
		}
	}
	f := build(t, p)
	hopCounts(t, f, AnyWay, 0, HopCount{1, 10}, HopCount{3, 20}, HopCount{4, 160})
	flow(t, f, AnyWay, []string{"g0l0", "g0l1"}, nil, "4")
	if n, err := f.Tiers(); n != 2 || err != nil {
		t.Errorf("tiers: %d, %v", n, err)
	}
}

// A cable from leaf to leaf leaves no up and down, and the capacity by any way is what it was.
func TestCableBetweenLeaves(t *testing.T) {
	p := alike(times(2, 2), 1, 1)
	flow(t, build(t, p), AnyWay, []string{"l1"}, []string{"l2"}, "2")
	p.join("l1", "l2", 1, one)
	p.Links[len(p.Links)-1].Down = true // a failure does not make the figure exist
	f := build(t, p)
	flow(t, f, AnyWay, []string{"l1"}, []string{"l2"}, "2")
	for what, err := range map[string]error{
		"hops": second(f.Hops(UpDown)), "throughput": second(f.Throughput(UpDown)), "bisection": second(f.Bisection(UpDown)),
		"shape": second(f.FatTree()),
	} {
		if !errors.Is(err, ErrLevels) || !strings.Contains(err.Error(), `"l1" and "l2"`) {
			t.Errorf("%s: %v", what, err)
		}
	}
	if b, err := f.BisectionOfAll(); err != nil || b.High.Cmp(q("4")) < 0 {
		t.Errorf("bisection of all: %+v, %v", b, err)
	}
}

// Uneven leaves can send more by way of a third one, so a figure that is exact up and then down is no limit for every routing:
// here l1 reaches l2 and l3 by the one spine that they share, and l2 and l3 share another.
func TestAnyWayIsMore(t *testing.T) {
	p := leafSpine(times(3, 2), [][]int{{2, 0}, {1, 1}, {1, 1}})
	f := build(t, p)
	b, err := f.Throughput(UpDown)
	bracket(t, "up and then down", b.Bracket, err, "1/2")
	same(t, "by any way", newNaive(p).worst(AnyWay), "3/4")
	b, err = f.Throughput(AnyWay)
	bracket(t, "bounds by any way", b.Bracket, err, "3/4..3/4")
}

func second[T any](_ T, err error) error { return err }

// By hand: a and b have all four terminals, and the two that go to the other half are those of b.
func TestSlowestTerminalsMove(t *testing.T) {
	p := Parts{}
	p.add("a", 1, 2, q("5"))
	p.add("b", 1, 2, one)
	p.add("c", 1, 0, one)
	p.add("d", 1, 0, one)
	p.join("b", "c", 1, one)
	f := build(t, p)
	if got := f.halved([]int32{0, 1, 2, 3}); got != 1+1+1 {
		t.Errorf("%d, and not the cable and the two slow terminals", got)
	}
}
