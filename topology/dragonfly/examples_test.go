// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

type parts struct {
	p    topology.Parts
	told map[string]string
}

func of(p topology.Parts, told map[string]string) parts { return parts{p, told} }

// All figures worked by hand from the definitions.
func TestExamples(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		parts
		shape         Shape
		local, global string
		throughput    string
		pair, pairAny string
		all, allAny   string
		hops          []topology.HopCount
		bisection     string
	}{
		// Over the cable between two groups: 1 pair of routers at 2 switches, 4 at 3, 4 at 4. 6 pairs of groups.
		"12 routers": {
			parts:  of(classic(1, 3, 1, 4)),
			shape:  Shape{Terminals: 1, Routers: 3, Trunk: 1, Global: 1, Least: 1, Most: 1},
			local:  "1/2",
			global: "1", throughput: "2/3", pair: "1/3", pairAny: "2/3..1", all: "1/3", allAny: "2/3",
			hops:      []topology.HopCount{{Switches: 2, Pairs: 18}, {Switches: 3, Pairs: 24}, {Switches: 4, Pairs: 24}},
			bisection: "4",
		},
		// The one with 72 terminals of Kim and others, figure 5. Between two groups 4 x (1, 6, 9) pairs of terminals.
		"72 terminals": {
			parts:  of(classic(2, 4, 2, 9)),
			shape:  Shape{Terminals: 2, Routers: 4, Trunk: 1, Global: 2, Least: 1, Most: 1},
			local:  "2/3",
			global: "1", throughput: "9/17..9/16", pair: "1/8", pairAny: "9/17..1", all: "1/8", allAny: "9/17..9/16",
			hops: []topology.HopCount{{Switches: 1, Pairs: 36}, {Switches: 2, Pairs: 9*6*4 + 36*4}, {Switches: 3, Pairs: 36 * 24},
				{Switches: 4, Pairs: 36 * 36}}, bisection: "20",
		},
		"two cables between groups": {
			parts:  of(classic(2, 4, 2, 5)),
			shape:  Shape{Terminals: 2, Routers: 4, Trunk: 1, Global: 2, Least: 2, Most: 2},
			local:  "2/3",
			global: "1", throughput: "5/9..5/8", pair: "1/4", pairAny: "5/9..1", all: "1/4", allAny: "5/9..5/8",
			// Both cables of two groups end at one router on either side: again 1, 6 and 9 pairs of routers.
			hops: []topology.HopCount{{Switches: 1, Pairs: 20}, {Switches: 2, Pairs: 5*6*4 + 10*4}, {Switches: 3, Pairs: 10 * 24},
				{Switches: 4, Pairs: 10 * 36}}, bisection: "12",
		},
		"more routers than twice the global cables": {
			parts:  of(classic(2, 5, 2, 11)),
			shape:  Shape{Terminals: 2, Routers: 5, Trunk: 1, Global: 2, Least: 1, Most: 1},
			local:  "1/2",
			global: "1", throughput: "11/20", pair: "1/10", pairAny: "11/20..1", all: "1/10", allAny: "11/20",
			hops: []topology.HopCount{{Switches: 1, Pairs: 55}, {Switches: 2, Pairs: 11*10*4 + 55*4}, {Switches: 3,
				Pairs: 55 * 32},
				{Switches: 4, Pairs: 55 * 64}}, bisection: "31..33",
		},
		"with spines": {
			parts:  of(plus(2, 2, 2, 2, 5)),
			shape:  Shape{Plus: true, Terminals: 2, Routers: 2, Spines: 2, Trunk: 1, Global: 2, Least: 1, Most: 1},
			local:  "1",
			global: "1", throughput: "5/9..3/5", pair: "1/4", pairAny: "5/9..1", all: "1/4", allAny: "5/9..5/8",
			hops:      []topology.HopCount{{Switches: 1, Pairs: 10}, {Switches: 3, Pairs: 20}, {Switches: 4, Pairs: 160}},
			bisection: "6",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, told := range []map[string]string{c.told, nil} {
				d := read(t, c.p, told)
				if len(d.Groups) != len(c.told)/(c.shape.Routers+c.shape.Spines) || !d.Whole() || d.Found != (told == nil) {
					t.Errorf("%d groups, found %v, that do not fit in %v", len(d.Groups), d.Found, d.Misfits)
				}
				got := d.Shape
				if got.Groups, got.Found = nil, false; !reflect.DeepEqual(got, c.shape) {
					t.Errorf("shape %+v", got)
				}
			}
			d := read(t, c.p, c.told)
			b, err := d.Blocking()
			if err != nil || b.Local.Cmp(q(c.local)) != 0 || b.Global.Cmp(q(c.global)) != 0 {
				t.Errorf("blocking %+v, %v", b, err)
			}
			tp, err := d.Throughput()
			bracket(t, "throughput", tp.Bracket, err, c.throughput)
			pair, err := d.Pair()
			bracket(t, "a pair by minimal ways", pair.Minimal, err, c.pair)
			bracket(t, "a pair by any", pair.Any, err, c.pairAny)
			all, err := d.Neighbours()
			bracket(t, "all groups by minimal ways", all.Minimal, err, c.all)
			bracket(t, "all groups by any", all.Any, err, c.allAny)
			if h, err := d.Hops(); err != nil || h.CutOff != 0 || !reflect.DeepEqual(h.Pairs, c.hops) {
				t.Errorf("hops %+v, %v", h, err)
			}
			bi, err := d.Bisection()
			bracket(t, "bisection", bi, err, c.bisection)
		})
	}
}

// A ring of six routers is a dragonfly in two ways, so its cables do not say which. Its throughput is 2/3, by going through all
// traffic, and neither bound.
func TestRing(t *testing.T) {
	p, told := classic(1, 2, 1, 3)
	if _, err := Read(p, nil); !errors.Is(err, topology.ErrNotTold) {
		t.Errorf("groups of a ring: %v", err)
	}
	d := read(t, p, told)
	low, err := d.twoPhase()
	if err != nil || low.Cmp(q("3/5")) != 0 {
		t.Errorf("by a random router: %v, %v", low, err)
	}
	if n, err := d.Neighbours(); err != nil || n.Any.High.Cmp(q("3/4")) != 0 {
		t.Errorf("all on their neighbours: %+v, %v", n, err)
	}
	if !d.Whole() {
		t.Errorf("does not fit: %v", d.Misfits)
	}
}

// Global cables can be laid so that a way over two of them is shorter than the minimal one: here as the Petersen graph.
func TestShorterThanMinimal(t *testing.T) {
	p, told := classic(1, 2, 2, 5)
	p.Links = nil
	for i := range 5 {
		p.Links = append(p.Links, link(fmt.Sprintf("g%dr0", i), fmt.Sprintf("g%dr1", i), 1, one)...)
		p.Links = append(p.Links, link(fmt.Sprintf("g%dr0", i), fmt.Sprintf("g%dr0", (i+1)%5), 1, one)...)
		p.Links = append(p.Links, link(fmt.Sprintf("g%dr1", i), fmt.Sprintf("g%dr1", (i+2)%5), 1, one)...)
	}
	for i := range p.Switches {
		p.Switches[i].Level = 3 // which tells nothing, as all have it
	}
	d := read(t, p, told)
	if !d.Whole() {
		t.Errorf("does not fit: %v", d.Misfits)
	}
	minimal, err := d.Hops()
	if most, _ := minimal.Largest(); err != nil || most != 4 {
		t.Errorf("minimal ways: %+v, %v", minimal, err)
	}
	any, err := d.Fabric.Hops(topology.AnyWay)
	if most, _ := any.Largest(); err != nil || most != 3 {
		t.Errorf("shortest ways: %+v, %v", any, err)
	}
}
