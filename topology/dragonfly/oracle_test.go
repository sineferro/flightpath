// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"math/big"
	"math/bits"

	"github.com/sineferro/flightpath/topology"
)

// oracle has the worst-case throughput by its definition: 1/t is convex in the traffic, so that the worst is a corner of the
// admissible ones, a whole matrix whose rows and columns have the sums of the terminals; for each the most that can be carried
// is a linear program with what each source puts on each cable. It knows no groups and no ways. All rates have to be 1.
type oracle struct {
	n       int
	arcs    [][2]int
	hosts   []int
	pivots  int
	corners int
}

func newOracle(p topology.Parts) *oracle {
	o, at := &oracle{n: len(p.Switches), hosts: make([]int, len(p.Switches))}, map[string]int{}
	for i, s := range p.Switches {
		at[s.Name] = i
	}
	for _, x := range p.Terminals {
		if !x.Down {
			o.hosts[at[x.Switch]]++
		}
	}
	for _, l := range p.Links {
		if l.Rate.Cmp(one) != 0 {
			panic("a rate")
		}
		if !l.Down {
			o.arcs = append(o.arcs, [2]int{at[l.A], at[l.B]}, [2]int{at[l.B], at[l.A]})
		}
	}
	return o
}

// each goes through the corners.
func (o *oracle) each(visit func(demand [][]int)) {
	demand, left := make([][]int, o.n), append([]int(nil), o.hosts...)
	for i := range demand {
		demand[i] = make([]int, o.n)
	}
	var fill func(s, d, out int)
	fill = func(s, d, out int) {
		switch {
		case s == o.n:
			o.corners++
			visit(demand)
		case d == o.n:
			if out == 0 && s+1 < o.n {
				fill(s+1, 0, o.hosts[s+1])
			} else if out == 0 {
				fill(o.n, 0, 0)
			}
		default:
			for x := min(out, left[d]); x >= 0; x-- {
				demand[s][d], left[d] = x, left[d]-x
				fill(s, d+1, out-x)
				demand[s][d], left[d] = 0, left[d]+x
			}
		}
	}
	fill(0, 0, o.hosts[0])
}

func (o *oracle) worst() *big.Rat {
	least := big.NewRat(1, 1)
	o.each(func(demand [][]int) {
		for s, row := range demand { // the same turned round is carried as well
			for d, x := range row {
				if x != demand[d][s] {
					if x > demand[d][s] {
						return
					}
					goto smaller
				}
			}
		}
	smaller:
		if t := o.carried(demand); t.Cmp(least) < 0 {
			least = t
		}
	})
	return least
}

// carried is the largest t up to 1 so that t times the demand can be carried.
func (o *oracle) carried(demand [][]int) *big.Rat {
	var sources []int
	for s, row := range demand {
		for d, x := range row {
			if x > 0 && d != s {
				sources = append(sources, s)
				break
			}
		}
	}
	columns := 1 + len(sources)*len(o.arcs)
	var rows [][]int64
	row := func(bound int64) []int64 {
		r := make([]int64, columns+1)
		r[columns] = bound
		rows = append(rows, r)
		return r
	}
	row(1)[0] = 1
	for e := range o.arcs {
		r := row(1)
		for i := range sources {
			r[1+i*len(o.arcs)+e] = 1
		}
	}
	for i, s := range sources {
		for v := range o.n {
			if v == s {
				continue
			}
			r := row(0)
			r[0] = int64(demand[s][v])
			for e, arc := range o.arcs {
				if arc[1] == s {
					continue
				}
				if arc[1] == v {
					r[1+i*len(o.arcs)+e] = -1
				} else if arc[0] == v {
					r[1+i*len(o.arcs)+e] = 1
				}
			}
		}
	}
	return o.simplex(rows)
}

// simplex is the largest first variable with each row at most its last entry, in whole numbers over one denominator (Edmonds'
// pivots). It keeps only the columns outside the basis, and takes the first that helps, so that it ends.
func (o *oracle) simplex(rows [][]int64) *big.Rat {
	width := len(rows[0])
	out, in := make([]int, width-1), make([]int, len(rows)) // the variables outside and in the basis
	for i := range out {
		out[i] = i
	}
	for i := range in {
		in[i] = width - 1 + i
	}
	goal := make([]int64, width)
	goal[0] = -1
	den := int64(1)
	for ; ; o.pivots++ {
		c := -1
		for j := range width - 1 {
			if goal[j] < 0 && (c < 0 || out[j] < out[c]) {
				c = j
			}
		}
		if c < 0 {
			return big.NewRat(goal[width-1], den)
		}
		r := -1
		for i, row := range rows {
			if row[c] <= 0 {
				continue
			}
			if r >= 0 {
				x, y := times(row[width-1], rows[r][c]), times(rows[r][width-1], row[c])
				if x > y || x == y && in[i] > in[r] {
					continue
				}
			}
			r = i
		}
		by := rows[r][c]
		for _, row := range append(rows[:len(rows):len(rows)], goal) {
			if &row[0] == &rows[r][0] {
				continue
			}
			f := row[c]
			for j, x := range rows[r] {
				if j != c && (f != 0 && x != 0 || by != den) {
					row[j] = (times(row[j], by) - times(f, x)) / den
				}
			}
			row[c] = -f
		}
		rows[r][c] = den
		den = by
		out[c], in[r] = in[r], out[c]
	}
}

func times(a, b int64) int64 {
	x := a * b
	if hi, _ := bits.Mul64(uint64(max(a, -a)), uint64(max(b, -b))); hi != 0 || x != 0 && (x < 0) != ((a < 0) != (b < 0)) {
		panic("too large a number")
	}
	return x
}
