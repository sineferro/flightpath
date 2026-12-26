// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"fmt"
	"math/big"
	"slices"
	"testing"

	"github.com/sineferro/flightpath/topology"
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

func link(a, b string, cables int, rate *big.Rat) (links []topology.Link) {
	for range cables {
		links = append(links, topology.Link{A: a, B: b, Rate: rate})
	}
	return links
}

// hosts are so many terminals of rate 1 at a switch.
func hosts(at string, n int) (all []topology.Terminal) {
	for i := range n {
		all = append(all, topology.Terminal{Name: fmt.Sprint(at, "-t", i), Switch: at, Rate: one})
	}
	return all
}

// lay cables the groups with so many cables between each two: port n of a group, counted over the groups after it, is at the
// switch that port names.
func lay(p *topology.Parts, groups, between int, port func(group, n int) string) {
	for i := range groups {
		for j := i + 1; j < groups; j++ {
			for c := range between {
				p.Links = append(p.Links, link(port(i, (j-i-1)*between+c), port(j, (groups-1-j+i)*between+c), 1, one)...)
			}
		}
	}
}

// classic has routers "g0r0", and with them the groups.
func classic(p, a, h, groups int) (topology.Parts, map[string]string) {
	var d topology.Parts
	told := map[string]string{}
	name := func(g, r int) string { return fmt.Sprintf("g%dr%d", g, r) }
	for g := range groups {
		for r := range a {
			told[name(g, r)] = fmt.Sprint("g", g)
			d.Switches = append(d.Switches, topology.Switch{Name: name(g, r), Level: 1})
			d.Terminals = append(d.Terminals, hosts(name(g, r), p)...)
			for r2 := range r {
				d.Links = append(d.Links, link(name(g, r2), name(g, r), 1, one)...)
			}
		}
	}
	lay(&d, groups, a*h/(groups-1), func(g, n int) string { return name(g, n/h) })
	return d, told
}

// plus has leaves "g0l0" and spines "g0s0".
func plus(p, leaves, spines, h, groups int) (topology.Parts, map[string]string) {
	var d topology.Parts
	told := map[string]string{}
	for g := range groups {
		for s := range spines {
			name := fmt.Sprintf("g%ds%d", g, s)
			told[name] = fmt.Sprint("g", g)
			d.Switches = append(d.Switches, topology.Switch{Name: name, Level: 2})
		}
		for l := range leaves {
			name := fmt.Sprintf("g%dl%d", g, l)
			told[name] = fmt.Sprint("g", g)
			d.Switches = append(d.Switches, topology.Switch{Name: name, Level: 1})
			d.Terminals = append(d.Terminals, hosts(name, p)...)
			for s := range spines {
				d.Links = append(d.Links, link(name, fmt.Sprintf("g%ds%d", g, s), 1, one)...)
			}
		}
	}
	lay(&d, groups, spines*h/(groups-1), func(g, n int) string { return fmt.Sprintf("g%ds%d", g, n/h) })
	return d, told
}

// inTurn lays the cables that each two groups have at one router or spine after the other. from has no cables between groups.
func inTurn(from parts, carrier string, carriers, groups int, cables func(i, j int) int) parts {
	next := make([]int, groups)
	at := func(g int) string {
		next[g]++
		return fmt.Sprintf("g%d%s%d", g, carrier, (next[g]-1)%carriers)
	}
	for i := range groups {
		for j := range i {
			for range cables(i, j) {
				from.p.Links = append(from.p.Links, link(at(i), at(j), 1, one)...)
			}
		}
	}
	return from
}

func read(t testing.TB, p topology.Parts, told map[string]string) *Dragonfly {
	t.Helper()
	d, err := Read(p, told)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// bracket holds a figure against "5/9..5/8", or "2/3" for one that is exact.
func bracket(t testing.TB, what string, b topology.Bracket, err error, want string) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v", what, err)
		return
	}
	got := "nothing.." + b.High.RatString()
	if b.Low != nil {
		got = b.Low.RatString() + ".." + b.High.RatString()
	}
	if x, exact := b.Exact(); exact {
		got = x.RatString()
	}
	if got != want {
		t.Errorf("%s: %s, want %s (%s, %s)", what, got, want, b.LowBy, b.HighBy)
	}
}

// fell marks cables between two switches as down.
func fell(p *topology.Parts, a, b string) {
	i := slices.IndexFunc(p.Links, func(l topology.Link) bool {
		return !l.Down && (l.A == a && l.B == b || l.A == b &&
			l.B == a)
	})
	p.Links[i].Down = true
}

// without has the cable between two switches away, not down.
func without(p *topology.Parts, a, b string) {
	fell(p, a, b)
	p.Links = slices.DeleteFunc(p.Links, func(l topology.Link) bool { return l.Down })
}

// sized skips what is about size alone under the race detector, which has nothing to find there: smaller cases run the same code.
func sized(t *testing.T) {
	t.Helper()
	if raced {
		t.Skip("only without the race detector")
	}
}
