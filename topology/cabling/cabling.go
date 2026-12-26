// SPDX-License-Identifier: Apache-2.0

// Package cabling lays the cables of a network that was planned, each by its port at both ends, and makes such a network from a
// few parameters. The same parameters always give the same cables. docs/guides/cabling.md has the order in which ports are used.
package cabling

import (
	"cmp"
	"fmt"
	"math/big"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
)

// Network is hosts, switches and every cable. All cables have the same rate.
type Network struct {
	Adapters []rails.Label // the ports of every host, from port 1 on. A rail of 0 is none
	Hosts    []Host
	Switches []Switch
	Cables   []Cable
}

type Host struct {
	Name  string
	Group string // the hosts whose rails share leaves, "" for none
}

// Switch has the ports 1 to Hosts for hosts, and the others up to Ports for switches.
type Switch struct {
	Name         string
	Level        int
	Group        string // of a dragonfly, or ""
	Plane        int    // from 1
	Hosts, Ports int
}

// Cable has the end of a host, or else of the lower or the earlier switch, in A.
type Cable struct{ A, B End }

// End is a port of a host or of a switch by its number, from 1. Design.PortNames has what it is called.
type End struct {
	Name string
	Port int
}

func (n *Network) join(a string, portA int, b string, portB int) {
	n.Cables = append(n.Cables, Cable{End{a, portA}, End{b, portB}})
}

// prefix is what the names of a plane's switches begin with.
func prefix(plane, planes int) string {
	if planes < 2 {
		return ""
	}
	return fmt.Sprintf("p%d-", plane)
}

// railed has the hosts of a plan with groups of so many, on leaves that have down ports for hosts. With one rail it is told of
// none.
func railed(w rails.Want, leaves, group, down int) *Network {
	n, planes, sets := &Network{}, max(w.Planes, 1), w.Rails/w.OnLeaf
	for x := range w.Hosts {
		h := Host{Name: hostName(x)}
		if w.Rails > 1 {
			h.Group = fmt.Sprintf("group-%d", x/group+1)
		}
		n.Hosts = append(n.Hosts, h)
	}
	for i := range w.Rails {
		for q := range planes {
			l := rails.Label{Plane: q + 1}
			if w.Rails > 1 {
				l.Rail = i + 1
			}
			n.Adapters = append(n.Adapters, l)
		}
	}
	for q := range planes {
		for l := range leaves {
			n.Switches = append(n.Switches, Switch{Name: leaf(q, planes, l), Level: 1, Plane: q + 1, Hosts: down, Ports: w.Radix})
		}
		for from := 0; from < w.Hosts; from += group {
			for i := range w.Rails {
				for x := from; x < min(from+group, w.Hosts); x++ {
					n.join(n.Hosts[x].Name, i*planes+q+1, leaf(q, planes, from/group*sets+i/w.OnLeaf), i%w.OnLeaf*group+x-from+1)
				}
			}
		}
	}
	return n
}

func hostName(x int) string { return fmt.Sprintf("host-%d", x+1) }

func leaf(plane, planes, l int) string { return fmt.Sprintf("%sleaf-%d", prefix(plane+1, planes), l+1) }

// Two lays the cables of a plan of two tiers, which is of that want. Ports for others are kept free.
func Two(w rails.Want, p rails.Plan) *Network {
	down := p.Group*w.OnLeaf + w.Others
	n, planes := railed(w, p.Leaves, p.Group, down), max(w.Planes, 1)
	for q := range planes {
		port := down
		for j, trunk := range p.Trunks {
			spine := fmt.Sprintf("%sspine-%d", prefix(q+1, planes), j+1)
			n.Switches = append(n.Switches, Switch{Name: spine, Level: 2, Plane: q + 1, Ports: w.Radix})
			for c := range trunk {
				port++
				for l := range p.Leaves {
					n.join(leaf(q, planes, l), port, spine, c*p.Leaves+l+1)
				}
			}
		}
	}
	return n
}

// Three lays the cables of a plan of three tiers, which is of that want and of pods with so many leaves.
func Three(w rails.Want, pod int, p rails.Pods) *Network {
	group := min(w.Group, (w.Radix/2-w.Others)/w.OnLeaf)
	down := group*w.OnLeaf + w.Others
	n, planes := railed(w, p.Leaves, group, down), max(w.Planes, 1)
	each := p.MiddleUp / p.CoreTrunk // the cores of a set
	for q := range planes {
		middle := func(d, m int) string { return fmt.Sprintf("%sspine-%d", prefix(q+1, planes), d*p.Middles+m+1) }
		core := func(c int) string { return fmt.Sprintf("%score-%d", prefix(q+1, planes), c+1) }
		for i := range p.Pods * p.Middles {
			n.Switches = append(n.Switches, Switch{Name: middle(0, i), Level: 2, Plane: q + 1, Ports: w.Radix})
		}
		for c := range p.Cores {
			n.Switches = append(n.Switches, Switch{Name: core(c), Level: 3, Plane: q + 1, Ports: w.Radix})
		}
		for d := range p.Pods {
			for m := range p.Middles {
				for c := range p.Trunk {
					for l := d * pod; l < min((d+1)*pod, p.Leaves); l++ {
						n.join(leaf(q, planes, l), down+m*p.Trunk+c+1, middle(d, m), c*pod+l%pod+1)
					}
				}
			}
		}
		for m := range p.Middles {
			for j := range each {
				for c := range p.CoreTrunk {
					for d := range p.Pods {
						n.join(middle(d, m), pod*p.Trunk+j*p.CoreTrunk+c+1, core(m*each+j), c*p.Pods+d+1)
					}
				}
			}
		}
	}
	return n
}

// Dragonfly lays the cables of a design, on switches of that radix, with a host of one adapter in every place. Ports for
// global cables that stay over are left empty.
func Dragonfly(d dragonfly.Design, radix int) (*Network, error) {
	f, err := d.Figures()
	if err != nil {
		return nil, err
	}
	n := &Network{Adapters: []rails.Label{{Plane: 1}}}
	kind, carriers, near := "router", d.Routers, (d.Routers-1)*d.Trunk+d.Terminals
	if d.Spines > 0 {
		kind, carriers, near = "leaf", d.Spines, d.Routers*d.Trunk
	}
	name := func(g int, kind string, i int) string { return fmt.Sprintf("group-%d-%s-%d", g+1, kind, i+1) }
	for g := range d.Groups {
		group := fmt.Sprintf("group-%d", g+1)
		for r := range d.Routers {
			n.Switches = append(n.Switches, Switch{Name: name(g, kind, r), Level: 1, Group: group, Plane: 1, Hosts: d.Terminals,
				Ports: radix})
			for p := range d.Terminals {
				n.Hosts = append(n.Hosts, Host{Name: hostName(len(n.Hosts))})
				n.join(n.Hosts[len(n.Hosts)-1].Name, 1, name(g, kind, r), p+1)
			}
		}
		for s := range d.Spines {
			n.Switches = append(n.Switches, Switch{Name: name(g, "spine", s), Level: 2, Group: group, Plane: 1, Ports: radix})
		}
	}
	for c := range d.Trunk {
		for r := range d.Routers {
			for s := range d.Spines {
				for g := range d.Groups {
					n.join(name(g, kind, r), d.Terminals+s*d.Trunk+c+1, name(g, "spine", s), c*d.Routers+r+1)
				}
			}
			for r2 := r + 1; r2 < d.Routers && d.Spines == 0; r2++ {
				for g := range d.Groups {
					first := d.Terminals + c*(d.Routers-1)
					n.join(name(g, kind, r), first+r2, name(g, kind, r2), first+r+1)
				}
			}
		}
	}
	if d.Spines > 0 {
		kind = "spine"
	}
	// The cables of two groups are on switches one after the other, so that no switch has two of them before each has one.
	for apart := 1; apart < d.Groups; apart++ {
		for c := range f.Between {
			a, b := (apart-1)*f.Between+c, (d.Groups-1-apart)*f.Between+c
			for g := range d.Groups - apart {
				n.join(name(g, kind, a%carriers), near+a/carriers+1, name(g+apart, kind, b%carriers), near+b/carriers+1)
			}
		}
	}
	return n, nil
}

// Plane has the switches of one plane, the cables between them, and each cable of a host there as a terminal, for the figures of
// package topology.
func (n *Network) Plane(plane int, rate *big.Rat) topology.Parts {
	var p topology.Parts
	in := map[string]bool{}
	for _, s := range n.Switches {
		if s.Plane != plane {
			continue
		}
		in[s.Name] = true
		var ports []topology.Ports
		for _, q := range []topology.Ports{{Count: s.Hosts, Rate: rate, Terminals: true},
			{Count: s.Ports - s.Hosts, Rate: rate}} {
			if q.Count > 0 {
				ports = append(ports, q)
			}
		}
		p.Switches = append(p.Switches, topology.Switch{Name: s.Name, Level: s.Level, Ports: ports})
	}
	for _, c := range n.Cables {
		if in[c.A.Name] {
			p.Links = append(p.Links, topology.Link{A: c.A.Name, B: c.B.Name, Rate: rate})
		} else if in[c.B.Name] {
			p.Terminals = append(p.Terminals, topology.Terminal{Name: fmt.Sprint(c.A.Name, "/", c.A.Port), Switch: c.B.Name,
				Rate: rate})
		}
	}
	return p
}

// Rails is the network for package rails.
func (n *Network) Rails() rails.Site {
	s, at := rails.Site{}, map[string]int{}
	for i, h := range n.Hosts {
		at[h.Name] = i
		s.Hosts = append(s.Hosts, rails.Host{Name: h.Name, Class: rails.Railed, Group: h.Group, Kind: n.Adapters})
	}
	for _, w := range n.Switches {
		s.Switches = append(s.Switches, rails.Switch{Name: w.Name, Level: w.Level, Ports: w.Hosts})
	}
	for _, c := range n.Cables {
		if i, host := at[c.A.Name]; host {
			s.Hosts[i].Ports = append(s.Hosts[i].Ports, rails.Port{Label: n.Adapters[c.A.Port-1], Switch: c.B.Name})
		} else {
			s.Links = append(s.Links, rails.Link{A: c.A.Name, B: c.B.Name})
		}
	}
	return s
}

// Groups is the group of each switch, for package dragonfly.
func (n *Network) Groups() map[string]string {
	all := map[string]string{}
	for _, s := range n.Switches {
		all[s.Name] = s.Group
	}
	return all
}

// check says what is broken: a name that is there twice or not at all, a port that is not there or has two cables.
func (d *Design) check() error { return cmp.Or(d.checkNodes(), d.checkCables()) }

func (d *Design) checkNodes() error {
	taken := map[string]bool{"": true}
	for _, h := range d.Hosts {
		if taken[h.Name] {
			return fmt.Errorf("%w: host %q is there twice, or has no name", ErrBroken, h.Name)
		}
		taken[h.Name] = true
	}
	for _, s := range d.Switches {
		if taken[s.Name] || s.Ports < 1 || s.Hosts < 0 || s.Hosts > s.Ports || s.Level < 1 || s.Plane < 1 {
			return fmt.Errorf("%w: switch %q needs a name of its own, a level, a plane and ports", ErrBroken, s.Name)
		}
		taken[s.Name] = true
	}
	return nil
}

func (d *Design) checkCables() error {
	names, taken := d.ports(), map[End]bool{}
	for _, c := range d.Cables {
		for _, e := range []End{c.A, c.B} {
			count, is := names.of[e.Name]
			if names.hosts[e.Name] {
				count, is = len(d.Adapters), true
			}
			if !is || e.Port < 1 || e.Port > count {
				return fmt.Errorf("%w: %q has no port with the number %d", ErrBroken, e.Name, e.Port)
			}
			if taken[e] {
				return fmt.Errorf("%w: two cables in port %s", ErrBroken, names.text(e))
			}
			taken[e] = true
		}
		if names.hosts[c.B.Name] {
			return fmt.Errorf("%w: a cable from %s to %s, which is no switch", ErrBroken, names.text(c.A), names.text(c.B))
		}
	}
	return nil
}

// planes is how many there are.
func (n *Network) planes() (most int) {
	for _, s := range n.Switches {
		most = max(most, s.Plane)
	}
	return cmp.Or(most, 1)
}
