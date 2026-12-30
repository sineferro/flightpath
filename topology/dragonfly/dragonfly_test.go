// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"errors"
	"fmt"
	"math/bits"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// What does not fit is named with the groups told. They are found only if all cables are there.
func TestMisfits(t *testing.T) {
	remove := func(a, b string) func(*parts) { return func(x *parts) { without(&x.p, a, b) } }
	add := func(a, b string) func(*parts) {
		return func(x *parts) { x.p.Links = append(x.p.Links, link(a, b, 1, one)...) }
	}
	big, small, spined := of(classic(2, 6, 2, 13)), of(classic(2, 6, 2, 4)), of(plus(2, 3, 3, 2, 7))
	for name, c := range map[string]struct {
		from        parts
		do          []func(*parts)
		found       bool
		least, most int
		want        []topology.Misfit
	}{
		"whole": {big, nil, true, 1, 1, nil},
		"a local cable missing": {big, []func(*parts){remove("g3r1", "g3r4")}, false, 1, 1,
			[]topology.Misfit{{Switch: "g3r1", To: "g3r4", Why: OtherTrunk, Want: 1}}},
		"a pair of groups without a cable": {big, []func(*parts){remove("g0r0", "g1r5")}, false, 0, 1, []topology.Misfit{
			{Switch: "g0r0", Why: OtherGlobal, Have: 1, Want: 2}, {Switch: "g1r5", Why: OtherGlobal, Have: 1, Want: 2},
			{Switch: "g0r0", To: "g1r0", Why: NotJoined, Want: 1}}},
		"a global cable in the wrong group": {big, []func(*parts){remove("g0r0", "g1r5"), add("g0r0", "g2r5")}, false, 0, 2,
			[]topology.Misfit{{Switch: "g1r5", Why: OtherGlobal, Have: 1, Want: 2}, {Switch: "g2r5", Why: OtherGlobal,
				Have: 3, Want: 2},
				{Switch: "g0r0", To: "g1r0", Why: NotJoined, Want: 1}, {Switch: "g0r0", To: "g2r0", Why: Uneven, Have: 2,
					Want: 1}}},
		"a router moved to another group": {small, []func(*parts){func(x *parts) { x.told["g0r5"] = "g1" }}, true, 2, 9, nil},
		"a spine without a leaf": {spined, []func(*parts){remove("g2l1", "g2s1")}, false, 1, 1,
			[]topology.Misfit{{Switch: "g2l1", To: "g2s1", Why: OtherTrunk, Want: 1}}},
		"a cable between leaves": {spined, []func(*parts){add("g2l1", "g2l2")}, false, 1, 1,
			[]topology.Misfit{{Switch: "g2l1", To: "g2l2", Why: NoPlace, Have: 1}}},
		"a leaf cabled to another group": {spined, []func(*parts){add("g2l1", "g3s2")}, false, 1, 1,
			[]topology.Misfit{{Switch: "g2l1", To: "g3s2", Why: NoPlace, Have: 1}}},
		"a terminal on a spine": {spined, []func(*parts){func(x *parts) {
			x.p.Terminals = append(x.p.Terminals,
				hosts("g1s1", 1)...)
		}},
			false, 1, 1, []topology.Misfit{{Switch: "g1s1", To: "g1s1-t0", Why: topology.AboveLeaves, Have: 2, Want: 1}}},
		"two cables in place of one": {big, []func(*parts){add("g3r1", "g3r4")}, false, 1, 1,
			[]topology.Misfit{{Switch: "g3r1", To: "g3r4", Why: OtherTrunk, Have: 2, Want: 1}}},
		"another rate": {big, []func(*parts){func(x *parts) {
			i := slices.IndexFunc(x.p.Links, func(l topology.Link) bool { return l.A == "g3r1" && l.B == "g3r4" })
			x.p.Links[i].Rate = q("2")
		}}, false, 1, 1, []topology.Misfit{{Switch: "g3r1", To: "g3r4", Why: OtherRate, Have: 1}}},
		"a switch too many": {spined, []func(*parts){func(x *parts) {
			x.p.Switches, x.told["g5s3"] = append(x.p.Switches, topology.Switch{Name: "g5s3", Level: 2}), "g5"
			for _, l := range []string{"g5l0", "g5l1", "g5l2"} {
				add(l, "g5s3")(x)
			}
		}}, false, 1, 1, []topology.Misfit{{Switch: "g5s3", Why: OtherGlobal, Want: 2}, {Switch: "g5l0", Why: OtherSpines,
			Have: 4, Want: 3}}},
	} {
		t.Run(name, func(t *testing.T) {
			x := parts{c.from.p, map[string]string{}}
			for s, g := range c.from.told {
				x.told[s] = g
			}
			x.p.Links, x.p.Switches = slices.Clone(x.p.Links), slices.Clone(x.p.Switches)
			for _, do := range c.do {
				do(&x)
			}
			d := read(t, x.p, x.told)
			if c.want != nil && !reflect.DeepEqual(d.Misfits, c.want) || d.Whole() != (len(c.do) == 0) {
				t.Errorf("does not fit: %+v", d.Misfits)
			}
			if d.Least != c.least || d.Most != c.most {
				t.Errorf("from %d to %d cables between two groups", d.Least, d.Most)
			}
			f, err := Read(x.p, nil)
			if !c.found {
				if !errors.Is(err, topology.ErrNotTold) {
					t.Errorf("found %+v, %v", f, err)
				}
			} else if x := read(t, c.from.p, c.from.told); err != nil || !f.Found || !reflect.DeepEqual(f.Groups, x.Groups) {
				t.Errorf("found %+v, %v", f, err)
			}
		})
	}
	x := big
	x.told = map[string]string{}
	for s, g := range big.told {
		x.told[s] = g
	}
	x.told["g0r5"] = "g1"
	for _, want := range []topology.Misfit{{Switch: "g0r0", Why: OtherRouters, Have: 5, Want: 6}, {Switch: "g0r5",
		Why: OtherRouters, Have: 7, Want: 6}} {
		if d := read(t, x.p, x.told); !slices.Contains(d.Misfits, want) {
			t.Errorf("no %+v", want)
		}
	}
}

// What is down is a part of the shape and not of the figures. The way round what is missing has the lower bound still.
func TestDown(t *testing.T) {
	// One of the 36 global cables of the one with 72 terminals: 7 groups have ways between the two, each of 1/7.
	x := of(classic(2, 4, 2, 9))
	fell(&x.p, "g0r0", "g1r3")
	d := read(t, x.p, nil)
	if !d.Whole() || d.Least != 1 {
		t.Errorf("does not fit: %+v", d.Misfits)
	}
	// In units of 1/72, a phase puts 2 x 2 + 2 x 2 x 2 x 8 = 68 on a local cable, and in the 7 other groups 64/7 more where
	// what
	// goes between the two passes. That is 540/7, and 72 / (2 x 540/7) = 7/15.
	low, err := d.twoPhase()
	if err != nil || low.Cmp(q("7/15")) != 0 {
		t.Errorf("a global cable down: %v, %v", low, err)
	}
	pair, err := d.Pair()
	bracket(t, "the pair without its cable", pair.Minimal, err, "0")
	if !slices.Equal(pair.From, []string{"g0r0"}) || !slices.Equal(pair.To, []string{"g1r0"}) {
		t.Errorf("the pair %v and %v", pair.From, pair.To)
	}
	if h, err := d.Hops(); err != nil || h.CutOff != 64 {
		t.Errorf("minimal ways: %+v, %v", h, err)
	}
	b, err := d.Blocking()
	if err != nil || b.Global.Cmp(q("8/7")) != 0 || b.GlobalAt != "g0r0" {
		t.Errorf("blocking %+v, %v", b, err)
	}
	if len(pair.CutOff) > 0 {
		t.Errorf("cut off: %v", pair.CutOff)
	}
	// A router with no way out.
	for _, l := range x.p.Links {
		if l.A == "g4r2" || l.B == "g4r2" {
			fell(&x.p, l.A, l.B)
		}
	}
	d = read(t, x.p, nil)
	if _, err := d.Throughput(); !errors.Is(err, topology.ErrCutOff) {
		t.Errorf("throughput of what is cut off: %v", err)
	}
	all, err := d.Neighbours()
	bracket(t, "all groups but for one router", all.Minimal, err, "0") // the cable from g0 to g1 is down still
	if !slices.Equal(all.CutOff, []string{"g4r0"}) || len(all.From) != 9 {
		t.Errorf("cut off: %v, and %v send", all.CutOff, all.From)
	}
	if b, err := d.Bisection(); err != nil || b.Low.Sign() != 0 {
		t.Errorf("bisection of what is cut off: %+v, %v", b, err)
	}
	if _, err := d.Blocking(); !errors.Is(err, topology.ErrNoUplink) {
		t.Errorf("blocking of what is cut off: %v", err)
	}
	if _, err := d.Hops(); !errors.Is(err, topology.ErrInput) {
		t.Errorf("minimal ways of what is cut off: %v", err)
	}
	if is := d.Fabric.Islands(); len(is) != 2 || !slices.Equal(is[1], []string{"g4r2-t0", "g4r2-t1"}) {
		t.Errorf("%d islands", len(is))
	}
	// With a terminal on a spine the ways are others.
	z := of(plus(1, 3, 2, 1, 3))
	z.p.Terminals = append(z.p.Terminals, hosts("g0s0", 1)...)
	if h, err := read(t, z.p, z.told).Hops(); !errors.Is(err, topology.ErrInput) {
		t.Errorf("minimal ways with a terminal on a spine: %+v, %v", h, err)
	}
	z = of(plus(1, 3, 2, 1, 3))
	z.p.Links = append(z.p.Links, link("g0l0", "g1s0", 1, one)...)
	if h, err := read(t, z.p, z.told).Hops(); !errors.Is(err, topology.ErrInput) {
		t.Errorf("minimal ways with a leaf cabled to another group: %+v, %v", h, err)
	}
	// A leaf without a cable to one spine sends by the other, and what is for the first goes round by a leaf.
	y := of(plus(1, 3, 2, 1, 3))
	fell(&y.p, "g0l0", "g0s0")
	d = read(t, y.p, nil)
	if h, err := d.Hops(); !errors.Is(err, topology.ErrInput) {
		t.Errorf("minimal ways with a cable of a leaf down: %+v, %v", h, err)
	}
	if low, err := d.twoPhase(); err != nil || low.Sign() <= 0 || low.Cmp(one) >= 0 {
		t.Errorf("a cable of a leaf down: %v, %v", low, err)
	}
}

// One group without a cable to the others takes away the throughput, and not what the others have.
func TestGroupCutOff(t *testing.T) {
	x := of(classic(2, 4, 2, 9))
	for i, l := range x.p.Links {
		x.p.Links[i].Down = x.told[l.A] != x.told[l.B] && x.told[l.A] == "g0"
	}
	d := read(t, x.p, x.told)
	pair, err := d.Pair()
	bracket(t, "a pair of the others", pair.Minimal, err, "1/8")
	all, err := d.Neighbours()
	bracket(t, "all others", all.Minimal, err, "1/8")
	// 8 groups of 8, with 28 cables between them, of which 8 lead on: (56 + 8) / (2 x 64).
	if all.Any.High.Cmp(q("1/2")) != 0 || all.Any.Low.Sign() <= 0 || len(all.From) != 8 {
		t.Errorf("all others: %+v", all)
	}
	for _, p := range []Pattern{pair, all} {
		if !slices.Equal(p.CutOff, []string{"g0r0"}) || slices.Contains(append(p.From, p.To...), "g0r0") {
			t.Errorf("%v cut off, and %v to %v", p.CutOff, p.From, p.To)
		}
	}
	for i, l := range x.p.Links {
		x.p.Links[i].Down = x.told[l.A] != x.told[l.B]
	}
	if _, err := read(t, x.p, x.told).Pair(); !errors.Is(err, topology.ErrCutOff) {
		t.Errorf("no two groups joined: %v", err)
	}
}

// divisions are all by which a fabric of routers is Whole: groups of one size, the routers of each joined to all others of it,
// and as many cables between each two. One whose pairs of groups have unlike numbers can be Whole too, and is left out here.
func divisions(t *testing.T, x parts) (all [][][]string) {
	index, n := map[string]int{}, len(x.p.Switches)
	for i, s := range x.p.Switches {
		index[s.Name] = i
	}
	cables := grid[int](n)
	for _, l := range x.p.Links {
		cables[index[l.A]][index[l.B]]++
		cables[index[l.B]][index[l.A]]++
	}
	var fill func(size int, groups [][]int, used int)
	fill = func(size int, groups [][]int, used int) {
		last := len(groups) - 1
		if last < 0 || len(groups[last]) == size {
			between := func(a, b []int) (sum int) {
				for _, i := range a {
					for _, j := range b {
						sum += cables[i][j]
					}
				}
				return sum
			}
			for i := range max(last, 0) {
				if l := between(groups[i], groups[last]); l == 0 || l != between(groups[0], groups[1]) {
					return
				}
			}
			if used == 1<<n-1 {
				told := map[string]string{}
				for g, members := range groups {
					for _, s := range members {
						told[x.p.Switches[s].Name] = fmt.Sprint(g)
					}
				}
				if d := read(t, x.p, told); d.Whole() {
					all = append(all, d.Groups)
				}
				return
			}
			first := bits.TrailingZeros(^uint(used))
			fill(size, append(slices.Clone(groups), []int{first}), used|1<<first)
			return
		}
		here := groups[last]
		for s := here[len(here)-1] + 1; s < n; s++ {
			if used>>s&1 == 0 && !slices.ContainsFunc(here, func(o int) bool { return cables[o][s] == 0 }) {
				fill(size, append(slices.Clone(groups[:last]), append(slices.Clone(here), s)), used|1<<s)
			}
		}
	}
	for size := 1; 2*size <= n; size++ {
		if n%size == 0 {
			fill(size, nil, 0)
		}
	}
	return all
}

// pairs is 4 groups of 6 with 4 cables between each two: routers 2k and 2k+1 are both cabled to both of a pair elsewhere, and
// share more neighbours than others of a group.
func pairs() (topology.Parts, map[string]string) {
	p, told := classic(1, 6, 2, 4)
	p.Links = slices.DeleteFunc(p.Links, func(l topology.Link) bool { return told[l.A] != told[l.B] })
	for i := range 4 {
		for j := range i {
			for c := range 4 {
				at := 2 * (i ^ j - 1)
				p.Links = append(p.Links, link(fmt.Sprintf("g%dr%d", i, at+c%2), fmt.Sprintf("g%dr%d", j, at+c/2), 1, one)...)
			}
		}
	}
	return p, told
}

// By hand: these numbers leave room for a second division, by groups of 6, 4 and 3 routers, which have more than h+1 of them.
func TestRoomForAnother(t *testing.T) {
	for _, c := range []struct{ routers, global, groups, between int }{{8, 3, 3, 12}, {9, 2, 4, 6}, {12, 1, 4, 4}} {
		s := Shape{Groups: make([][]string, c.groups), Routers: c.routers, Trunk: 1, Global: c.global,
			Least: c.between, Most: c.between}
		if !s.full() || s.only() {
			t.Errorf("%+v is ruled out", c)
		}
	}
}

// Groups that are found are those of the only division there is, and with each cable away nothing is found.
func TestFoundIsTheOnly(t *testing.T) {
	r := rand.New(rand.NewPCG(17, 4))
	found, several := 0, 0
	for _, n := range [][3]int{{2, 1, 2}, {2, 1, 3}, {2, 2, 3}, {2, 2, 5}, {2, 3, 4}, {2, 3, 7}, {3, 1, 2}, {3, 1, 4}, {3, 2, 3},
		{3, 2, 4}, {3, 2, 7}, {4, 1, 2}, {4, 1, 3}, {4, 1, 5}, {4, 2, 3}, {4, 2, 5}, {4, 3, 4}, {4, 3, 5}, {5, 1, 2}, {5, 2, 3},
		{6, 1, 3}, {6, 2, 3}, {6, 2, 4}, {6, 3, 2}, {6, 1, 4}, {0, 0, 0}} { // a, h and g, or the pairs
		for range 8 {
			x, a, h, between := of(pairs()), 6, 2, 4
			if n[0] > 0 {
				a, h, between = n[0], n[1], n[0]*n[1]/(n[2]-1)
				x = of(classic(1, a, h, n[2]))
				for range 40 { // two global cables of one group change their ends there
					l, m := &x.p.Links[r.IntN(len(x.p.Links))], &x.p.Links[r.IntN(len(x.p.Links))]
					if x.told[l.A] == x.told[m.A] && x.told[l.A] != x.told[l.B] && x.told[m.A] != x.told[m.B] {
						l.A, m.A = m.A, l.A
					}
				}
			}
			all := divisions(t, x)
			d, err := Read(x.p, nil)
			switch {
			case err == nil:
				if found++; len(all) != 1 || !reflect.DeepEqual(d.Groups, all[0]) || !d.Whole() {
					t.Errorf("%v: found %v, of %v", n, d.Groups, all)
				}
			case !errors.Is(err, topology.ErrNotTold):
				t.Errorf("%v: %v", n, err)
			case between == 1 && a >= h+2 || n[0] == 0:
				t.Errorf("%v: not found, of %v", n, all)
			}
			if len(all) > 1 {
				several++
			}
			away := r.IntN(len(x.p.Links))
			x.p.Links = slices.Delete(x.p.Links, away, away+1)
			if d, err := Read(x.p, nil); !errors.Is(err, topology.ErrNotTold) {
				t.Errorf("%v: found with a cable away: %+v, %v", n, d, err)
			}
		}
	}
	if found < 50 || several < 50 {
		t.Errorf("%d found, and %d with several divisions", found, several)
	}
}

// 545 groups with one cable between each two and two more between almost half of them: all is counted, and the list is cut.
// 100 groups have a whole list.
func TestManyMisfits(t *testing.T) {
	t.Parallel()
	groups := 545
	if raced {
		groups = 100
	}
	x := of(classic(4, 2, 0, groups))
	put := func(i, j int) {
		x.p.Links = append(x.p.Links, link(fmt.Sprintf("g%dr%d", i, j%2), fmt.Sprintf("g%dr%d", j, i%2), 1, one)...)
	}
	second := 0
	for i := range groups {
		for j := range i {
			if put(i, j); (i+j)%15 < 7 {
				put(i, j)
				put(i, j)
				second++
			}
		}
	}
	d := read(t, x.p, x.told)
	uneven := 0
	for _, m := range d.Misfits {
		if m.Why == Uneven {
			uneven++
		}
	}
	other := d.Unfit - second // routers with other numbers of cables
	if !raced && second <= MaxMisfits || d.Unfit <= second || other > 2*groups || d.Least != 1 || d.Most != 3 || d.Whole() ||
		len(d.Misfits) != min(d.Unfit, MaxMisfits) || uneven != len(d.Misfits)-other {
		t.Errorf("%d do not fit, %d of them uneven, %d listed: %+v", d.Unfit, second, len(d.Misfits), d.Most)
	}
	pair, err := d.Pair()
	if err != nil || pair.Minimal.High.Cmp(q("1/8")) != 0 {
		t.Errorf("a pair %+v, %v", pair, err)
	}
}

// 12 ports for 8 other groups: one cable to each, and 4 ports over. These may be empty, or have cables to any groups as long as
// no two have more than one of them. Groups with ports over are never found.
func TestPortsOver(t *testing.T) {
	cabled := func(more func(i, j int) int) parts {
		return inTurn(of(classic(1, 6, 0, 9)), "r", 6, 9, func(i, j int) int { return 1 + more(i, j) })
	}
	near := func(i, j int) bool { return i-j < 3 || i-j > 6 }
	for name, c := range map[string]struct {
		more  func(i, j int) int
		cut   int
		unfit []topology.Why
	}{
		"empty":     {func(i, j int) int { return 0 }, 0, nil},
		"some used": {func(i, j int) int { return btoi(i == 5 && j < 3) }, 0, nil},
		"all used":  {func(i, j int) int { return btoi(near(i, j)) }, 0, nil},
		"two of them for one pair": {func(i, j int) int { return btoi(near(i, j)) + btoi(i == 5 && j == 4) }, 0,
			[]topology.Why{OtherGlobal, OtherGlobal, Uneven}},
		"a cable missing": {func(i, j int) int { return 0 }, 1, []topology.Why{NotJoined}},
	} {
		x := cabled(c.more)
		x.p.Links = x.p.Links[:len(x.p.Links)-c.cut]
		var got []topology.Why
		for _, m := range read(t, x.p, x.told).Misfits {
			got = append(got, m.Why)
		}
		if !slices.Equal(got, c.unfit) {
			t.Errorf("%s: %q", name, got)
		}
		if d, err := Read(x.p, nil); !errors.Is(err, topology.ErrNotTold) {
			t.Errorf("%s: found %+v, %v", name, d.Groups, err)
		}
	}
}

// Pairs of groups that differ by one cable at most fit, whatever ports are empty, unless most of the network shows what they
// lack or have too many. No plan has most of these.
func TestSpread(t *testing.T) {
	t.Parallel()
	ring := func(g int) func(i, j int) bool { return func(i, j int) bool { return i-j == 1 || i-j == g-1 } }
	for _, c := range []struct {
		name  string
		more  int // for the pairs below
		pairs func(g int) func(i, j int) bool
		unfit func(a, g, cables int) int // how many pairs do not fit, or -1 for a network that this case is not about
	}{
		{"all alike", 0, ring, func(_, _, _ int) int { return 0 }},
		{"one with less", -1, func(int) func(i, j int) bool { return func(i, _ int) bool { return i == 1 } },
			func(a, g, cables int) int { return btoi(g > 3 || g == 3 && 2*cables%a == 0) }},
		{"one with more", 1, func(int) func(i, j int) bool { return func(i, _ int) bool { return i == 1 } },
			func(a, g, cables int) int {
				if g < 4 {
					return -1
				}
				return btoi(g > 4 && cables*(g-1)%a == 0)
			}},
		{"all of one group with more", 1, func(int) func(i, j int) bool { return func(_, j int) bool { return j == 0 } },
			func(_, g, _ int) int { return min(0, g-4) }},
		{"two of each group with more", 1, ring, func(_, g, _ int) int { return min(0, g-5) }},
		{"two of each group with less", -1, ring, func(a, g, cables int) int {
			if g < 6 || a < 3 {
				return -1
			}
			return g * btoi(cables*(g-1)%a == 0)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			for n := range 2 * 7 * 7 * 9 {
				plused, a, g, cables := n%2 == 1, 2+n/2%7, 2+n/14%7, 1+n/98
				want, from, carrier := c.unfit(a, g, cables), of(classic(0, a, 0, g)), "r"
				if want < 0 || cables+c.more == 0 {
					continue
				}
				if plused {
					from, carrier = of(plus(0, 2, a, 0, g)), "s"
				}
				unlike := c.pairs(g)
				x := inTurn(from, carrier, a, g, func(i, j int) int { return cables + c.more*btoi(unlike(i, j)) })
				d, uneven := read(t, x.p, x.told), 0
				for _, m := range d.Misfits {
					uneven += btoi(m.Why == Uneven)
				}
				if uneven != want || d.Whole() != (want == 0) {
					t.Errorf("%d groups of %d %s with %d cables: %d pairs do not fit, want %d: %+v", g, a, carrier, cables,
						uneven, want, d.Misfits)
				}
			}
		})
	}
}

func btoi(is bool) int {
	if is {
		return 1
	}
	return 0
}

// However many ports a group has, two of them have what Kim and others say at least: (ah+1)/g cables, rounded down.
func TestAtLeastAsKimHasIt(t *testing.T) {
	for ports := 1; ports < 200; ports++ {
		for g := 2; g <= ports+1; g++ {
			if d := (Design{Groups: g, Routers: 1, Global: ports}); d.between() < (ports+1)/g {
				t.Errorf("%d groups with %d ports: %d cables", g, ports, d.between())
			}
		}
	}
}

func TestOrderDoesNotMatter(t *testing.T) {
	x := of(classic(2, 4, 2, 9))
	fell(&x.p, "g0r0", "g1r3")
	a := read(t, x.p, nil)
	slices.Reverse(x.p.Switches)
	slices.Reverse(x.p.Links)
	slices.Reverse(x.p.Terminals)
	b := read(t, x.p, nil)
	ta, _ := a.Throughput()
	tb, _ := b.Throughput()
	if !reflect.DeepEqual(a.Shape, b.Shape) || !reflect.DeepEqual(ta.Bracket, tb.Bracket) {
		t.Errorf("%+v and %+v", ta, tb)
	}
}

func TestRefused(t *testing.T) {
	t.Parallel()
	x, y := of(classic(1, 5, 2, 11)), of(plus(1, 2, 2, 1, 3))
	level := func(p topology.Parts, name string, to int) topology.Parts {
		p.Switches = slices.Clone(p.Switches)
		p.Switches[slices.IndexFunc(p.Switches, func(s topology.Switch) bool { return s.Name == name })].Level = to
		return p
	}
	var full, star, tree topology.Parts
	for i := range 6 {
		full.Switches = append(full.Switches, topology.Switch{Name: fmt.Sprint(i)})
		for j := range i {
			full.Links = append(full.Links, link(fmt.Sprint(i), fmt.Sprint(j), 1, one)...)
		}
	}
	for i := range 40000 {
		star.Switches = append(star.Switches, topology.Switch{Name: fmt.Sprint(i)})
		if i > 0 {
			star.Links = append(star.Links, link("0", fmt.Sprint(i), 1, one)...)
		}
	}
	for i := range 15 {
		tree.Switches = append(tree.Switches, topology.Switch{Name: fmt.Sprint(i)})
		if i > 0 {
			tree.Links = append(tree.Links, link(fmt.Sprint(i), fmt.Sprint((i-1)/2), 1, one)...)
		}
	}
	// Five groups of four, or ten of two, as the two of each pair share a router of another group besides.
	var both topology.Parts
	for i := range 20 {
		both.Switches = append(both.Switches, topology.Switch{Name: fmt.Sprint(i)})
		for j := i / 4 * 4; j < i; j++ {
			both.Links = append(both.Links, link(fmt.Sprint(i), fmt.Sprint(j), 1, one)...)
		}
	}
	for pair, to := range []int{4, 9, 8, 13, 12, 17, 16, 1, 0, 5} {
		both.Links = append(both.Links, link(fmt.Sprint(2*pair), fmt.Sprint(to), 1, one)...)
		both.Links = append(both.Links, link(fmt.Sprint(2*pair+1), fmt.Sprint(to), 1, one)...)
	}
	alone, apart := map[string]string{}, map[string]string{}
	for i := range 40000 {
		alone[fmt.Sprint(i)], apart[fmt.Sprint(i)] = "all", fmt.Sprint(i)
	}
	for name, c := range map[string]struct {
		p    topology.Parts
		told map[string]string
		want error
	}{
		"no switch":               {topology.Parts{}, nil, topology.ErrInput},
		"no fabric":               {topology.Parts{Links: link("a", "b", 1, one)}, nil, topology.ErrInput},
		"a switch without group":  {x.p, map[string]string{"g0r0": "g0"}, topology.ErrNotTold},
		"a group for no switch":   {y.p, func() map[string]string { y.told["x"] = "g0"; return y.told }(), topology.ErrUnknown},
		"three levels":            {level(y.p, "g0s0", 3), nil, topology.ErrLevels},
		"a level that is missing": {level(y.p, "g0s0", 0), nil, topology.ErrLevels},
		"one group":               {full, nil, topology.ErrNotTold},
		"one group that is told": {full, map[string]string{"0": "", "1": "", "2": "", "3": "", "4": "", "5": ""},
			topology.ErrInput},
		"two answers":      {both, nil, topology.ErrNotTold},
		"a tree":           {tree, nil, topology.ErrNotTold},
		"a hub of 40000":   {star, nil, topology.ErrSize},
		"a group of 40000": {star, alone, topology.ErrSize},
		"40000 groups":     {star, apart, topology.ErrSize},
	} {
		if _, err := Read(c.p, c.told); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	// Groups that no cable joins are alike in that, and no dragonfly.
	split, told := classic(1, 3, 1, 4)
	split.Links = slices.DeleteFunc(split.Links, func(l topology.Link) bool { return told[l.A] != told[l.B] })
	if d := read(t, split, told); len(d.Misfits) != 6 || d.Misfits[0].Why != NotJoined {
		t.Errorf("groups apart: %+v", d.Misfits)
	}
	// Nor are groups in which no cable joins two routers.
	loose, told := classic(1, 3, 1, 4)
	loose.Links = slices.DeleteFunc(loose.Links, func(l topology.Link) bool { return told[l.A] == told[l.B] })
	if d := read(t, loose, told); d.Unfit != 12 || d.Misfits[0].Why != OtherTrunk {
		t.Errorf("groups without local cables: %+v", d.Misfits)
	}
	// Without terminals there is a shape and no figure.
	x.p.Terminals = nil
	d := read(t, x.p, nil)
	_, b := d.Blocking()
	_, tp := d.Throughput()
	_, pair := d.Pair()
	_, all := d.Neighbours()
	_, bi := d.Bisection()
	for i, err := range []error{b, tp, pair, all, bi} {
		if !d.Whole() || !errors.Is(err, topology.ErrNoTerminals) {
			t.Errorf("figure %d without terminals: %v", i, err)
		}
	}
	// All terminals in one group: there is nothing between two.
	x = of(classic(1, 3, 1, 4))
	x.p.Terminals = x.p.Terminals[:3]
	d = read(t, x.p, nil)
	tp1, err := d.Throughput()
	bracket(t, "one group with terminals", tp1.Bracket, err, "1")
	if _, err := d.Pair(); !errors.Is(err, topology.ErrNoTerminals) {
		t.Errorf("a pair of one: %v", err)
	}
	bis, err := d.Bisection()
	bracket(t, "bisection with one group", bis, err, "1")
}
