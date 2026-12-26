// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/topology"
)

func rat(n int64) *big.Rat { return new(big.Rat).SetInt64(n) }

func mul(a, b *big.Rat) *big.Rat { return new(big.Rat).Mul(a, b) }

func larger(a, b *big.Rat) *big.Rat {
	if a.Cmp(b) < 0 {
		return b
	}
	return a
}

func atMost1(x *big.Rat) *big.Rat {
	if x.Cmp(rat(1)) > 0 {
		return rat(1)
	}
	return x
}

// sums are fractions that start at 0.
type sums map[[3]int]*big.Rat

func (s sums) at(key ...int) *big.Rat {
	if s[[3]int(key)] == nil {
		s[[3]int(key)] = new(big.Rat)
	}
	return s[[3]int(key)]
}

// zeros is so many fractions that can be added to.
func zeros(n int) []*big.Rat {
	all := make([]*big.Rat, n)
	for i := range all {
		all[i] = new(big.Rat)
	}
	return all
}

// twoPhase is the part of all admissible traffic that fits if each packet goes to a random switch with terminals first, one
// with twice the rate being twice as likely, and then to its goal. Then both phases together put at most 2 r(s) r(d) / R from
// s to d, whatever the traffic. That goes over the cables between the two groups, by their capacity, or where there is none by
// all groups that have cables to both. A group in pieces counts as several, none of which is a place for the random switch if
// others will do, as no way over two global cables may join them.
func (d *Dragonfly) twoPhase() (*big.Rat, error) {
	v, err := d.divide(d.joined(func(t *trunk) bool { return t.up > 0 && d.group[t.a] == d.group[t.b] }))
	if err != nil {
		return nil, err
	}
	n := len(v.members)
	// The part of what a terminal exchanges with other groups by the cables of a switch; what one group sends to another on its
	// way to a third; and what it then has there, for each place where that leaves.
	push, carry, through := zeros(len(d.names)), sums{}, sums{}
	weight, passed, total := make([]int64, n), make([]bool, n), int64(0) // 1 for a place for the random switch
	for k, members := range v.members {
		if v.inject[k] == d.inject[d.group[members[0]]] {
			weight[k] = 1
			total += v.inject[k]
		}
	}
	if total == 0 {
		weight, total = slices.Repeat([]int64{1}, n), d.total
	}
	r := &spread{division: v}
	for i := range n {
		for j := range i {
			if v.between[i][j] > 0 || v.inject[i] == 0 || v.inject[j] == 0 || weight[i]+weight[j] == 0 {
				continue
			}
			var sum int64
			r.work += 1 + n/16 // sums cost less than fractions
			for m := range n {
				sum += min(v.between[i][m], v.between[j][m])
			}
			if sum == 0 {
				return nil, fmt.Errorf("dragonfly: a way of two global cables: %w", topology.ErrNotTold)
			}
			for m := range n {
				least := min(v.between[i][m], v.between[j][m])
				if least == 0 {
					continue
				}
				if r.work += 2*len(v.ends[[2]int{m, j}]) + 4; r.work > spreadWork {
					return nil, fmt.Errorf("dragonfly: the ways of two global cables: %w", topology.ErrSize)
				}
				part := mul(big.NewRat(least, sum), mul(rat(v.inject[i]*(weight[i]+weight[j])), rat(v.inject[j])))
				carry.at(i, m, 0).Add(carry.at(i, m, 0), part)
				carry.at(j, m, 0).Add(carry.at(j, m, 0), part)
				passed[m] = true
				for _, e := range v.ends[[2]int{m, j}] {
					at := through.at(m, i, v.in[e.to])
					at.Add(at, mul(part, big.NewRat(e.capacity, v.between[m][j])))
				}
			}
		}
	}
	worst := new(big.Rat)
	for key, ends := range v.ends {
		i, j := key[0], key[1]
		out := mul(rat(v.inject[j]), rat(weight[i]+weight[j]))
		load := mul(rat(v.inject[i]), out)
		load.Add(load, carry.at(i, j, 0)).Add(load, carry.at(j, i, 0))
		if v.inject[i] > 0 {
			out.Add(out, new(big.Rat).Quo(carry.at(i, j, 0), rat(v.inject[i])))
		}
		for _, e := range ends {
			push[e.to].Add(push[e.to], mul(out, big.NewRat(e.capacity, v.between[i][j])))
		}
		worst = larger(worst, load.Quo(load, rat(v.between[i][j])))
	}
	seen := map[string]bool{}
	for k, members := range v.members {
		key := fmt.Sprintln(weight[k]) // groups that are alike in all that counts have the same loads
		if passed[k] {
			key = fmt.Sprintln("group", k)
		}
		for _, s := range members {
			key += fmt.Sprintln(d.rate[s], push[s], v.local[s])
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		load, err := r.inside(k, func(need [][]*big.Rat) {
			for x, s := range members {
				for y, t := range members {
					need[x][y].Add(mul(rat(d.rate[s]), push[t]), mul(push[s], rat(d.rate[t])))
					need[x][y].Add(need[x][y], mul(rat(2*weight[k]*d.rate[s]), rat(d.rate[t])))
				}
			}
			for i := 0; i < n && passed[k]; i++ {
				for y := range members {
					leaves, ends := through[[3]int{k, i, y}], v.ends[[2]int{k, i}]
					for e := 0; e < len(ends) && leaves != nil; e++ {
						x, part := v.in[ends[e].to], mul(leaves, big.NewRat(ends[e].capacity, v.between[k][i]))
						need[x][y].Add(need[x][y], part)
						need[y][x].Add(need[y][x], part)
						r.work += 2
					}
				}
			}
		})
		if err != nil {
			return nil, err
		}
		worst = larger(worst, load)
	}
	return new(big.Rat).Quo(rat(total), larger(worst, rat(total))), nil
}

// spread counts the work of what it does for each group.
type spread struct {
	division
	work int
}

// inside is the largest load over capacity of a cable in group k if fill says what goes from one of its switches to another.
// It takes the shortest ways, and splits at each switch in proportion to what the next cable can carry on.
func (r *spread) inside(k int, fill func(need [][]*big.Rat)) (*big.Rat, error) {
	members := r.members[k]
	n, cables := len(members), 0
	for _, s := range members {
		cables += len(r.local[s])
	}
	if r.work += n * (n + cables/2); r.work > spreadWork {
		return nil, fmt.Errorf("dragonfly: the loads of cables inside groups: %w", topology.ErrSize)
	}
	need, load := make([][]*big.Rat, n), make([][]*big.Rat, n)
	for x, s := range members {
		need[x], load[x] = zeros(n), zeros(len(r.local[s]))
	}
	fill(need)
	for y := range members {
		away, width, queue := slices.Repeat([]int{-1}, n), make([]int64, n), []int{y}
		away[y], width[y] = 0, math.MaxInt64
		on := func(j joint) int64 { return min(j.capacity, width[j.to]) } // what a cable can carry on to y
		for i := 0; i < len(queue); i++ {
			for _, j := range r.local[members[queue[i]]] {
				if away[j.to] < 0 {
					away[j.to] = away[queue[i]] + 1
					queue = append(queue, j.to)
				}
				if away[j.to] == away[queue[i]]+1 {
					width[j.to] += min(j.capacity, width[queue[i]])
				}
			}
		}
		for x := range members {
			if away[x] < 0 && need[x][y].Sign() > 0 {
				return nil, fmt.Errorf("dragonfly: a way in the group: %w", topology.ErrCutOff)
			}
		}
		for _, x := range slices.Backward(queue[1:]) {
			for e, j := range r.local[members[x]] {
				if away[j.to] != away[x]-1 || need[x][y].Sign() == 0 {
					continue
				}
				part := need[x][y]
				if on(j) != width[x] {
					part = mul(part, big.NewRat(on(j), width[x]))
				}
				load[x][e].Add(load[x][e], part)
				if j.to != y {
					need[j.to][y].Add(need[j.to][y], part)
				}
			}
		}
	}
	worst := new(big.Rat)
	for x, s := range members {
		for e, j := range r.local[s] {
			worst = larger(worst, load[x][e].Quo(load[x][e], rat(j.capacity)))
		}
	}
	return worst, nil
}

// direct is the part of its rate that each terminal keeps if all of each group sends to another by the cables between the two
// alone, for which to has a group or -1. The traffic is split by the capacity of these cables.
func (d *Dragonfly) direct(to []int) (b topology.Bracket) {
	b = topology.Bracket{Low: rat(1), High: rat(1), LowBy: ByEven, HighBy: topology.ByRate}
	from := slices.Repeat([]int{-1}, len(to))
	for i, j := range to {
		if j < 0 {
			continue
		}
		from[j] = i
		if x := big.NewRat(d.between[i][j], min(d.inject[i], d.inject[j])); x.Cmp(b.High) < 0 {
			b.High, b.HighBy = x, ByDirect
		}
	}
	if b.High.Sign() == 0 {
		b.Low = rat(0)
		return b
	}
	worst, r := new(big.Rat).Inv(b.High), &spread{division: d.division}
	for k, members := range d.members {
		if to[k] < 0 && from[k] < 0 {
			continue
		}
		load, err := r.inside(k, func(need [][]*big.Rat) {
			for back, other := range []int{to[k], from[k]} {
				for _, e := range d.ends[[2]int{k, other}] {
					part, y := big.NewRat(e.capacity, d.between[k][other]), d.in[e.to]
					for x, s := range members {
						a, b := x, y
						if back == 1 {
							a, b = y, x
						}
						need[a][b].Add(need[a][b], mul(part, rat(d.rate[s])))
					}
				}
			}
		})
		if err != nil {
			if b.Low, b.LowBy = nil, Split; errors.Is(err, topology.ErrSize) {
				b.LowBy = topology.TooLarge
			}
			return b
		}
		worst = larger(worst, load)
	}
	b.Low = worst.Inv(worst)
	return b
}
