// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"fmt"
	"slices"
	"testing"
)

func TestPatterns(t *testing.T) {
	for _, c := range []struct {
		name string
		of   Pattern
		want string
	}{
		{"shift", Shift(4), "[[{0 1} {1 2} {2 3} {3 0}] [{0 2} {1 3} {2 0} {3 1}] [{0 3} {1 0} {2 1} {3 2}]]"},
		{"shift of one", Shift(1), "[]"},
		{"ring", Ring(3), "[[{0 1} {1 2} {2 0}]]"},
		{"recursive doubling", RecursiveDoubling(4), "[[{0 1} {1 0} {2 3} {3 2}] [{0 2} {1 3} {2 0} {3 1}]]"},
		{"recursive doubling of 6", RecursiveDoubling(6),
			"[[{0 1} {2 3}] [{1 3} {3 1} {4 5} {5 4}] [{1 4} {3 5} {4 1} {5 3}] [{1 0} {3 2}]]"},
		{"recursive doubling of one", RecursiveDoubling(1), "[]"},
		{"2 dimensions", Neighbours(2, 3), "[[{0 3} {0 3} {0 1} {0 2} {1 4} {1 4} {1 2} {1 0} {2 5} {2 5} {2 0} {2 1} " +
			"{3 0} {3 0} {3 4} {3 5} {4 1} {4 1} {4 5} {4 3} {5 2} {5 2} {5 3} {5 4}]]"},
		{"a dimension of one", Neighbours(3, 1), "[[{0 1} {0 2} {1 2} {1 0} {2 0} {2 1}]]"},
	} {
		if got := fmt.Sprint(slices.Collect(c.of)); got != c.want {
			t.Errorf("%s: %s\nwant %s", c.name, got, c.want)
		}
	}
	// In 3 dimensions rank 13 is in the middle of a cube of 27.
	var to []int
	for _, p := range slices.Collect(Neighbours(3, 3, 3))[0] {
		if p.From == 13 {
			to = append(to, p.To)
		}
	}
	if !slices.Equal(to, []int{22, 4, 16, 10, 14, 12}) {
		t.Errorf("the middle of a cube sends to %v", to)
	}
}

// Every pattern stops when it is told to.
func TestStop(t *testing.T) {
	for _, p := range []Pattern{Shift(6), Ring(6), RecursiveDoubling(6), RecursiveDoubling(8)} {
		for range Rounds(p, upTo(8)) {
			break
		}
		for range Sum(Rounds(p, upTo(8))) {
			break
		}
	}
}

// The first numbers of SplitMix64 from seed 0, as its authors' program gives them.
func TestSplitMix(t *testing.T) {
	r := &splitMix{}
	for _, want := range []uint64{0xe220a8397b1dcdaf, 0x6e789e6aa1b965f4, 0x06c45d188009454f, 0xf88bb8a8724c81ec} {
		if got := r.next(); got != want {
			t.Fatalf("%#x, want %#x", got, want)
		}
	}
}

// Below 2^63+1 nearly half of the numbers have to be drawn again.
func TestDrawnAgain(t *testing.T) {
	r, raw := &splitMix{1}, &splitMix{1}
	for range 100 {
		x := raw.next()
		for x < 1<<63-1 {
			x = raw.next()
		}
		if got := r.below(1<<63 + 1); got != x%(1<<63+1) {
			t.Fatalf("%d of %d", got, x)
		}
	}
}

// Each of the 24 orders of 4 comes as often as the others: with 23 degrees of freedom chi squared is above 49.7 once in 1000.
func TestPermutation(t *testing.T) {
	const draws = 24000
	times := map[string]int{}
	r := &splitMix{7}
	for range draws {
		times[fmt.Sprint(shuffled(4, r))]++
	}
	chi := 0.0
	for _, n := range times {
		chi += float64((n-draws/24)*(n-draws/24)) / (draws / 24)
	}
	if len(times) != 24 || chi > 49.7 {
		t.Errorf("%d orders, chi squared %.1f", len(times), chi)
	}
	a, b := slices.Collect(Permutation(50, 1))[0], slices.Collect(Permutation(50, 1))[0]
	if !slices.Equal(a, b) || slices.Equal(a, slices.Collect(Permutation(50, 2))[0]) || len(a) < 40 {
		t.Error("a seed does not say which")
	}
	to := map[int]bool{}
	for _, p := range a {
		if to[p.To] || p.From == p.To {
			t.Errorf("%v", p)
		}
		to[p.To] = true
	}
}

func TestBisect(t *testing.T) {
	for _, p := range []int{2, 7, 10} {
		seen := map[int]bool{}
		for _, q := range bisect(p, &splitMix{3}) {
			seen[q.From], seen[q.To] = true, true
		}
		if len(seen) != p/2*2 {
			t.Errorf("of %d ranks %d are in it", p, len(seen))
		}
	}
	draws, out := &splitMix{3}, map[int]bool{} // which of an odd number are left out
	for range 200 {
		left := 21
		for _, q := range bisect(7, draws) {
			left -= q.From + q.To
		}
		out[left] = true
	}
	if len(out) != 7 {
		t.Errorf("only %v are ever left out", out)
	}
}

func TestOrders(t *testing.T) {
	// Two rails at once, of which the second has no rank 2, and two ranks that share a terminal.
	got := slices.Collect(Rounds(Shift(3), []int{5, 5, 6}, []int{7, 8}))
	want := "[[{5 6 0} {6 5 0} {7 8 0}] [{5 6 0} {6 5 0} {8 7 0}]]"
	if fmt.Sprint(got) != want {
		t.Errorf("%v, want %s", got, want)
	}
	if all := slices.Collect(Sum(Rounds(Shift(3), upTo(3)))); len(all) != 6 {
		t.Errorf("all pairs of 3 are %v", all)
	}
}
