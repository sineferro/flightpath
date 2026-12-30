// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"errors"
	"math/big"
	"reflect"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// design has one cable in each place inside a group.
func design(groups, routers, spines, terminals, global int) Design {
	return Design{Groups: groups, Routers: routers, Spines: spines, Terminals: terminals, Trunk: 1, Global: global}
}

func rated(d Design, r Rates) Design {
	d.Rates = r
	return d
}

// Machines and tables as published, with what agrees. Where one does not, the comment says so.
func TestPublished(t *testing.T) {
	g100, g200 := q("100"), q("200")
	for name, c := range map[string]struct {
		d                Design
		radix, left      int
		terminals        int64
		between          int
		local, global    string
		throughput, mini string
	}{
		// Kim, Dally, Scott, Abts, Technology-Driven, Highly-Scalable Dragonfly Topology, ISCA 2008. Figure 5: N = 72, k = 7.
		"Kim, figure 5": {design(9, 4, 0, 2, 2), 7, 0, 72, 1, "2/3", "1", "9/17..9/16", "1/8"},
		// There, 4.2: "1K node" with p = h = 4 and a = 8.
		"Kim, 1K": {design(33, 8, 0, 4, 4), 15, 0, 1056, 1, "4/7", "1", "33/65..33/64", "1/32"},
		// There, 3.1: "over 256K" terminals with radix 64. It takes 63 of the ports.
		"Kim, 256K": {design(513, 32, 0, 16, 16), 63, 0, 262656, 1, "16/31", "1",
			"513/1025..513/1024", "1/512"},
		// There, figure 6(b): p = 2, h = 2 and groups of 8 "scale up to N = 1056". By N = a p (a h + 1) it is 272: does not
		// agree.
		// Its groups are cubes besides, which take 7 ports and are no dragonfly here.
		"Kim, figure 6(b), complete groups": {design(17, 8, 0, 2, 2), 11, 0, 272, 1, "2/7", "1",
			"17/32", "1/16"},
		// Ulmeanu, Raiciu, Dracea, arXiv 2609.15955, table of topologies of radix 36: 105300 for Dragonfly+, 29412 for
		// Dragonfly.
		"Dragonfly+ of radix 36": {design(325, 18, 18, 18, 18), 36, 0, 105300, 1,
			"1", "1", "2925/5849..325/648", "1/324"},
		"Dragonfly of radix 36": {design(172, 19, 0, 9, 9), 36, 0, 29412, 1, "1/2", "1",
			"86/171", "1/171"},
		// De Sensi and others, Slingshot, SC20, arXiv 2008.08886: 545 groups and 279040 endpoints with 16 + 31 + 17 ports.
		"Slingshot": {design(545, 32, 0, 16, 17), 64, 0, 279040, 1, "16/31", "16/17",
			"545/1089..545/1024", "1/512"},
		// Turisini and others, LEONARDO, arXiv 2307.16885: 23 cells, 18 spines with 18 down and 22 up, leaves at 1.11, and the
		// spines'
		// 18/22 = 0.82, which is 10/11 over 10/9. Two terminals share a port. Its cells are of three kinds: these are the
		// figures if all were Booster
		// cells.
		"LEONARDO": {rated(design(23, 18, 18, 40, 22), Rates{g100, g200, g200}),
			58, 0, 16560, 18, "10/9", "10/11", "1863/4130..23/40", "1/20"},
		// Ponce and others, Niagara, arXiv 1907.13600: 4 wings of at most 432 at 1:1, and "2:1 between nodes in different
		// wings".
		// That is the global blocking factor, if all ports of 18 spines of 36 ports are used, which it does not print. The
		// throughput is lower: with 72 cables to each other wing no more than 1/3.
		"Niagara": {design(4, 24, 18, 18, 12), 36, 0, 1728, 72, "1", "2",
			"1/3", "1/6"},
		// Jain and others, Evaluating HPC Networks via Simulation of Parallel Workloads, SC16: 240 groups of 24 routers with 10
		// global cables each: a port of each group stays over, as 239 does not divide 240. With all 240 it would be 1/2.
		"Jain, 240 groups": {rated(design(240, 24, 0, 8, 10), Rates{Global: q("8/5")}), 41, 1,
			46080, 1, "8/23", "120/239", "nothing..1", "1/120"},
	} {
		f, err := c.d.Figures()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if f.Radix != c.radix || f.Left != c.left || f.Terminals != c.terminals || f.Between != c.between {
			t.Errorf("%s: %+v", name, f)
		}
		if f.Blocking.Local.Cmp(q(c.local)) != 0 || f.Blocking.Global.Cmp(q(c.global)) != 0 {
			t.Errorf("%s: blocking %+v", name, f.Blocking)
		}
		bracket(t, name, f.Throughput, nil, c.throughput)
		if f.Minimal.Cmp(q(c.mini)) != 0 {
			t.Errorf("%s: by minimal ways %v", name, f.Minimal)
		}
	}
}

// The formula is exact from a = 2h + l/a on, and not one cable before.
func TestExactFrom(t *testing.T) {
	for _, c := range []struct {
		d     Design
		exact bool
	}{
		{design(9, 4, 0, 2, 2), false}, // 4 < 4 + 1/4
		{design(11, 5, 0, 2, 2), true}, // 5 > 4 + 1/5
		{design(2, 4, 0, 8, 2), false}, // 4 < 4 + 8/4
		{design(2, 3, 0, 6, 1), true},  // 3 = 2 + 3/3
		{design(4, 3, 0, 6, 1), true},  // 3 > 2 + 1/3
		{design(12, 5, 0, 2, 2), false},
	} {
		f, err := c.d.Figures()
		if c.d.Groups > c.d.Routers*c.d.Global+1 {
			if !errors.Is(err, topology.ErrInput) {
				t.Errorf("%+v: %v", c.d, err)
			}
			continue
		}
		if _, exact := f.Throughput.Exact(); err != nil || exact != c.exact {
			t.Errorf("%+v: %+v, %v", c.d, f.Throughput, err)
		}
	}
}

// Every design of a small radix, held against what is wanted by its figures: no other is better than the plan.
func TestPlanIsTheLeast(t *testing.T) {
	t.Parallel()
	wants, rates := []Want{}, []Rates{{}, {Local: q("2"), Global: q("3/2")}}
	for _, spines := range []bool{false, true} {
		for _, n := range []int64{0, 1, 12, 40, 72, 100, 101, 333} {
			for _, w := range []Want{{Balanced: true}, {Blocking: q("1")}, {Blocking: q("3/2")}, {Throughput: q("1/2")},
				{Throughput: q("2/3")},
				{Throughput: q("1/3"), Blocking: q("5/4")}, {Throughput: q("1/2"), Balanced: true}, {Throughput: q("1")}} {
				w.Terminals, w.Spines = n, spines
				wants = append(wants, w)
				if n%4 == 0 {
					w.Rates = rates[1]
					wants = append(wants, w)
				}
			}
		}
	}
	radix := []int{5, 8}
	if raced {
		radix = radix[:1]
	}
	for _, k := range radix {
		type plan struct {
			Design
			figures *Figures
		}
		all := map[Rates][2][]plan{}
		for p := 1; p < k; p++ {
			for a := 1; a < k; a++ {
				for s := 0; s < k; s++ {
					for trunk := 1; trunk < k; trunk++ {
						for h := 1; h < k; h++ {
							d := Design{Routers: a, Spines: s, Terminals: p, Trunk: trunk, Global: h}
							if s == 0 && a == 1 || d.radix() > k {
								continue
							}
							for d.Groups = 2; d.Groups <= max(s, a*(1-min(s, 1)))*h+1; d.Groups++ {
								for _, d.Rates = range rates {
									f, err := d.Figures()
									if err != nil {
										t.Fatal(err)
									}
									of := all[d.Rates]
									of[min(s, 1)] = append(of[min(s, 1)], plan{d, &f})
									all[d.Rates] = of
								}
							}
						}
					}
				}
			}
		}
		found := 0
		for _, w := range wants {
			w.Radix = k
			var best *Figures
			for _, d := range all[w.Rates][map[bool]int{false: 0, true: 1}[w.Spines]] {
				balanced := d.Trunk == 1 && d.Terminals == d.Global && (d.Routers == 2*d.Terminals && d.Spines == 0 ||
					d.Routers == d.Terminals && d.Spines == d.Terminals)
				if w.Balanced && !balanced {
					continue
				}
				f := d.figures
				if f.Terminals < w.Terminals || w.Blocking != nil && (f.Blocking.Global.Cmp(w.Blocking) > 0 ||
					f.Blocking.Local.Cmp(w.Blocking) > 0) ||
					w.Throughput != nil && (f.Throughput.Low == nil || f.Throughput.Low.Cmp(w.Throughput) < 0) {
					continue
				}
				if best == nil || better(w, *f, *best) {
					best = f
				}
			}
			d, err := Plan(w)
			if best == nil {
				if !errors.Is(err, ErrNoDesign) {
					t.Errorf("%+v: %+v, %v", w, d, err)
				}
				continue
			}
			found++
			f, ferr := d.Figures()
			if err != nil || ferr != nil || better(w, *best, f) || better(w, f, *best) || f.Radix > k {
				t.Errorf("%+v: %+v, %v, %v, and there is %+v", w, d, err, ferr, *best)
			}
		}
		if found < 60 {
			t.Errorf("only %d plans", found)
		}
	}
}

func better(w Want, a, b Figures) bool {
	first, second := b.Switches-a.Switches, int64(0)
	if w.Terminals == 0 {
		first, second = a.Terminals-b.Terminals, first
	}
	for _, x := range []int64{first, second, b.Local + b.Global - a.Local - a.Global, a.Terminals - b.Terminals} {
		if x != 0 {
			return x > 0
		}
	}
	return false
}

func TestPlan(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		w    Want
		want Design
	}{
		// 4 x 16 - 1 = 63 ports, the largest balanced one.
		"the largest balanced": {Want{Radix: 64, Balanced: true}, design(513, 32, 0, 16, 16)},
		"the largest with spines": {Want{Radix: 36, Balanced: true, Spines: true},
			design(325, 18, 18, 18, 18)},
		// 8 groups of 8 have 63 places, 9 have 72.
		"balanced for 65": {Want{Radix: 7, Balanced: true, Terminals: 65}, design(9, 4, 0, 2, 2)},
		// 8 ports for 6 others: two stay over, and with 6 on 4 routers no throughput is proved.
		"ports left over": {Want{Radix: 7, Balanced: true, Terminals: 50}, design(7, 4, 0, 2, 2)},
		// 18 ports for 12 others: 6 stay over, and each of the 6 routers has 2 of the 12.
		"left over, and proved": {Want{Radix: 11, Balanced: true, Terminals: 230, Throughput: q("1/3")}, design(13, 6, 0, 3, 3)},
		// 8 routers with 21 terminals each want 168 cables, and in 60 groups each two can have 2, which is 118: not that.
		"no blocking by what each two groups have": {Want{Radix: 64, Terminals: 10000, Blocking: one}, design(22, 22, 0, 21, 21)},
		"and none": {Want{Radix: 7, Balanced: true, Terminals: 50, Throughput: q("1/2")}, design(9, 4, 0, 2, 2)},
	} {
		d, err := Plan(c.w)
		if err != nil || !reflect.DeepEqual(d, c.want) {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
	}
	f, err := design(7, 4, 0, 2, 2).Figures()
	// 8 terminals and 6 cables, of 7 x 6 / 2 in all.
	if err != nil || f.Left != 2 || f.Global != 21 || f.Throughput.Low != nil || f.Throughput.LowBy != Unproved ||
		f.Blocking.Global.Cmp(q("4/3")) != 0 || f.Minimal.Cmp(q("1/8")) != 0 || f.Throughput.High.Cmp(q("7/16")) != 0 {
		t.Errorf("ports left over: %+v, %v", f, err)
	}
	for name, c := range map[string]struct {
		w    Want
		want error
	}{
		"nothing wanted":   {Want{Radix: 64, Terminals: 100}, topology.ErrInput},
		"no ports":         {Want{Radix: 1, Balanced: true}, topology.ErrInput},
		"below none":       {Want{Radix: 64, Terminals: -1, Balanced: true}, topology.ErrInput},
		"a ratio of 0":     {Want{Radix: 64, Blocking: new(big.Rat)}, topology.ErrInput},
		"more than all":    {Want{Radix: 64, Throughput: q("9/8")}, topology.ErrInput},
		"a rate of 0":      {Want{Radix: 64, Balanced: true, Rates: Rates{Local: new(big.Rat)}}, topology.ErrInput},
		"too many ports":   {Want{Radix: MaxRadix + 1, Balanced: true}, topology.ErrSize},
		"too fine a ratio": {Want{Radix: 64, Blocking: q("1000001/1000003000")}, topology.ErrSize},
		"too much to try":  {Want{Radix: MaxRadix, Spines: true, Blocking: one}, topology.ErrSize},
		"too many wanted":  {Want{Radix: 7, Terminals: 73, Balanced: true}, ErrNoDesign},
	} {
		if raced && name == "too much to try" {
			continue
		}
		if d, err := Plan(c.w); !errors.Is(err, c.want) {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
	}
	for _, d := range []Design{{}, design(1, 2, 0, 1, 1), design(2, 1, 0, 1, 1), design(3, 2, 0, 0, 1),
		rated(design(3, 2, 0, 1, 1), Rates{Local: q("-1")})} {
		if _, err := d.Figures(); !errors.Is(err, topology.ErrInput) {
			t.Errorf("%+v: %v", d, err)
		}
	}
	if _, err := design(3, 2, 0, MaxRadix, 1).Figures(); !errors.Is(err,
		topology.ErrSize) {
		t.Errorf("a large radix: %v", err)
	}
}
