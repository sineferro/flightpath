// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

// q is a rate or a ratio as it is written: "3/2".
func q(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic(s)
	}
	return r
}

var one = big.NewRat(1, 1)

func (p *Parts) add(name string, level, terminals int, rate *big.Rat) {
	p.Switches = append(p.Switches, Switch{Name: name, Level: level})
	for i := range terminals {
		p.Terminals = append(p.Terminals, Terminal{Name: fmt.Sprintf("%s-t%d", name, i), Switch: name, Rate: rate})
	}
}

func (p *Parts) join(a, b string, cables int, rate *big.Rat) {
	for range cables {
		p.Links = append(p.Links, Link{A: a, B: b, Rate: rate})
	}
}

// leafSpine has leaves l1.. with so many terminals and spines s1.., cables[i][j] of them from leaf i to spine j.
func leafSpine(terminals []int, cables [][]int) Parts {
	var p Parts
	for i, n := range terminals {
		p.add(fmt.Sprintf("l%d", i+1), 1, n, one)
	}
	for j := range cables[0] {
		p.add(fmt.Sprintf("s%d", j+1), 2, 0, nil)
	}
	for i, row := range cables {
		for j, n := range row {
			p.join(fmt.Sprintf("l%d", i+1), fmt.Sprintf("s%d", j+1), n, one)
		}
	}
	return p
}

// alike is leafSpine with the same cables from every leaf.
func alike(terminals []int, cables ...int) Parts {
	rows := make([][]int, len(terminals))
	for i := range rows {
		rows[i] = cables
	}
	return leafSpine(terminals, rows)
}

func times(n, what int) []int {
	all := make([]int, n)
	for i := range all {
		all[i] = what
	}
	return all
}

// tree3 is PGFT(3; n, leaves, pods; 1, mids, cores; 1, p, 1): leaves "p1l1", middle switches "p1m1", and cores "m1c1", those
// of the same number in each pod being joined to the same cores.
func tree3(n, leaves, pods, mids, cores, p int) Parts {
	var t Parts
	for m := range mids {
		for c := range cores {
			t.add(fmt.Sprintf("m%dc%d", m+1, c+1), 3, 0, nil)
		}
	}
	for pod := range pods {
		for m := range mids {
			name := fmt.Sprintf("p%dm%d", pod+1, m+1)
			t.add(name, 2, 0, nil)
			for c := range cores {
				t.join(name, fmt.Sprintf("m%dc%d", m+1, c+1), 1, one)
			}
		}
		for l := range leaves {
			name := fmt.Sprintf("p%dl%d", pod+1, l+1)
			t.add(name, 1, n, one)
			for m := range mids {
				t.join(name, fmt.Sprintf("p%dm%d", pod+1, m+1), p, one)
			}
		}
	}
	return t
}

// dragonfly has groups of a routers "g0r0" with p terminals and h global cables each, one between each two groups: port k of
// group i, counted over its routers, goes to group i+k+1.
func dragonfly(p, a, h, groups int) Parts {
	var d Parts
	name := func(g, r int) string { return fmt.Sprintf("g%dr%d", g, r) }
	for g := range groups {
		for r := range a {
			d.add(name(g, r), 1, p, one)
			for r2 := range r {
				d.join(name(g, r2), name(g, r), 1, one)
			}
		}
	}
	for g := range groups {
		for k := range groups - 1 {
			if to := (g + k + 1) % groups; g < to {
				d.join(name(g, k/h), name(to, (groups-2-k)/h), 1, one)
			}
		}
	}
	return d
}

func build(t testing.TB, p Parts) *Fabric {
	t.Helper()
	f, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// at names the terminals at some switches, and rest those that are not among some.
func at(f *Fabric, switches ...string) (names []string) {
	for _, t := range f.terminals {
		if slices.Contains(switches, f.names[t.at]) {
			names = append(names, t.name)
		}
	}
	return names
}

func rest(f *Fabric, of []string) (names []string) {
	for _, t := range f.terminals {
		if !slices.Contains(of, t.name) {
			names = append(names, t.name)
		}
	}
	return names
}

func pick[T any](r *rand.Rand, of ...T) T { return of[r.IntN(len(of))] }

// anyFabric is a small one: regular, partly filled, damaged, wrongly cabled, with levels told wrongly, or without any shape.
func anyFabric(r *rand.Rand) Parts {
	var p Parts
	switch r.IntN(6) {
	case 0: // two tiers, every leaf cabled alike
		p = alike([]int{r.IntN(4), 1 + r.IntN(3), 1 + r.IntN(3), r.IntN(3)}[:2+r.IntN(3)], []int{1 + r.IntN(2), r.IntN(3)}...)
	case 1: // two tiers, anyhow
		rows := make([][]int, 2+r.IntN(3))
		for i := range rows {
			rows[i] = []int{r.IntN(3), r.IntN(3), r.IntN(2)}
		}
		p = leafSpine([]int{1 + r.IntN(3), 1 + r.IntN(3), r.IntN(3), r.IntN(2)}[:len(rows)], rows)
	case 2, 3:
		p = tree3(1, 1+r.IntN(2), 2, 1+r.IntN(2), 1+r.IntN(2), 1+r.IntN(2))
		if r.IntN(3) == 0 { // cores that are joined to two switches of a pod
			for _, l := range slices.Clone(p.Links) {
				if l.A == "p1m1" || l.A == "p2m1" && r.IntN(2) == 0 {
					if other := l.A[:3] + "2"; slices.ContainsFunc(p.Switches, func(s Switch) bool { return s.Name == other }) {
						p.join(other, l.B, 1, one)
					}
				}
			}
		}
		if r.IntN(3) == 0 {
			p.Terminals = p.Terminals[:max(2, len(p.Terminals)-1-r.IntN(2))]
		}
	case 4: // two tiers, some spines told to be higher than they are, and some cables of those not up
		p = alike([]int{1 + r.IntN(3), 1 + r.IntN(3), r.IntN(3)}[:2+r.IntN(2)], times(2+r.IntN(2), 1)...)
		for i, l := range p.Links {
			spine := slices.IndexFunc(p.Switches, func(s Switch) bool { return s.Name == l.B })
			if l.B != "s1" {
				p.Switches[spine].Level = 3 + (spine+len(p.Terminals))%2
				p.Links[i].Down = r.IntN(3) == 0
			}
		}
	default:
		for i := range 3 + r.IntN(4) {
			p.add(fmt.Sprintf("x%d", i), 1+r.IntN(3), r.IntN(3), pick(r, one, q("2")))
		}
		for range 2 + r.IntN(9) {
			a, b := pick(r, p.Switches...), pick(r, p.Switches...)
			if a.Level != b.Level || a.Name != b.Name && r.IntN(20) == 0 {
				p.join(a.Name, b.Name, 1, pick(r, one, q("3/2"), q("1/3")))
			}
		}
	}
	if r.IntN(6) == 0 { // cables that skip a level
		p.add("high", 3+r.IntN(2), 0, nil)
		for range 1 + r.IntN(2) {
			if s := pick(r, p.Switches...); s.Level < 3 {
				p.join(s.Name, "high", 1, pick(r, one, q("2")))
			}
		}
	}
	for i := range p.Terminals {
		if r.IntN(12) == 0 {
			p.Terminals[i].Rate = pick(r, q("2"), q("1/2"))
		}
	}
	if len(p.Links) > 0 && r.IntN(2) == 0 { // damage
		for range 1 + r.IntN(2) {
			p.Links[r.IntN(len(p.Links))].Down = true
		}
		if len(p.Terminals) > 0 && r.IntN(4) == 0 {
			p.Terminals[r.IntN(len(p.Terminals))].Down = true
		}
	}
	if len(p.Links) > 1 && r.IntN(4) == 0 { // two cables crossed
		a, b := &p.Links[r.IntN(len(p.Links))], &p.Links[r.IntN(len(p.Links))]
		if a.A != b.B && b.A != a.B {
			a.B, b.B = b.B, a.B
		}
	}
	return p
}
