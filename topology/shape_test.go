// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"reflect"
	"slices"
	"testing"
)

func TestFatTree(t *testing.T) {
	regular := func(change func(*Parts)) Parts {
		p := tree3(2, 3, 3, 3, 2, 1)
		change(&p)
		return p
	}
	swap := func(a, b, c, d string) func(*Parts) {
		return func(p *Parts) {
			x, y := p.link(a, b), p.link(c, d)
			x.B, y.B = d, b
		}
	}
	for name, c := range map[string]struct {
		p      Parts
		proved bool
		pieces int
		want   []Misfit
	}{
		"regular":     {regular(func(*Parts) {}), true, 1, nil},
		"one switch":  {alike([]int{3}, 1), true, 1, nil},
		"cables down": {regular(func(p *Parts) { p.Links[0].Down, p.Links[9].Down = true, true }), true, 1, nil},
		"terminals of any number": {regular(func(p *Parts) {
			p.Terminals = p.Terminals[3:]
		}), true, 1, nil},
		"a pod with a leaf less": {regular(func(p *Parts) {
			p.Switches = slices.DeleteFunc(p.Switches, func(s Switch) bool { return s.Name == "p2l3" })
			p.Terminals = slices.DeleteFunc(p.Terminals, func(x Terminal) bool { return x.Switch == "p2l3" })
			p.Links = slices.DeleteFunc(p.Links, func(l Link) bool { return l.A == "p2l3" })
		}), true, 1, nil},
		"a cable missing": {regular(func(p *Parts) {
			p.Links = slices.DeleteFunc(p.Links, func(l Link) bool { return l.A == "p2l3" && l.B == "p2m1" })
		}), false, 1, []Misfit{{"p2l3", "p2m1", OtherCables, 0, 1}}},
		"a cable too many": {regular(func(p *Parts) { p.join("p2l3", "p1m1", 1, one) }), false, 1,
			[]Misfit{{"p2l3", "p1m1", OtherCables, 1, 0}}},
		"two cables between two": {regular(func(p *Parts) { p.join("p2l3", "p2m1", 1, one) }), false, 1,
			[]Misfit{{"p2l3", "p2m1", OtherCables, 2, 1}}},
		"two cables crossed": {regular(swap("p1l1", "p1m1", "p2l1", "p2m1")), false, 1, []Misfit{
			{"p1l1", "p1m1", OtherCables, 0, 1}, {"p1l1", "p2m1", OtherCables, 1, 0},
			{"p2l1", "p1m1", OtherCables, 1, 0}, {"p2l1", "p2m1", OtherCables, 0, 1}}},
		"a cable of another rate": {regular(func(p *Parts) { p.link("p2m1", "m1c2").Rate = q("2") }), false, 1,
			[]Misfit{{"p2m1", "m1c2", OtherRate, 1, 0}}},
		"a terminal on a core": {regular(func(p *Parts) { p.terminal("x", "m1c1", one) }), false, 1,
			[]Misfit{{"m1c1", "x", AboveLeaves, 3, 1}}},
		"cables past a level": {regular(func(p *Parts) { p.join("p1l1", "m1c1", 2, one) }), false, 1,
			[]Misfit{{"p1l1", "m1c1", SkipsLevel, 2, 0}}},
		"a core without cables": {regular(func(p *Parts) { p.add("spare", 3, 0, nil) }), false, 2,
			[]Misfit{{"spare", "", NoChild, 0, 3}}},
		"a leaf without cables": {regular(func(p *Parts) { p.add("new", 1, 2, one) }), false, 2,
			[]Misfit{{"new", "", OtherParents, 0, 3}}},
		"two fabrics side by side": {leafSpine(times(4, 1), [][]int{{1, 0}, {1, 0}, {0, 1}, {0, 1}}), false, 2, nil},
		"four tiers":               {fourTiers(), false, 1, nil},
		"each leaf two of three spines": {leafSpine(times(3, 1), [][]int{{1, 1, 0}, {0, 1, 1}, {1, 0, 1}}), false, 1,
			[]Misfit{{"s1", "", Mixed, 2, 2}, {"s2", "", Mixed, 2, 2}, {"s3", "", Mixed, 2, 2}}},
		"one pod with trunks": {regular(func(p *Parts) {
			for _, l := range slices.Clone(p.Links) {
				if l.A == "p1l1" || l.A == "p1l2" || l.A == "p1l3" {
					p.join(l.A, l.B, 1, one)
				}
			}
		}), false, 1, []Misfit{
			{"p1l1", "p1m1", OtherTrunk, 2, 1}, {"p1l1", "p1m2", OtherTrunk, 2, 1}, {"p1l1", "p1m3", OtherTrunk, 2, 1},
			{"p1l2", "p1m1", OtherTrunk, 2, 1}, {"p1l2", "p1m2", OtherTrunk, 2, 1}, {"p1l2", "p1m3", OtherTrunk, 2, 1},
			{"p1l3", "p1m1", OtherTrunk, 2, 1}, {"p1l3", "p1m2", OtherTrunk, 2, 1}, {"p1l3", "p1m3", OtherTrunk, 2, 1}}},
		"a core joined to all of each pod": {twice(), false, 1, []Misfit{{"c", "", Crossed, 4, 2}}},
		"pods joined to themselves": {crossedPods(), false, 1, []Misfit{
			{"c1", "", Crossed, 1, 2}, {"c3", "", Crossed, 1, 2}}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := build(t, c.p).FatTree()
			if err != nil || got.Proved != c.proved || got.Pieces != c.pieces || !reflect.DeepEqual(got.Misfits, c.want) {
				t.Errorf("proved %v in %d pieces, %v, does not fit:\n%v\nwant\n%v",
					got.Proved, got.Pieces, err, got.Misfits, c.want)
			}
		})
	}
	got, err := build(t, tree3(5, 2, 3, 4, 6, 7)).FatTree()
	if want := (FatTree{true, 1, []int{5, 2, 3}, []int{4, 6}, []int{7, 1}, nil}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%+v, %v, want %+v", got, err, want)
	}
}

// twice has two pods of one leaf and two switches, which are both joined to the one core.
func twice() (p Parts) {
	p.add("c", 3, 0, nil)
	for _, pod := range []string{"p1", "p2"} {
		p.add(pod+"l", 1, 1, one)
		for _, m := range []string{"m1", "m2"} {
			p.add(pod+m, 2, 0, nil)
			p.join(pod+"l", pod+m, 1, one)
			p.join(pod+m, "c", 1, one)
		}
	}
	return p
}

func TestMost(t *testing.T) {
	for want, times := range map[int]map[int]int{0: {0: 5}, 2: {0: 5, 2: 1}, 7: {2: 3, 7: 3, 9: 1}, 3: {3: 4, 8: 3}} {
		if got := most(times); got != want {
			t.Errorf("most(%v) = %d, want %d", times, got, want)
		}
	}
}

// crossedPods has the degrees and the blocks of a fat-tree with 2 pods of 3 middle switches, and cores that join two of the
// same pod.
func crossedPods() (p Parts) {
	for _, pod := range []string{"p1", "p2"} {
		for _, l := range []string{"l1", "l2"} {
			p.add(pod+l, 1, 1, one)
		}
		for _, m := range []string{"m1", "m2", "m3"} {
			p.add(pod+m, 2, 0, nil)
			p.join(pod+"l1", pod+m, 1, one)
			p.join(pod+"l2", pod+m, 1, one)
		}
	}
	for core, below := range map[string][]string{"c1": {"p1m1", "p1m2"}, "c2": {"p1m3", "p2m3"}, "c3": {"p2m1", "p2m2"}} {
		p.add(core, 3, 0, nil)
		for _, m := range below {
			p.join(m, core, 1, one)
		}
	}
	return p
}
