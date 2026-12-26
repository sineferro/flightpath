// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"iter"
	"math/bits"
)

// Pair is a message between two ranks. A pattern is rounds of them: what is in one round is sent at once.
type Pair struct{ From, To int }

// Pattern gives the rounds of an operation in turn.
type Pattern = iter.Seq[[]Pair]

func once(round []Pair) Pattern { return func(yield func([]Pair) bool) { yield(round) } }

// Shift is all-to-all as a linear shift: in round k = 1 .. p-1 rank i sends to rank i+k mod p.
func Shift(p int) Pattern {
	return func(yield func([]Pair) bool) {
		for k := 1; k < p; k++ {
			round := make([]Pair, p)
			for i := range round {
				round[i] = Pair{i, (i + k) % p}
			}
			if !yield(round) {
				return
			}
		}
	}
}

// Ring is one of the 2(p-1) rounds of an allreduce by ring, which all have the same pairs: rank i sends to rank i+1 mod p.
func Ring(p int) Pattern {
	return func(yield func([]Pair) bool) {
		for round := range Shift(p) {
			yield(round)
			return
		}
	}
}

// RecursiveDoubling is allreduce in rounds in which ranks 2^k apart exchange. Where p is no power of 2, the first 2r ranks, r
// being what is over, first send to their neighbour in twos, sit out, and get the result last.
func RecursiveDoubling(p int) Pattern {
	return func(yield func([]Pair) bool) {
		if p < 2 {
			return
		}
		full := 1 << (bits.Len(uint(p)) - 1) // #nosec G115 -- above 1
		over := p - full
		rank := func(i int) int {
			if i < over {
				return 2*i + 1
			}
			return i + over
		}
		var in, out []Pair
		for i := range over {
			in, out = append(in, Pair{2 * i, 2*i + 1}), append(out, Pair{2*i + 1, 2 * i})
		}
		if over > 0 && !yield(in) {
			return
		}
		for apart := 1; apart < full; apart *= 2 {
			round := make([]Pair, full)
			for i := range round {
				round[i] = Pair{rank(i), rank(i ^ apart)}
			}
			if !yield(round) {
				return
			}
		}
		if over > 0 {
			yield(out)
		}
	}
}

// Neighbours is the exchange with both neighbours in each dimension at once, on a grid that closes on itself and in which the
// last dimension runs fastest, as in MPI_Cart_create. In a dimension of 2 both neighbours are the same rank, which is
// sent to twice, and in one of 1 there are none.
func Neighbours(dims ...int) Pattern {
	p := 1
	for _, d := range dims {
		p *= d
	}
	var round []Pair
	for i := range p {
		stride := p
		for _, d := range dims {
			stride /= d
			at := i / stride % d
			if d > 1 {
				round = append(round, Pair{i, i + ((at+1)%d-at)*stride}, Pair{i, i + ((at+d-1)%d-at)*stride})
			}
		}
	}
	return once(round)
}

// Permutation has each rank send to that of a permutation drawn from all, each as likely. A rank that draws itself sends
// nothing. The same seed gives the same one.
func Permutation(p int, seed uint64) Pattern {
	var round []Pair
	for i, to := range shuffled(p, &splitMix{seed}) {
		if i != to {
			round = append(round, Pair{i, to})
		}
	}
	return once(round)
}

// bisect sends from each rank of a random half to one of the other half. With an odd number one rank is left out.
func bisect(p int, r *splitMix) (round []Pair) {
	all := shuffled(p, r)
	for i := range p / 2 {
		round = append(round, Pair{all[i], all[p/2+i]})
	}
	return round
}

// shuffled is 0 .. p-1 in an order drawn by the method of Fisher and Yates, in the form that fills a list from its beginning.
func shuffled(p int, r *splitMix) []int {
	all := make([]int, p)
	for i := range all {
		j := int(r.below(uint64(i) + 1)) // #nosec G115 -- at most i
		all[i], all[j] = all[j], i
	}
	return all
}

// splitMix is SplitMix64, so that a seed means the same for ever: the step of Steele, Lea and Flood (OOPSLA 2014) with the mixing
// of Vigna's splitmix64.c (2015).
type splitMix struct{ state uint64 }

func (r *splitMix) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
	z = (z ^ z>>27) * 0x94d049bb133111eb
	return z ^ z>>31
}

// below draws again where the numbers left over would favour the low ones (Lemire 2019, algorithm 3).
func (r *splitMix) below(n uint64) uint64 {
	for {
		if x := r.next(); x >= -n%n {
			return x % n
		}
	}
}

// Rounds lays a pattern on terminals: rank i is at order[i]. Several orders are as many patterns at once, such as one for each
// rail. Ranks at one terminal need no network. A pair with a rank that an order has not is left out.
func Rounds(p Pattern, orders ...[]int) iter.Seq[[]Flow] {
	return func(yield func([]Flow) bool) {
		for round := range p {
			flows := make([]Flow, 0, len(round)*len(orders))
			for _, order := range orders {
				for _, q := range round {
					if max(q.From, q.To) < len(order) && order[q.From] != order[q.To] {
						flows = append(flows, Flow{From: order[q.From], To: order[q.To]})
					}
				}
			}
			if !yield(flows) {
				return
			}
		}
	}
}

// Sum is the flows of all rounds, as if all were sent at once. Of an all-to-all it is the same for every order of the ranks:
// Network.InStep is not.
func Sum(rounds iter.Seq[[]Flow]) iter.Seq[Flow] {
	return func(yield func(Flow) bool) {
		for round := range rounds {
			for _, f := range round {
				if !yield(f) {
					return
				}
			}
		}
	}
}
