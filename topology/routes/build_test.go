// SPDX-License-Identifier: Apache-2.0

package routes

import (
	"fmt"
	"math/big"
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

// build makes switches, their ports being numbered in the order of the cables, and terminals with LIDs 1, 2, .. in turn.
type build struct {
	Parts
	at   map[string]int // the place of each switch
	used map[string]int // the ports of each
}

func (b *build) add(name string, terminals int, rate string) {
	if b.at == nil {
		b.at, b.used = map[string]int{}, map[string]int{}
	}
	b.at[name] = len(b.Switches)
	b.Switches = append(b.Switches, Switch{Name: name})
	for range terminals {
		t := fmt.Sprintf("t%d", len(b.Terminals))
		b.Terminals = append(b.Terminals, Terminal{Name: t, LID: uint16(len(b.Terminals) + 1)})
		b.used[name]++
		b.Cables = append(b.Cables, Cable{End{name, b.used[name]}, End{t, 1}, q(rate)})
	}
}

func (b *build) join(x, y, rate string) {
	b.used[x]++
	b.used[y]++
	b.Cables = append(b.Cables, Cable{End{x, b.used[x]}, End{y, b.used[y]}, q(rate)})
}

// route has a switch send what is for a terminal out of a port.
func (b *build) route(name string, terminal, port int) {
	s := &b.Switches[b.at[name]]
	for len(s.Table) <= terminal+1 {
		s.Table = append(s.Table, NoPort)
	}
	s.Table[terminal+1] = uint8(port)
}

// routes fills all tables: of the ports that lead nearer to terminal d, pick chooses one.
func (b *build) routes(pick func(s string, d int, ports []int) int) {
	type hop struct {
		to   string
		port int
	}
	next, home := map[string][]hop{}, map[string]End{}
	for _, c := range b.Cables {
		if _, isSwitch := b.at[c.B.Node]; !isSwitch {
			home[c.B.Node] = c.A
			continue
		}
		next[c.A.Node] = append(next[c.A.Node], hop{c.B.Node, c.A.Port})
		next[c.B.Node] = append(next[c.B.Node], hop{c.A.Node, c.B.Port})
	}
	for i := range b.Switches {
		b.Switches[i].Table = nil
	}
	for d, t := range b.Terminals {
		to := home[t.Name]
		b.route(to.Node, d, to.Port)
		far := map[string]int{to.Node: 0}
		for queue := []string{to.Node}; len(queue) > 0; queue = queue[1:] {
			for _, h := range next[queue[0]] {
				if _, seen := far[h.to]; !seen {
					far[h.to] = far[queue[0]] + 1
					queue = append(queue, h.to)
				}
			}
		}
		for _, s := range b.Switches {
			var ports []int
			for _, h := range next[s.Name] {
				if far[h.to] == far[s.Name]-1 {
					ports = append(ports, h.port)
				}
			}
			if slices.Sort(ports); len(ports) > 0 {
				b.route(s.Name, d, pick(s.Name, d, ports))
			}
		}
	}
}

// dModK goes up by the number of the receiver (Zahavi and others 2010).
func dModK(_ string, d int, ports []int) int { return ports[d%len(ports)] }

// fatTree has two tiers: leaves l0.. with so many terminals and as many spines s0.., all at rate 1.
func fatTree(leaves, terminals, spines int) *build {
	b := &build{}
	for l := range leaves {
		b.add(fmt.Sprintf("l%d", l), terminals, "1")
	}
	for s := range spines {
		b.add(fmt.Sprintf("s%d", s), 0, "1")
	}
	for l := range leaves {
		for s := range spines {
			b.join(fmt.Sprintf("l%d", l), fmt.Sprintf("s%d", s), "1")
		}
	}
	b.routes(dModK)
	return b
}

// ring has switches r0.. with a terminal each at port 1, the cable on at port 2 and that back at port 3. All go on, never back.
func ring(switches int) *build {
	b := &build{}
	for i := range switches {
		b.add(fmt.Sprintf("r%d", i), 1, "1")
	}
	for i := range switches {
		on, back := End{fmt.Sprintf("r%d", i), 2}, End{fmt.Sprintf("r%d", (i+1)%switches), 3}
		b.Cables = append(b.Cables, Cable{on, back, q("1")})
		for d := range switches {
			b.route(on.Node, d, 2)
		}
		b.route(on.Node, i, 1)
	}
	return b
}

func network(t testing.TB, p Parts) *Network {
	t.Helper()
	n, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func upTo(p int) (all []int) {
	for i := range p {
		all = append(all, i)
	}
	return all
}

func rats(all []*big.Rat) (s []string) {
	for _, r := range all {
		s = append(s, r.RatString())
	}
	return s
}
