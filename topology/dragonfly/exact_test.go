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

// The exact worst case of small ones, by going through all traffic. Neither bound is always reached.
func TestExactWorstCase(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		parts
		want     string
		twoPhase string
	}{
		"a ring of six":           {of(classic(1, 2, 1, 3)), "2/3", "3/5"},
		"two groups":              {of(classic(1, 2, 1, 2)), "1", "2/3"},
		"two groups of three":     {of(classic(1, 3, 1, 2)), "1", "1"},
		"both cables at a router": {of(classic(1, 2, 2, 3)), "3/4", "3/5"},
		"one at each router":      {of(spreadOut()), "1", "3/5"},
		"with spines":             {of(plus(1, 2, 2, 1, 3)), "3/4", "3/4"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			o := newOracle(c.p)
			exact := o.worst()
			t.Logf("%d corners, %d pivots", o.corners, o.pivots)
			if exact.Cmp(q(c.want)) != 0 {
				t.Errorf("%s, want %s", exact.RatString(), c.want)
			}
			d := read(t, c.p, c.told)
			low, err := d.twoPhase()
			if err != nil || low.Cmp(q(c.twoPhase)) != 0 {
				t.Errorf("by a random router %v, %v, want %s", low, err, c.twoPhase)
			}
			holds(t, d, exact)
		})
	}
}

// spreadOut is the one before with the two cables between two groups at different routers, which carries more.
func spreadOut() (topology.Parts, map[string]string) {
	p, told := classic(1, 2, 2, 3)
	p.Links = slices.DeleteFunc(p.Links, func(l topology.Link) bool { return told[l.A] != told[l.B] })
	lay(&p, 3, 2, func(g, n int) string { return fmt.Sprintf("g%dr%d", g, n%2) })
	return p, told
}

func holds(t *testing.T, d *Dragonfly, exact *big.Rat) {
	t.Helper()
	tp, err := d.Throughput()
	if err != nil {
		if exact.Sign() != 0 {
			t.Errorf("%v, and %v is carried", err, exact)
		}
		return
	}
	if tp.Low.Cmp(exact) > 0 || tp.High.Cmp(exact) < 0 {
		t.Errorf("throughput from %v to %v is %v", tp.Low, tp.High, exact)
	}
	if low, err := d.twoPhase(); err == nil && low.Cmp(exact) > 0 {
		t.Errorf("by a random router %v, which is more than %v", low, exact)
	}
	if busy := d.busy(); len(busy) > 1 {
		if _, high := d.shift(busy); high.Cmp(exact) < 0 {
			t.Errorf("by global cables %v, which is less than %v", high, exact)
		}
	}
}

// Small ones with cables down, moved and doubled, terminals gone and groups told wrongly: the bounds hold the exact figure.
func TestBoundsOfTheDamaged(t *testing.T) {
	t.Parallel()
	for part := range 4 {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(7, uint64(part)))
			uneven := 0
			for range 12 {
				x := []parts{of(classic(1, 2, 1, 3)), of(classic(1, 3, 1, 2)), of(classic(1, 2, 2, 3)), of(plus(1, 2, 1, 2, 3)),
					of(classic(2, 2, 1, 2))}[r.IntN(5)]
				damage(r, &x)
				d, err := Read(x.p, x.told)
				if err != nil {
					t.Fatal(err)
				}
				if !d.Whole() {
					uneven++
				}
				holds(t, d, newOracle(x.p).worst())
			}
			if uneven < 3 {
				t.Errorf("only %d that do not fit", uneven)
			}
		})
	}
}

func damage(r *rand.Rand, x *parts) {
	any := func() string { return x.p.Switches[r.IntN(len(x.p.Switches))].Name }
	for range 1 + r.IntN(3) {
		l := &x.p.Links[r.IntN(len(x.p.Links))]
		switch r.IntN(5) {
		case 0, 1:
			l.Down = true
		case 2:
			if to := any(); to != l.A {
				l.B = to
			}
		case 3:
			if a, b := any(), any(); a != b {
				x.p.Links = append(x.p.Links, link(a, b, 1, one)...)
			}
		case 4:
			x.p.Terminals[r.IntN(len(x.p.Terminals))].Down = true
		}
	}
	if r.IntN(5) == 0 {
		x.told[any()] = "g0"
	}
}

// Every flow between two sets of terminals is at least what the lower bound leaves them, also with unlike rates and with
// global cables laid anyhow.
func TestNoFlowIsBelowTheBound(t *testing.T) {
	t.Parallel()
	rates := []*big.Rat{one, q("2"), q("1/2"), q("4/3")}
	for part := range 4 {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(11, uint64(part)))
			for range 25 {
				x := []parts{of(classic(2, 4, 2, 9)), of(classic(2, 4, 2, 5)), of(classic(3, 6, 1, 4)), of(plus(3, 3, 3, 2,
					4))}[r.IntN(4)]
				for i := range x.p.Links {
					l := &x.p.Links[i]
					if l.Rate = rates[r.IntN(2)]; x.told[l.A] != x.told[l.B] && r.IntN(2) == 0 {
						l.A = fmt.Sprint(l.A[:3], r.IntN(3)) // another router or spine of the same group
					}
					l.Down = r.IntN(40) == 0
				}
				for i := range x.p.Terminals {
					x.p.Terminals[i].Rate = rates[r.IntN(4)]
					x.p.Terminals[i].Down = r.IntN(20) == 0
				}
				d := read(t, x.p, x.told)
				tp, err := d.Throughput()
				if err != nil {
					continue
				}
				low, err := d.twoPhase()
				if err != nil || low.Cmp(tp.High) > 0 {
					t.Fatalf("by a random router %v, %v, and no more than %v", low, err, tp.High)
				}
				for range 20 {
					var side [2][]string
					keep := r.IntN(3) // of whole groups, whole routers or anyhow
					sides := map[string]int{}
					for _, x := range x.p.Terminals {
						key := []string{x.Switch[:2], x.Switch, x.Name}[keep]
						if _, known := sides[key]; !known {
							sides[key] = r.IntN(3)
						}
						if i := sides[key]; i < 2 {
							side[i] = append(side[i], x.Name)
						}
					}
					f, err := d.Fabric.Flow(topology.AnyWay, side[0], side[1])
					if err == nil && f.Share().Cmp(tp.Low) < 0 {
						t.Errorf("a flow of %v, below %v (%s)", f.Share(), tp.Low, tp.LowBy)
					}
				}
			}
		})
	}
}

// The bound worked out cable by cable on a whole dragonfly is the formula of its plan, whatever the layout, as long as each
// router has as many global cables.
func TestFormulaIsWhatTheCablesSay(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 9))
	for _, n := range [][5]int{ // p, a, s, h, g
		{2, 4, 0, 2, 9}, {1, 5, 0, 2, 11}, {3, 4, 0, 3, 5}, {2, 3, 0, 4, 7}, {1, 2, 0, 1, 2}, {5, 6, 0, 1, 7},
		{2, 2, 2, 2, 5}, {3, 2, 3, 2, 4}, {1, 4, 2, 3, 7}, {4, 1, 3, 2, 3}, {5, 3, 2, 1, 3},
		{3, 6, 0, 3, 13}, {2, 4, 0, 5, 9}, {2, 3, 2, 5, 7}, // these have ports left over
	} {
		var x parts
		if n[2] == 0 {
			x = of(classic(n[0], n[1], n[3], n[4]))
		} else {
			x = of(plus(n[0], n[1], n[2], n[3], n[4]))
		}
		design := Design{Terminals: n[0], Routers: n[1], Spines: n[2], Global: n[3], Groups: n[4], Trunk: 1,
			Rates: Rates{q("3/2"), q("2"), q("3")}}
		for i := range x.p.Terminals {
			x.p.Terminals[i].Rate = design.Rates.Terminal
		}
		if design.ports()%(n[4]-1) > 0 { // the cables that each two groups can have, by the routers or spines in turn
			x.p.Links = slices.DeleteFunc(x.p.Links, func(l topology.Link) bool { return x.told[l.A] != x.told[l.B] })
			lay(&x.p, n[4], design.between(), func(g, i int) string {
				if n[2] > 0 {
					return fmt.Sprintf("g%ds%d", g, i%n[2])
				}
				return fmt.Sprintf("g%dr%d", g, i%n[1])
			})
		}
		// Two global cables of one group change their ends there.
		for range 50 {
			i, j := r.IntN(len(x.p.Links)), r.IntN(len(x.p.Links))
			a, b := &x.p.Links[i], &x.p.Links[j]
			if x.told[a.A] == x.told[b.A] && x.told[a.A] != x.told[a.B] && x.told[b.A] != x.told[b.B] {
				a.A, b.A = b.A, a.A
			}
		}
		for i, l := range x.p.Links {
			if x.p.Links[i].Rate = design.Rates.Local; x.told[l.A] != x.told[l.B] {
				x.p.Links[i].Rate = design.Rates.Global
			}
		}
		f, err := design.Figures()
		if err != nil {
			t.Fatal(err)
		}
		d := read(t, x.p, x.told)
		low, err := d.twoPhase()
		if err != nil || !d.Whole() || low.Cmp(f.Throughput.Low) != 0 {
			t.Errorf("%v: %v by the cables and %v by the formula, %v, %v", n, low, f.Throughput.Low, err, d.Misfits)
		}
		all, err := d.Neighbours()
		if err != nil || all.Any.High.Cmp(f.Throughput.High) != 0 || all.Minimal.High.Cmp(f.Minimal) != 0 {
			t.Errorf("%v: on the neighbours %+v, %v, and by the formula %v and %v", n, all, err, f.Throughput.High, f.Minimal)
		}
		b, err := d.Blocking()
		if err != nil || b.Local.Cmp(f.Blocking.Local) != 0 || b.Global.Cmp(f.Blocking.Global) != 0 {
			t.Errorf("%v: blocking %+v, %v, and by the formula %+v", n, b, err, f.Blocking)
		}
		if int64(len(x.p.Links)) != f.Local+f.Global || int64(len(x.p.Terminals)) != f.Terminals ||
			int64(len(x.p.Switches)) != f.Switches {
			t.Errorf("%v: the numbers of %+v", n, f)
		}
	}
	// With 3, 2, 1 and 0 of them on the routers of a group the cables say less.
	x := of(classic(2, 4, 3, 7))
	x.p.Links = slices.DeleteFunc(x.p.Links, func(l topology.Link) bool { return x.told[l.A] != x.told[l.B] })
	lay(&x.p, 7, 1, func(g, n int) string { return fmt.Sprintf("g%dr%d", g, []int{0, 0, 0, 1, 1, 2}[n]) })
	d := read(t, x.p, x.told)
	low, err := d.twoPhase()
	mean := q("28/52") // a g / (2 p (2 g - 1))
	if err != nil || low.Cmp(mean) >= 0 || d.Whole() {
		t.Errorf("uneven routers: %v, %v, and by the mean %v", low, err, mean)
	}
}
