// SPDX-License-Identifier: Apache-2.0

package report

import (
	"slices"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/rails"
)

type label struct {
	host string
	rails.Label
}

// askRails asks whether the network is rail-optimized.
func (n *net) askRails() {
	n.Rails.Word = rails.Open
	if n.level != "" {
		n.Rails.Without = notTold(n.level)
		return
	}
	in := rails.Site{Rails: n.told.Want.Rails}
	switch n.told.Want.Shape {
	case cabling.FatTree:
		in.Intent.Kind = rails.Optimized
	case RailOnly:
		in.Intent.Kind = rails.Only
	}
	for _, s := range n.parts.Switches {
		w := rails.Switch{Name: s.Name, Level: s.Level, Down: n.dead[s.Name]}
		for _, p := range s.Ports {
			if p.Terminals {
				w.Ports += p.Count
			}
		}
		in.Switches = append(in.Switches, w)
	}
	for _, l := range n.parts.Links {
		in.Links = append(in.Links, rails.Link{A: l.A, B: l.B, Down: l.Down})
	}
	names := map[label]string{}
	in.Hosts = n.railHosts(names)
	if len(names) == 0 && n.told.Want.Rails == 0 {
		n.Rails.None = NoRails
		return
	}
	a, err := rails.Cabled(in)
	if err == nil && n.Now {
		n.Rails.AsCabled = a.Word
		a, err = rails.Now(in)
	}
	if err != nil {
		n.Rails.Without = failed(err)
		return
	}
	n.answer(a, names)
}

func (n *net) railHosts(names map[label]string) []rails.Host {
	cabled := map[string]topology.Terminal{}
	for _, t := range n.parts.Terminals {
		cabled[t.Name] = t
	}
	var hosts []rails.Host
	for _, told := range n.told.Hosts {
		h := rails.Host{Name: told.Name, Group: told.Group}
		unsaid := false
		for _, p := range told.Ports {
			l := rails.Label{Rail: max(p.Rail, 0), Plane: p.Plane}
			var on []rails.Port
			if t, ok := cabled[p.Name]; ok {
				on = []rails.Port{{Label: l, Switch: t.Switch, Down: t.Down}}
			}
			if p.Rail == NoRail {
				hosts = append(hosts, rails.Host{Name: p.Name, Class: rails.Other, Ports: on})
				continue
			}
			h.Ports = append(h.Ports, on...)
			if p.Rail == 0 {
				unsaid = true
				continue
			}
			h.Class, h.Kind = rails.Railed, append(h.Kind, l)
			names[label{told.Name, l}] = p.Name
		}
		if unsaid {
			h.Kind = nil
		}
		if h.Class == rails.Railed || len(h.Ports) > 0 {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

func (n *net) answer(a rails.Answer, names map[label]string) {
	r := &n.Rails
	r.Answer = a
	r.Count = len(slices.Compact(slices.Sorted(slices.Values(slices.Concat(a.Sets...)))))
	planes := map[int]bool{}
	for l := range names {
		planes[l.Plane] = true
	}
	r.Planes = len(planes)
	if a.List != nil {
		r.List = &List{None: a.List.None}
		for _, m := range a.List.Moves {
			r.List.Moves = append(r.List.Moves, Move{names[label{m.Host, m.Label}], m.From, m.To})
		}
	}
	for _, f := range a.Faults {
		out := Fault{Fault: f}
		for _, c := range f.Cables {
			out.Cables = append(out.Cables, n.cables[pair(c[0], c[1])]...)
		}
		for _, l := range f.Labels {
			if port := names[label{f.Host, l}]; port != "" {
				out.Ports = append(out.Ports, port)
			}
		}
		r.Faults = append(r.Faults, out)
	}
	if i := slices.IndexFunc(a.Missing, func(m rails.Missing) bool { return m.What == rails.InGroups }); i >= 0 {
		r.Needs = n.host(a.Missing[i].Host).Key + ".group"
	}
	if a.Word == rails.Open {
		if r.Without = notTold(n.railNeeds(a.Missing[0])); r.None == "" {
			r.None = NoPair
		}
	}
}

// host is the one that something is missing of, and an empty one where nothing is missing but a second host.
func (n *net) host(name string) (h Host) {
	if i := slices.IndexFunc(n.told.Hosts, func(h Host) bool { return h.Name == name }); i >= 0 {
		h = n.told.Hosts[i]
	}
	return h
}

// railNeeds is the key by which the rail that is missing would be told, or "" where that is a second host.
func (n *net) railNeeds(m rails.Missing) string {
	for _, p := range n.host(m.Host).Ports {
		if p.Rail == 0 {
			return p.Key + ".rail"
		}
	}
	return ""
}
