// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"cmp"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"testing"

	"github.com/sineferro/flightpath/topology"
)

// wire is a port of a host by number and plane.
type wire struct{ host, rail, plane int }

// wires has the leaf of each port. Leaves are "p1l1" and so on, by plane.
type wires map[wire]string

func (w wires) ports() []wire {
	return slices.SortedFunc(maps.Keys(w), func(a, b wire) int {
		return cmp.Or(a.host-b.host, a.rail-b.rail, a.plane-b.plane)
	})
}

func (w wires) but(more wires) wires {
	out := maps.Clone(w)
	maps.Copy(out, more)
	return out
}

// crossed has the cables of two ports, or of more pairs, exchanged.
func (w wires) crossed(pairs ...wire) wires {
	out := maps.Clone(w)
	for i := 0; i < len(pairs); i += 2 {
		out[pairs[i]], out[pairs[i+1]] = w[pairs[i+1]], w[pairs[i]]
	}
	return out
}

// base has groups of so many hosts, numbered on from 1, with some rails on a leaf: 1 and 3 on one, 2 and 4 on the next.
func base(groups, hosts, rails, onLeaf int) wires {
	w := wires{}
	n := rails / onLeaf
	for g := range groups {
		for x := range hosts {
			for i := range rails {
				w[wire{g*hosts + x + 1, i + 1, 1}] = fmt.Sprintf("p1l%d", g*n+i%n+1)
			}
		}
	}
	return w
}

// site has the hosts of w, all with rails and a kind as shown, in groups of so many, or in none for 0. A plane's leaves go up to
// so many spines of its own.
func (w wires) site(group, spines int) Site {
	var s Site
	hosts := map[int]*Host{}
	leaves := map[string]int{}
	for _, k := range w.ports() {
		h := hosts[k.host]
		if h == nil {
			h = &Host{Name: fmt.Sprintf("h%d", k.host), Class: Railed}
			if group > 0 {
				h.Group = fmt.Sprintf("g%d", (k.host-1)/group+1)
			}
			hosts[k.host] = h
		}
		h.Kind = append(h.Kind, Label{k.rail, k.plane})
		h.Ports = append(h.Ports, Port{Label: Label{k.rail, k.plane}, Switch: w[k]})
		leaves[w[k]] = int(w[k][1] - '0')
	}
	for _, x := range keys(hosts) {
		s.Hosts = append(s.Hosts, *hosts[x])
	}
	for _, l := range keys(leaves) {
		s.Switches = append(s.Switches, Switch{Name: l, Level: 1})
	}
	for j := range spines {
		for _, q := range slices.Compact(slices.Sorted(maps.Values(leaves))) {
			var of []string
			for _, l := range keys(leaves) {
				if leaves[l] == q {
					of = append(of, l)
				}
			}
			s.spine(fmt.Sprintf("p%ds%d", q, j+1), of...)
		}
	}
	return s
}

func (s *Site) spine(name string, leaves ...string) {
	s.Switches = append(s.Switches, Switch{Name: name, Level: 2})
	for _, l := range leaves {
		s.Links = append(s.Links, Link{A: l, B: name})
	}
}

func (s *Site) host(n int) *Host {
	return &s.Hosts[slices.IndexFunc(s.Hosts, func(h Host) bool { return h.Name == fmt.Sprintf("h%d", n) })]
}

func (s *Site) at(name string) *Switch {
	i := slices.IndexFunc(s.Switches, func(w Switch) bool { return w.Name == name })
	if i < 0 {
		s.Switches = append(s.Switches, Switch{Name: name, Level: 1})
		i = len(s.Switches) - 1
	}
	return &s.Switches[i]
}

func (s *Site) room(ports int, leaves ...string) {
	for _, l := range leaves {
		s.at(l).Ports = ports
	}
}

// blank takes the numbers of some hosts away, or of all.
func (s *Site) blank(hosts ...int) {
	for i := range s.Hosts {
		if len(hosts) == 0 || slices.Contains(hosts, i+1) {
			for p := range s.Hosts[i].Ports {
				s.Hosts[i].Ports[p].Rail = 0
			}
		}
	}
}

func (s *Site) regroup(of map[int]string) {
	for n, g := range of {
		s.host(n).Group = g
	}
}

func (l Label) String() string { return fmt.Sprintf("%d.%d", l.Rail, l.Plane) }

func (s *Share) String() string {
	if s == nil {
		return "-"
	}
	return fmt.Sprintf("%d/%d", s.Good, s.Of)
}

// text is a whole answer in one line, but for its groups and rail sets.
func (a Answer) text() string {
	out := []string{string(a.Word)}
	switch a.Word {
	case Yes:
		out[0] += ", " + string(a.Kind)
	case No:
		out[0] += map[bool]string{true: ", certain", false: ", as found"}[a.Certain]
	}
	for _, f := range a.Faults {
		line := string(f.Rule)
		for _, more := range []string{f.Host, f.Group, strings.Trim(fmt.Sprint(f.Labels), "[]"), strings.Join(f.Switches, " "),
			cables(f.Cables)} {
			if more != "" {
				line += ", " + more
			}
		}
		out = append(out, line)
	}
	for _, m := range a.Missing {
		out = append(out, strings.TrimSpace(string(m.What)+" "+m.Host))
	}
	if a.Pairs != nil {
		out = append(out, "pairs "+a.Pairs.String()+" hosts "+a.Hosts.String())
	}
	if l := a.List; l != nil && l.None != "" {
		out = append(out, "no list: "+string(l.None))
	} else if l != nil {
		line := fmt.Sprintf("move %d", len(l.Moves))
		for _, m := range l.Moves {
			line += fmt.Sprintf(", %s %s %s>%s", m.Host, m.Label, m.From, m.To)
		}
		out = append(out, line)
	}
	if a.Regrouped != nil {
		out = append(out, "for "+strings.Trim(fmt.Sprint(a.Regrouped), "[]"))
	}
	if a.Labels != nil {
		out = append(out, "cables or labels "+strings.Join(a.Labels, " "))
	}
	if len(a.Alone) > 0 && a.Word == Yes {
		out = append(out, "alone "+strings.Join(a.Alone, " "))
	}
	return strings.Join(out, "; ")
}

func cables(all [][2]string) string {
	out := make([]string, len(all))
	for i, c := range all {
		out[i] = c[0] + "-" + c[1]
	}
	return strings.Join(out, " ")
}

func (g Group) String() string { return fmt.Sprintf("%s of %d", g.Name, g.Hosts) }

func ask(t testing.TB, s Site, of func(Site) (Answer, error)) Answer {
	t.Helper()
	a, err := of(s)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// parts is the site for topology, every cable at rate 1, and without what is down if now is set.
func (s Site) parts(now bool) topology.Parts {
	var p topology.Parts
	dead := map[string]bool{}
	for _, w := range s.Switches {
		p.Switches = append(p.Switches, topology.Switch{Name: w.Name, Level: w.Level})
		dead[w.Name] = w.Down
	}
	for _, l := range s.Links {
		p.Links = append(p.Links, topology.Link{A: l.A, B: l.B, Rate: one, Down: now && (l.Down || dead[l.A] || dead[l.B])})
	}
	for _, h := range s.Hosts {
		for i, t := range h.Ports {
			p.Terminals = append(p.Terminals, topology.Terminal{Name: fmt.Sprintf("%s.%d", h.Name, i), Switch: t.Switch,
				Rate: one, Down: now && (t.Down || dead[t.Switch])})
		}
	}
	return p
}

var one = big.NewRat(1, 1)

func exact(b topology.Bracket) string {
	if r, ok := b.Exact(); ok {
		return r.RatString()
	}
	if b.Low == nil {
		return "none.." + b.High.RatString()
	}
	return b.Low.RatString() + ".." + b.High.RatString()
}
