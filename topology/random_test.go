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

// within says that a proved bracket holds the true figure, and is that figure if it claims to be exact.
func within(t *testing.T, what string, b Bracket, truth *big.Rat, p Parts) {
	t.Helper()
	if b.Low != nil && b.Low.Cmp(truth) > 0 || b.High.Cmp(truth) < 0 {
		t.Errorf("%s: %v to %v (%s, %s), and it is %v\n%+v", what, b.Low, b.High, b.LowBy, b.HighBy, truth, p)
	}
}

func TestAgainstBruteForce(t *testing.T) {
	t.Parallel()
	for part := range uint64(4) {
		t.Run(fmt.Sprint(part), func(t *testing.T) {
			t.Parallel()
			againstBruteForce(t, 150*part, 150*(part+1))
		})
	}
}

func againstBruteForce(t *testing.T, seed, end uint64) {
	seen, exact := map[string]int{}, map[string]int{}
	for ; seed < end; seed++ {
		p := anyFabric(rand.New(rand.NewPCG(seed, 1)))
		if len(p.Switches) > 7 {
			continue
		}
		f, n := build(t, p), newNaive(p)
		whole := !slices.ContainsFunc(n.terminals, func(t naiveTerminal) bool { return t.rate%12 != 0 })
		for _, w := range []Ways{AnyWay, UpDown} {
			if _, err := f.graph(w); err != nil {
				if !errors.Is(err, ErrLevels) || w == AnyWay {
					t.Fatal(err)
				}
				continue
			}
			cuts := n.cuts(w)
			r := rand.New(rand.NewPCG(seed, 2))
			for range 4 {
				side, sets := make([]int, len(n.terminals)), [3][]string{}
				for i, x := range n.terminals {
					side[i] = r.IntN(3)
					sets[side[i]] = append(sets[side[i]], x.name)
				}
				got, err := f.Flow(w, sets[1], sets[2])
				if len(sets[1]) == 0 || len(sets[2]) == 0 {
					if !errors.Is(err, ErrNoTerminals) {
						t.Fatalf("a flow with an empty side: %v", err)
					}
				} else if want := n.flow(cuts, side); err != nil || got.Rate.Cmp(want) != 0 {
					t.Fatalf("seed %d, ways %d: flow %v, %v, and it is %v\n%+v", seed, w, got.Rate, err, want, p)
				}
			}
			hops(t, f, n, w)
			if len(n.terminals) < 2 || len(n.terminals) > 7 {
				continue
			}
			b, err := f.Bisection(w)
			if err != nil {
				t.Fatal(err)
			}
			within(t, "bisection", b, n.bisection(w), p)
			name := []string{"any way", "up and down"}[w]
			seen["bisection, "+name]++
			if _, ok := b.Exact(); ok {
				exact["bisection, "+name]++
			}
			tp, err := f.Throughput(w)
			if errors.Is(err, ErrCutOff) != cutOff(n, w) {
				t.Fatalf("seed %d: %v, and cut off is %v", seed, err, cutOff(n, w))
			}
			if err != nil || !whole {
				continue
			}
			if truth := n.worst(w); truth != nil {
				within(t, "throughput, "+name, tp.Bracket, truth, p)
				seen["throughput, "+name]++
				if _, ok := tp.Exact(); ok {
					exact["throughput, "+name]++
				}
			}
		}
		if n := newNaive(p); len(n.terminals) > 1 && len(n.terminals) < 7 {
			b, err := f.BisectionOfAll()
			if err != nil {
				t.Fatal(err)
			}
			within(t, "bisection of all", b, n.bisectionOfAll(), p)
			seen["bisection of all"]++
			if _, ok := b.Exact(); ok {
				exact["bisection of all"]++
			}
		}
	}
	t.Log("looked at", seen, "of which exact", exact)
	for what, n := range seen {
		if n < 20 || exact[what] < n/4 {
			t.Errorf("%s: %d looked at and %d exact: too few to say anything", what, n, exact[what])
		}
	}
}

func cutOff(n *naive, w Ways) bool {
	for _, a := range n.terminals {
		for _, b := range n.terminals {
			if a.at != b.at && len(n.ways(w, a.at, b.at)) == 0 {
				return true
			}
		}
	}
	return false
}

// hops compares the histogram with the ways that following the cables finds.
func hops(t *testing.T, f *Fabric, n *naive, w Ways) {
	t.Helper()
	want, off := map[int]int64{}, int64(0)
	all := int64(len(n.p.Terminals))
	off = all * (all - 1) / 2
	for i, a := range n.terminals {
		for _, b := range n.terminals[:i] {
			least := 0
			for _, way := range n.ways(w, a.at, b.at) {
				if least == 0 || len(way)+1 < least {
					least = len(way) + 1
				}
			}
			if least > 0 {
				want[least]++
				off--
			}
		}
	}
	h, err := f.Hops(w)
	if err != nil || h.CutOff != off || len(h.Pairs) != len(want) {
		t.Fatalf("hops %+v, %v, and they are %v with %d cut off", h, err, want, off)
	}
	for _, p := range h.Pairs {
		if want[p.Switches] != p.Pairs {
			t.Fatalf("hops %+v, and they are %v", h, want)
		}
	}
}
