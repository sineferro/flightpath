// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"cmp"
	"container/heap"
	"fmt"
	"iter"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/topology"
)

// Load is how many flows each channel has.
type Load struct {
	n     *Network
	flows []int64
}

// Load adds up flows of the same weight. A flow without a way is an error.
func (n *Network) Load(flows iter.Seq[Flow]) (*Load, error) {
	l := &Load{n, make([]int64, len(n.to))}
	var way []int32
	var err error
	work := 0
	for f := range flows {
		if way, err = n.lay(way[:0], f); err != nil {
			return nil, err
		}
		if work += len(way); work > maxWork {
			return nil, fmt.Errorf("routes: %w: the flows pass more than %d cables", ErrSize, maxWork)
		}
		for _, c := range way {
			l.flows[c]++
		}
	}
	return l, nil
}

// Use is a channel, its flows, and what each of them has if they share it evenly.
type Use struct {
	Channel
	Flows int64
	Share *big.Rat
}

// Worst is the channels with the least share, those between switches before those at terminals of the same share.
func (l *Load) Worst(most int) []Use {
	var used []int32
	for c, flows := range l.flows {
		if flows > 0 {
			used = append(used, int32(c)) // #nosec G115 -- as many as channels
		}
	}
	slices.SortStableFunc(used, func(a, b int32) int {
		return cmp.Or(l.less(a, b), rank(!l.n.atTerminal(a))-rank(!l.n.atTerminal(b)))
	})
	var worst []Use
	for _, c := range used[:max(0, min(most, len(used)))] {
		worst = append(worst, Use{l.n.named(c), l.flows[c], l.share(c)})
	}
	return worst
}

func rank(first bool) int {
	if first {
		return 0
	}
	return 1
}

func (l *Load) share(c int32) *big.Rat {
	return new(big.Rat).Quo(l.n.rates[l.n.rate[c]], new(big.Rat).SetInt64(l.flows[c]))
}

// less compares shares, and most cables have one rate.
func (l *Load) less(a, b int32) int {
	if l.n.rate[a] == l.n.rate[b] {
		return cmp.Compare(l.flows[b], l.flows[a])
	}
	return l.share(a).Cmp(l.share(b))
}

func (l *Load) least(of func(c int32) bool) *big.Rat {
	least := int32(-1)
	for c := range int32(len(l.flows)) { // #nosec G115 -- as many as channels
		if l.flows[c] > 0 && of(c) && (least < 0 || l.less(c, least) < 0) {
			least = c
		}
	}
	if least < 0 {
		return nil
	}
	return l.share(least)
}

// Equal is the most that every flow can have if all have the same, or nil without flows. The slowest of a max-min fair rate has
// just that.
func (l *Load) Equal() *big.Rat { return l.least(func(int32) bool { return true }) }

// Kept is what the routes leave of it: Equal over what the cables of the terminals alone would allow. Its inverse is the
// slowdown of a round whose messages have one size. One slow terminal holds up such a round by itself, and hides here what the
// routes do to the others: see KeptByWorst.
func (l *Load) Kept() *big.Rat {
	equal := l.Equal()
	if equal == nil {
		return nil
	}
	return equal.Quo(equal, l.least(l.n.atTerminal))
}

// OfIdeal is the most that Kept can be as a share of what ideal routing keeps of the same pattern: Kept over the worst-case
// throughput of the fabric, by any way, if that is below 1. The least is Kept itself, as nothing keeps more than all. It is nil
// if there are no flows, or if no throughput is proved from below.
func (l *Load) OfIdeal() *big.Rat {
	kept, ideal := l.Kept(), l.n.ideal()
	if kept == nil || ideal == nil {
		return nil
	}
	if kept.Cmp(ideal) >= 0 {
		return big.NewRat(1, 1)
	}
	return kept.Quo(kept, ideal)
}

// leastOfAny is what ideal routing keeps of any pattern at least, or nil.
func (n *Network) leastOfAny() *big.Rat {
	f, err := n.Fabric()
	if err != nil {
		return nil
	}
	t, err := f.Throughput(topology.AnyWay)
	if err != nil {
		return nil
	}
	return t.Low
}

// KeptByWorst is the least part that a flow has of what its own two terminals would leave it: the share of the fullest cable on
// its way over the lower share of the two at its ends. No flow has less than that part at max-min fair rates, and how slow the
// terminals of others are changes nothing. It is at most Kept, and just that if all terminals leave their flows the same. Without
// flows it is nil.
func (n *Network) KeptByWorst(flows iter.Seq[Flow]) (least *big.Rat, err error) {
	l, err := n.Load(flows)
	if err != nil {
		return nil, err
	}
	type kind struct {
		rate, ownRate int32
		flows, own    int64
	}
	seen := map[kind]bool{} // few differ
	var way []int32
	for f := range flows {
		way, _ = n.lay(way[:0], f)
		full, own := slices.MinFunc(way, l.less), slices.MinFunc([]int32{way[0], way[len(way)-1]}, l.less)
		k := kind{n.rate[full], n.rate[own], l.flows[full], l.flows[own]}
		if seen[k] {
			continue
		}
		seen[k] = true
		part := l.share(full)
		if part.Quo(part, l.share(own)); least == nil || part.Cmp(least) < 0 {
			least = part
		}
	}
	return least, nil
}

// Through is those of the flows that pass a channel.
func (n *Network) Through(c Channel, flows iter.Seq[Flow]) iter.Seq[Flow] {
	return func(yield func(Flow) bool) {
		var way []int32
		for f := range flows {
			way, _ = n.lay(way[:0], f)
			if slices.ContainsFunc(way, func(x int32) bool { return n.named(x) == c }) && !yield(f) {
				return
			}
		}
	}
}

// InStep is what the routes leave of a pattern of which no round begins before the last has ended, with messages of one size:
// the time that the cables of the terminals alone would need over that with all. It goes by the order of the ranks, which the
// flows of all rounds in sum do not show. Without flows it is nil.
func (n *Network) InStep(rounds iter.Seq[[]Flow]) (*big.Rat, error) {
	alone, all := new(big.Rat), new(big.Rat)
	for flows := range rounds {
		l, err := n.Load(slices.Values(flows))
		if err != nil {
			return nil, err
		}
		if equal := l.Equal(); equal != nil {
			own := l.least(n.atTerminal)
			all.Add(all, equal.Inv(equal))
			alone.Add(alone, own.Inv(own))
		}
	}
	if all.Sign() == 0 {
		return nil, nil
	}
	return alone.Quo(alone, all), nil
}

// Fair is the max-min fair rate of each flow and its bottleneck: a full channel in which no other flow has more. Where a flow
// has several, one at a terminal stands before one between switches, as no routing changes that.
type Fair struct {
	Rates       []*big.Rat
	Bottlenecks []Channel
}

// Fair is found by progressive filling, exactly.
func (n *Network) Fair(flows []Flow) (*Fair, error) {
	t, err := n.fill(flows)
	if err != nil {
		return nil, err
	}
	fair := &Fair{Rates: t.rates}
	for _, c := range t.necks {
		fair.Bottlenecks = append(fair.Bottlenecks, n.named(c))
	}
	return fair, nil
}

type filled struct {
	Load
	ways  []int32 // of all flows, one after the other
	ends  []int32
	rates []*big.Rat
	necks []int32
}

func (t *filled) way(f int32) []int32 {
	if f == 0 {
		return t.ways[:t.ends[0]]
	}
	return t.ways[t.ends[f-1]:t.ends[f]]
}

// level is a share and the channels that had it when they were put there.
type level struct {
	share    *big.Rat
	channels []int32
}

type levels struct {
	heap []*level
	by   map[string]*level
}

func (l *levels) Len() int           { return len(l.heap) }
func (l *levels) Less(i, j int) bool { return l.heap[i].share.Cmp(l.heap[j].share) < 0 }
func (l *levels) Swap(i, j int)      { l.heap[i], l.heap[j] = l.heap[j], l.heap[i] }
func (l *levels) Push(x any)         { l.heap = append(l.heap, x.(*level)) }
func (l *levels) Pop() any {
	last := l.heap[len(l.heap)-1]
	l.heap = l.heap[:len(l.heap)-1]
	return last
}

func (l *levels) at(share *big.Rat) *level {
	key := share.RatString()
	if l.by[key] == nil {
		l.by[key] = &level{share: share}
		heap.Push(l, l.by[key])
	}
	return l.by[key]
}

// fill raises all flows alike until a channel is full, holds those in it, and goes on with the others. The share that a channel
// has left never falls when flows are held at a lower one, so the lowest is always right, and those above it are put right when
// their turn comes.
func (n *Network) fill(flows []Flow) (*filled, error) {
	t := &filled{Load: Load{n, make([]int64, len(n.to))}, ends: make([]int32, len(flows)),
		rates: make([]*big.Rat, len(flows)), necks: make([]int32, len(flows))}
	for i, f := range flows {
		way, err := n.lay(t.ways, f)
		if err != nil {
			return nil, err
		}
		if len(way) > maxPassed {
			return nil, fmt.Errorf("routes: %w: the flows pass more than %d cables", ErrSize, maxPassed)
		}
		for _, c := range way[len(t.ways):] {
			t.flows[c]++
		}
		t.ways, t.ends[i] = way, int32(len(way)) // #nosec G115 -- maxPassed
	}
	users, starts := t.users()
	left := slices.Clone(t.flows) // the flows of each channel that still rise
	room := make([]*big.Rat, len(left))
	old := make([]bool, len(left)) // whether the share has changed since
	all := levels{by: map[string]*level{}}
	type kind struct {
		rate  int32
		flows int64
	}
	kinds := map[kind]*level{}
	for c, flows := range left {
		if flows == 0 {
			continue
		}
		c := int32(c) // #nosec G115 -- as many as channels
		k := kind{n.rate[c], flows}
		if kinds[k] == nil {
			kinds[k] = all.at(t.share(c))
		}
		kinds[k].channels = append(kinds[k].channels, c)
		room[c] = n.rates[n.rate[c]]
	}
	held := make([]int64, len(left)) // at this level
	for all.Len() > 0 {
		l := heap.Pop(&all).(*level)
		delete(all.by, l.share.RatString())
		full := l.channels[:0]
		for _, c := range l.channels {
			if left[c] > 0 && old[c] {
				share := new(big.Rat).SetInt64(left[c])
				if share.Quo(room[c], share); share.Denom().BitLen() > maxDigits {
					return nil, fmt.Errorf("routes: %w: a rate has a denominator of more than %d bits", ErrSize, maxDigits)
				}
				if old[c] = false; share.Cmp(l.share) != 0 {
					next := all.at(share)
					next.channels = append(next.channels, c)
					continue
				}
			}
			full = append(full, c)
		}
		slices.SortFunc(full, func(a, b int32) int {
			return cmp.Or(rank(n.atTerminal(a))-rank(n.atTerminal(b)), cmp.Compare(a, b))
		})
		var touched []int32
		for _, c := range full {
			for _, f := range users[starts[c]:starts[c+1]] {
				if t.rates[f] != nil {
					continue
				}
				t.rates[f], t.necks[f] = l.share, c
				for _, h := range t.way(f) {
					if held[h] == 0 {
						touched = append(touched, h)
					}
					held[h]++
					left[h]--
				}
			}
		}
		for _, h := range touched {
			if left[h] > 0 {
				taken := new(big.Rat).SetInt64(held[h])
				room[h], old[h] = taken.Sub(room[h], taken.Mul(taken, l.share)), true
			}
			held[h] = 0
		}
	}
	return t, nil
}

// users is the flows in each channel c, from starts[c] to starts[c+1].
func (t *filled) users() (users, starts []int32) {
	users, starts = make([]int32, len(t.ways)), make([]int32, len(t.flows)+1)
	for c, flows := range t.flows {
		starts[c+1] = starts[c] + int32(flows) // #nosec G115 -- maxPassed
	}
	at := slices.Clone(starts)
	for f := range int32(len(t.ends)) { // #nosec G115 -- maxPassed
		for _, c := range t.way(f) {
			users[at[c]] = f
			at[c]++
		}
	}
	return users, starts
}

// Spread is a figure over several patterns.
type Spread struct{ Least, Mean, Most, Variance *big.Rat }

// Bisections is what random bisections get, each as the mean of its pairs, in parts of what their terminals could send. The
// standard error of a mean is about the root of its variance over the number of bisections.
type Bisections struct {
	// Effective is the effective bisection bandwidth: a pair has the least rate over flows of the cables on its way.
	Effective Spread
	// Fair has the pairs at max-min fair rates, which leave nothing unused, and is never lower.
	Fair Spread
}

// EffectiveBisection draws bisections of the terminals in order, each of which is there once: a random half of them, each sending
// to one of the others. Of an odd number one is left out.
func (n *Network) EffectiveBisection(order []int, samples int, seed uint64) (b Bisections, err error) {
	if samples < 1 || len(order) < 2 || len(slices.Compact(slices.Sorted(slices.Values(order)))) < len(order) {
		return b, fmt.Errorf("routes: %w: %d bisections of %d terminals, each once", ErrInput, samples, len(order))
	}
	random := &splitMix{seed}
	var effective, fair []*big.Rat
	work := 0
	for range samples {
		for flows := range Rounds(once(bisect(len(order), random)), order) {
			t, err := n.fill(flows)
			if err != nil {
				return b, err
			}
			if work += len(t.ways); work > maxWork {
				return b, fmt.Errorf("routes: %w: the flows pass more than %d cables", ErrSize, maxWork)
			}
			could, even, rates := total{}, total{}, total{}
			for i, f := range flows {
				from, to := n.rates[n.rate[f.From]], n.rates[n.rate[f.To]]
				if to.Cmp(from) < 0 {
					from = to
				}
				could[part{from, 1}]++
				worst := slices.MinFunc(t.way(int32(i)), t.less) // #nosec G115 -- maxPassed
				even[part{n.rates[n.rate[worst]], t.flows[worst]}]++
			}
			for _, r := range t.rates {
				rates[part{r, 1}]++
			}
			all := could.sum()
			effective = append(effective, new(big.Rat).Quo(even.sum(), all))
			fair = append(fair, new(big.Rat).Quo(rates.sum(), all))
		}
	}
	return Bisections{spread(effective), spread(fair)}, nil
}

// part is a rate over a number of flows, and total how often each is there. Few differ, so sums stay cheap.
type part struct {
	rate  *big.Rat
	flows int64
}

type total map[part]int64

func (t total) sum() *big.Rat {
	sum := new(big.Rat)
	for p, times := range t {
		each := big.NewRat(times, p.flows)
		sum.Add(sum, each.Mul(each, p.rate))
	}
	return sum
}

func spread(of []*big.Rat) Spread {
	s := Spread{of[0], new(big.Rat), of[0], new(big.Rat)}
	share := big.NewRat(1, int64(len(of)))
	for _, x := range of {
		if x.Cmp(s.Least) < 0 {
			s.Least = x
		}
		if x.Cmp(s.Most) > 0 {
			s.Most = x
		}
		s.Mean.Add(s.Mean, x)
		s.Variance.Add(s.Variance, new(big.Rat).Mul(x, x))
	}
	s.Mean.Mul(s.Mean, share)
	s.Variance.Mul(s.Variance, share)
	s.Variance.Sub(s.Variance, new(big.Rat).Mul(s.Mean, s.Mean))
	return s
}
