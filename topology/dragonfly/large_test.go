// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// More than 100000 terminals: all figures. And 26406, with each rate unlike and cables down.
func TestLarge(t *testing.T) {
	sized(t)
	t.Parallel()
	r := rand.New(rand.NewPCG(5, 1))
	unlike := of(classic(9, 18, 9, 163))
	for i := range unlike.p.Terminals {
		unlike.p.Terminals[i].Rate = big.NewRat(1+r.Int64N(1<<30), 1<<30)
	}
	for range 40 {
		unlike.p.Links[r.IntN(len(unlike.p.Links))].Down = true
	}
	for name, c := range map[string]struct {
		parts
		throughput, minimal, bisection string
		hops                           int // the pairs at 4 switches
	}{
		"classic":     {of(classic(13, 26, 13, 339)), "339/677..339/676", "1/338", "28688..28730", 339 * 169 * 169 * 25 * 25},
		"with spines": {of(plus(18, 18, 18, 18, 325)), "2925/5849..325/648", "1/324", "26330..26406", 325 * 162 * 324 * 324},
		"unlike":      {unlike, "", "", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := read(t, c.p, nil)
			if !d.Whole() {
				t.Errorf("%d do not fit", len(d.Misfits))
			}
			tp, err := d.Throughput()
			all, err2 := d.Neighbours()
			b, err3 := d.Bisection()
			if c.throughput == "" {
				if err != nil || err2 != nil || err3 != nil || tp.LowBy != ByRandom || b.Low == nil {
					t.Errorf("%+v, %+v, %+v, %v, %v, %v", tp, all, b, err, err2, err3)
				}
				return
			}
			bracket(t, "throughput", tp.Bracket, err, c.throughput)
			bracket(t, "all groups by minimal ways", all.Minimal, err2, c.minimal)
			bracket(t, "bisection", b, err3, c.bisection)
			h, err := d.Hops()
			if n := len(h.Pairs); err != nil || h.CutOff != 0 || h.Pairs[n-1] != (topology.HopCount{Switches: 4,
				Pairs: int64(c.hops)}) {
				t.Errorf("hops %+v, %v", h, err)
			}
		})
	}
}

// Two machines whose routers do not have as many global cables each. The upper bound holds for any layout, and it is reached for
// these.
func TestPublishedUneven(t *testing.T) {
	sized(t)
	t.Parallel()
	for name, c := range map[string]struct {
		groups, between int
		cables          int // between groups
		global          string
		throughput      string
		router          func(n int) int // that has cable n of a group to others
		unfit           int
	}{
		// Atchley and others, Frontier: Exploring Exascale, SC23: 74 compute groups of 32 switches, 12.8 TB/s in and 7.3 TB/s
		// to the
		// others, 57 %, and 270 TB/s in all one way: 10804 cables of 25 GB/s. Ways by its 6 groups of other kinds are left out.
		// The paper does not say at which switches the cables are: laid in turn they are as even as can be.
		"Frontier": {74, 4, 10804, "128/73", "37/128", func(n int) int { return n % 32 }, 0},
		// Allcock and others, Aurora, arXiv 2509.08207: 166 compute groups, 84992 endpoints, 2 links between each two groups,
		// and
		// 1.37 PB/s in both directions: 27390 cables of 2 x 25 GB/s. By 2.2.2 each switch of a group has 10 of them, and the
		// switches 11 to 15 have 10 more together. So these five have one more than the 11 of cables that are laid in turn.
		"Aurora": {166, 2, 27390, "256/165", "83/256", func(n int) int {
			if n < 320 {
				return n % 32
			}
			return 10 + n%5
		}, 166 * 5},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := of(classic(16, 32, 1, c.groups))
			x.p.Links = slices.DeleteFunc(x.p.Links, func(l topology.Link) bool { return x.told[l.A] != x.told[l.B] })
			local := len(x.p.Links)
			lay(&x.p, c.groups, c.between, func(g, n int) string { return fmt.Sprintf("g%dr%d", g, c.router(n)) })
			d := read(t, x.p, x.told)
			if d.Unfit != c.unfit || d.Least != c.between || d.Most != c.between || len(x.p.Links)-local != c.cables {
				t.Errorf("%d global cables, from %d to %d between two groups", len(x.p.Links)-local, d.Least, d.Most)
			}
			b, err := d.Blocking()
			if err != nil || b.Global.Cmp(q(c.global)) != 0 {
				t.Errorf("blocking %+v, %v", b, err)
			}
			tp, err := d.Throughput()
			bracket(t, "throughput", tp.Bracket, err, c.throughput)
		})
	}
}
