// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"fmt"
	"strings"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/rails"
)

// The families of networks, by which their ports are named.
const (
	Ethernet   = "Ethernet"
	InfiniBand = "InfiniBand"
	NVLink     = "NVLink" // the technology is called so too, and has no data rate that is published
)

// Family is that of a technology. The error is for one that is not known.
func Family(technology string) (string, error) {
	if technology == NVLink {
		return NVLink, nil
	}
	if _, err := topology.LaneRate(technology); err != nil {
		return "", err
	}
	if strings.HasPrefix(technology, "Ethernet ") {
		return Ethernet, nil
	}
	return InfiniBand, nil
}

// ports is what the ports of a design are called: in its file, in a report on it, and where it runs.
type ports struct {
	host   []string        // those of every host
	number map[string]int  // of each of these, from 1
	prefix string          // of a switch's ports, before their number
	hosts  map[string]bool // which have ports by the names in host
	of     map[string]int  // how many each switch has
}

func (d *Design) ports() ports {
	family, _ := Family(d.Technology) //nolint:errcheck // Read refuses one that is not known
	p := ports{number: map[string]int{}, prefix: "p", hosts: map[string]bool{}, of: map[string]int{}}
	if family == Ethernet {
		p.prefix = "swp"
	}
	alike := map[rails.Label]int{}
	for i, l := range d.Adapters {
		name := fmt.Sprintf("hca%d", i)
		switch {
		case family == Ethernet:
			name = fmt.Sprintf("eth%d", i)
		case family == NVLink && l.Rail > 0: // it is the GPU's number, and else a GPU has a port in each plane
			l.Plane = 0
			name = fmt.Sprintf("gpu%d-nvlink%d", l.Rail-1, alike[l])
		case family == NVLink:
			name = fmt.Sprintf("gpu%d-nvlink%d", alike[l], l.Plane-1)
		}
		alike[l]++
		p.host, p.number[name] = append(p.host, name), i+1
	}
	for _, h := range d.Hosts {
		p.hosts[h.Name] = true
	}
	for _, s := range d.Switches {
		p.of[s.Name] = s.Ports
	}
	return p
}

// PortNames gives what the port of an end is called: eth0, hca0 or gpu0-nvlink0 and on for a host's, swp1 or p1 and on for a
// switch's.
func (d *Design) PortNames() func(End) string { return d.ports().name }

func (p ports) name(e End) string {
	if p.hosts[e.Name] {
		return p.host[e.Port-1]
	}
	return fmt.Sprint(p.prefix, e.Port)
}

func (p ports) text(e End) string { return e.Name + "/" + p.name(e) }

// read is the opposite of text.
func (p ports) read(text string) (End, error) {
	box, port, _ := strings.Cut(text, "/")
	n, count := p.number[port], len(p.host)
	if !p.hosts[box] {
		count = p.of[box]
		after, _ := strings.CutPrefix(port, p.prefix)
		if n, _ = number(after); after == port {
			n = 0
		}
	}
	if n > 0 && n <= count {
		return End{box, n}, nil
	}
	why := "no host or switch with ports has that name"
	if bare, is := number(port); is && bare > 0 && bare <= count {
		why = fmt.Sprintf("port %d is %s", bare, p.text(End{box, bare}))
	} else if count > 0 {
		why = fmt.Sprintf("%s has %s to %s", box, p.name(End{box, 1}), p.name(End{box, count}))
	}
	return End{}, fmt.Errorf("%w: there is no port %q: %s", ErrBroken, text, why)
}
