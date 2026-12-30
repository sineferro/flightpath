// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"errors"
	"fmt"
	"math/big"
	"slices"
	"testing"
	"time"
)

// full gives a switch a table by a rule for each terminal.
func (b *build) full(name string, port func(d int) int) {
	table := []uint8{NoPort}
	for d := range b.Terminals {
		table = append(table, uint8(port(d)))
	}
	b.Switches[b.at[name]].Table = table
}

// kary is a full fat-tree of three tiers of switches with k ports, with k^3/4 terminals, by D-mod-K.
func kary(k int) *build {
	b, h := &build{}, k/2
	edge := func(pod, i int) string { return fmt.Sprintf("e%d-%d", pod, i) }
	middle := func(pod, i int) string { return fmt.Sprintf("m%d-%d", pod, i) }
	for pod := range k {
		for i := range h {
			b.add(edge(pod, i), h, "1")
			b.Switches[b.at[edge(pod, i)]].Level = 1
		}
	}
	for pod := range k {
		for i := range h {
			b.add(middle(pod, i), 0, "1")
			for j := range h {
				b.Cables = append(b.Cables, Cable{End{edge(pod, j), h + i + 1}, End{middle(pod, i), j + 1}, q("1")})
			}
		}
	}
	for c := range h * h {
		core := fmt.Sprint("c", c)
		b.add(core, 0, "1")
		for pod := range k {
			b.Cables = append(b.Cables, Cable{End{middle(pod, c/h), h + c%h + 1}, End{core, pod + 1}, q("1")})
		}
		b.full(core, func(d int) int { return d/(h*h) + 1 })
	}
	for pod := range k {
		for i := range h {
			b.full(edge(pod, i), func(d int) int {
				if d/h == pod*h+i {
					return d%h + 1
				}
				return h + d%h + 1
			})
			b.full(middle(pod, i), func(d int) int {
				if d/(h*h) == pod {
					return d/h%h + 1
				}
				return h + d/h%h + 1
			})
		}
	}
	return b
}

// railed has so many rails, each a full fat-tree of its own of 36 leaves with 36 hosts: 1296 hosts. orders has
// host h at terminal rail*1296+h.
func railed(rails int) (b *build, orders [][]int) {
	const size, all = 36, 36 * 36
	b = &build{}
	for r := range rails {
		for l := range size {
			b.add(fmt.Sprintf("l%d-%d", r, l), size, "1")
		}
		orders = append(orders, upTo(all * (r + 1))[all*r:])
	}
	for r := range rails {
		for s := range size {
			spine := fmt.Sprintf("s%d-%d", r, s)
			b.add(spine, 0, "1")
			for l := range size {
				b.Cables = append(b.Cables, Cable{End{fmt.Sprintf("l%d-%d", r, l), size + s + 1}, End{spine, l + 1}, q("1")})
			}
			b.full(spine, func(d int) int { return d%all/size + 1 })
		}
		for l := range size {
			b.full(fmt.Sprintf("l%d-%d", r, l), func(d int) int {
				if d/all != r {
					return NoPort
				}
				if d%all/size == l {
					return d%size + 1
				}
				return size + d%size + 1
			})
		}
	}
	return b, orders
}

// took is the time of a part of a test, for the log alone.
func took(t *testing.T, what string, do func()) {
	begun := time.Now()
	do()
	t.Logf("%s: %v", what, time.Since(begun).Round(time.Millisecond))
}

func TestSize(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("some seconds")
	}
	t.Run("rails", func(t *testing.T) {
		b, orders := railed(8)
		n := network(t, b.Parts)
		took(t, "all-to-all of 1296 hosts on 8 rails, in sum", func() {
			l, err := n.Load(Sum(Rounds(Shift(1296), orders...)))
			if err != nil || l.Kept().RatString() != "1" {
				t.Fatal(l, err)
			}
			// Over a cable up go the pairs of 36 senders with the 35 receivers of its number on other leaves.
			if worst := l.Worst(1)[0]; worst.Flows != 1295 || l.flows[n.channel(End{"l0-0", 37})] != 36*35 {
				t.Errorf("worst %+v", worst)
			}
		})
		took(t, "the fair rates of 50 rounds of it", func() {
			rounds := 0
			for flows := range Rounds(Shift(1296), orders...) {
				fair, err := n.Fair(flows)
				if err != nil {
					t.Fatal(err)
				}
				if slices.ContainsFunc(rats(fair.Rates), func(r string) bool { return r != "1" }) {
					t.Fatal("a round is not free")
				}
				if rounds++; rounds == 50 {
					break
				}
			}
		})
	})
	t.Run("three tiers", func(t *testing.T) {
		b := kary(36)
		var n *Network
		took(t, "to check 11664 terminals", func() { n = network(t, b.Parts) })
		order := upTo(11664)
		took(t, "the fair rates of a permutation", func() {
			for flows := range Rounds(Permutation(len(order), 1), order) {
				l, err := n.Load(slices.Values(flows))
				if err != nil {
					t.Fatal(err)
				}
				fair, err := n.Fair(flows)
				if err != nil || slices.MinFunc(fair.Rates, (*big.Rat).Cmp).Cmp(l.Equal()) != 0 {
					t.Fatal(err)
				}
			}
		})
		took(t, "20 random bisections", func() {
			e, err := n.EffectiveBisection(order, 20, 1)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("effective bisection bandwidth %s, fair %s", e.Effective.Mean.FloatString(4), e.Fair.Mean.FloatString(4))
		})
		took(t, "all ways", func() {
			for f := range n.Faults() {
				t.Fatalf("%+v", f)
			}
		})
		took(t, "deadlock", func() {
			if c, err := n.Deadlock(); c != nil || err != nil {
				t.Fatal(c, err)
			}
		})
	})
	t.Run("eight levels on lanes of their own", func(t *testing.T) {
		b := kary(24)
		b.SL = func(slid, dlid uint16) (uint8, bool) { return uint8((slid + dlid) % 8), true }
		lanes := map[[2]uint8][16]uint8{}
		for in := range uint8(25) {
			for out := range uint8(25) {
				lanes[[2]uint8{in, out}] = identity()
			}
		}
		for i := range b.Switches {
			b.Switches[i].Lanes = lanes
		}
		n := network(t, b.Parts)
		took(t, "deadlock of 3456 terminals with SL2VL tables", func() {
			if c, err := n.Deadlock(); c != nil || err != nil {
				t.Fatal(c, err)
			}
		})
	})
}

func TestTooMuch(t *testing.T) {
	lower := func(bound *int, to int) {
		before := *bound
		t.Cleanup(func() { *bound = before })
		*bound = to
	}
	n, loop := network(t, fatTree(2, 3, 1).Parts), network(t, around(8).Parts)
	flows := []Flow{{From: 0, To: 3}, {From: 1, To: 4}, {From: 2, To: 1}, {From: 5, To: 3}}
	if _, err := n.Fair(flows); err != nil {
		t.Error(err)
	}
	enough := maxWork
	maxWork = 20 // two bisections may pass as many, and one 12 at most
	if _, err := n.EffectiveBisection(upTo(6), 1, 1); err != nil {
		t.Errorf("one bisection: %v", err)
	}
	if _, err := n.EffectiveBisection(upTo(6), 9, 1); !errors.Is(err, ErrSize) {
		t.Errorf("nine bisections: %v", err)
	}
	maxWork = enough
	lower(&maxDigits, 1)
	if _, err := n.Fair(flows[:3]); err != nil {
		t.Errorf("rates that are not divided again: %v", err)
	}
	if _, err := n.Fair(append(flows, Flow{From: 0, To: 4}, Flow{From: 1, To: 3})); !errors.Is(err, ErrSize) {
		t.Errorf("a denominator: %v", err)
	}
	// The flows pass 4, 4, 2 and 2 cables.
	lower(&maxPassed, 11)
	if _, err := n.Fair(flows); !errors.Is(err, ErrSize) {
		t.Errorf("flows to keep: %v", err)
	}
	lower(&maxSearch, 0)
	if c, err := loop.Deadlock(); err != nil || c == nil || c.Shortest {
		t.Errorf("a search given up: %+v, %v", c, err)
	}
	lower(&maxWork, 11)
	if _, err := n.Load(slices.Values(flows)); !errors.Is(err, ErrSize) {
		t.Errorf("flows to add up: %v", err)
	}
	if _, err := loop.Deadlock(); !errors.Is(err, ErrSize) {
		t.Errorf("pairs: %v", err)
	}
	maxWork = 12
	if _, err := n.Load(slices.Values(flows)); err != nil {
		t.Errorf("just as many as may be: %v", err)
	}
}
