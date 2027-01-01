// SPDX-License-Identifier: Apache-2.0

package command

import (
	"fmt"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/network/ether"
	"github.com/sineferro/flightpath/topology/cabling"
)

// partOf is what one part of the site runs of the networks: of an Ethernet its own switches and hosts, and an NVLink domain whole
// or not at all. Those with nothing in the part are left out.
func partOf(all []wired, pods fabric.Pods, part string) (own []wired, err error) {
	if _, is := pods[part]; !is && part != fabric.Spine {
		return nil, usage(fmt.Sprintf("--part is %s, and the file of --networks has no such pod", part))
	}
	for _, w := range all {
		if w.kind == site.InfiniBand {
			return nil, usage(fmt.Sprintf("%s is an InfiniBand, which is not split by pod: one subnet has one ibsim and one "+
				"OpenSM. Run it whole in a serve of its own, and take it out of this file", w.name))
		}
		cables := w.links()
		parts, err := pods.Divide(cables, w.isSwitch())
		if err != nil {
			return nil, usage(fmt.Sprintf("the network %s: %v", w.name, err))
		}
		mine := parts.Own(part, cables)
		if len(mine) == 0 {
			continue
		}
		if w.kind == site.NVLink {
			for _, l := range cables {
				if a, b := parts[l.A.Enclosure], parts[l.B.Enclosure]; a != part || b != part {
					return nil, usage(fmt.Sprintf("the NVLink domain %s is in several parts: its cable from %s/%s to %s/%s is "+
						"not in %s: name all of its switches in one pod",
						w.name, l.A.Enclosure, l.A.Port, l.B.Enclosure, l.B.Port, part))
				}
			}
			own = append(own, w)
			continue
		}
		w.whole, w.split = w.Design, &ether.Split{Pods: pods, Part: part, Cables: cables}
		w.parts, w.Design = parts, cut(w.Design, parts, part)
		own = append(own, w)
	}
	if len(own) == 0 {
		return nil, usage(fmt.Sprintf("no cable of the networks ends in the part %s", part))
	}
	return own, nil
}

func (w wired) isSwitch() func(fabric.End) bool {
	switches := map[string]bool{}
	for _, s := range w.Switches {
		switches[s.Name] = true
	}
	return func(e fabric.End) bool { return switches[e.Enclosure] }
}

// cut is the part of a design, with the switches that its trunks lead to.
func cut(d *cabling.Design, parts fabric.Parts, part string) *cabling.Design {
	own, network := *d, *d.Network
	own.Network = &network
	own.Cables, own.Hosts, own.Switches = nil, nil, nil
	there := map[string]bool{}
	for _, c := range d.Cables {
		if parts[c.A.Name] == part || parts[c.B.Name] == part {
			own.Cables = append(own.Cables, c)
			there[c.A.Name], there[c.B.Name] = true, true
		}
	}
	for _, h := range d.Hosts {
		if there[h.Name] {
			own.Hosts = append(own.Hosts, h)
		}
	}
	for _, s := range d.Switches {
		if there[s.Name] {
			own.Switches = append(own.Switches, s)
		}
	}
	return &own
}

// foreign says whether a switch is only the other end of a trunk.
func (w wired) foreign(name string) bool {
	return w.split != nil && w.parts[name] != w.split.Part
}
