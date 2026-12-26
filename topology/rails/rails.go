// SPDX-License-Identifier: Apache-2.0

// Package rails answers whether a fabric is rail-optimized, names the cables that are wrong and plans a rail-optimized fat-tree.
// docs/math/rails.md has the definitions and the proofs.
package rails

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"math/bits"
	"slices"
)

// The bounds on what is taken.
const (
	MaxSwitches = 1 << 16
	MaxHosts    = 1 << 16
	MaxPorts    = 1 << 20
	MaxLinks    = 1 << 21
	MaxRails    = 64
	MaxPlanes   = 8
	maxWork     = 1 << 32 // steps of a few instructions each
)

var (
	ErrInput = errors.New("not a fabric with rails")
	ErrSize  = errors.New("too large")
)

// Site is a fabric as it is told. The order of its parts changes no answer.
type Site struct {
	Switches      []Switch
	Links         []Link
	Hosts         []Host
	Rails, Planes int // how many there are; 0 for as many as are seen
	Intent        Intent
}

// Switch has its level, 1 for a leaf, which has to be told.
type Switch struct {
	Name  string
	Level int
	Ports int // that can take cables of hosts, used or not; 0 where it is not told, and then there is room for all
	Down  bool
}

type Link struct {
	A, B string
	Down bool
}

// Class says whether a host has rails: storage and management have none.
type Class int

const (
	Unsaid Class = iota
	Railed
	Other
)

type Host struct {
	Name  string
	Class Class
	Group string  // the rail-aligned group that the site counts it to, or ""
	Kind  []Label // the ports that a host of its kind is meant to have, or none for not told
	Ports []Port  // those that have a cable
}

// Label is the number of an adapter in its host and the plane of the port, both from 1; 0 is not told.
type Label struct {
	Rail  int `json:"rail"`
	Plane int `json:"plane"`
}

type Port struct {
	Label
	Switch string
	Down   bool
}

// Intent is what the site wants to have, as far as it says.
type Intent struct {
	Kind      Kind
	Sets      [][]int // which rails share a leaf
	OwnLeaves bool    // no leaf serves two groups
}

type Kind string

const (
	Optimized Kind = "rail-optimized" // every two leaves of a plane have a way up and then down
	Only      Kind = "rail-only"      // two leaves have one exactly if they share a rail
)

// bit is that of a rail or a plane, and nothing for one that is not told.
func bit(i int) uint64 {
	if i == 0 {
		return 0
	}
	return 1 << (i - 1)
}

type port struct {
	Label
	at   int
	down bool // its own cable
}

func (p port) told() bool { return p.Rail > 0 && p.Plane > 0 }

type host struct {
	name  string
	class Class
	group string
	kind  []Label // sorted; nil if it is not known
	ports []port
	wrong []Label // that it cannot have
}

// view is a site with numbers for names, in the order of the names.
type view struct {
	switches []Switch
	links    [][2]int // those that work
	hosts    []*host
	rails    uint64
	told     bool // the rails are, and not only seen
	every    []Label
	sets     []uint64 // of rails, of the intent
	intent   Intent
	now      bool
	work     int64
}

// off says that a port does not work.
func (v *view) off(p port) bool { return p.down || v.now && v.switches[p.at].Down }

// full says that every port that the host is meant to have works.
func (v *view) full(h *host) bool {
	return h.kind != nil && len(h.kind) == len(h.ports) && !slices.ContainsFunc(h.ports, v.off)
}

// spend counts work before it is done.
func (v *view) spend(n int) error {
	if v.work += int64(n); v.work > maxWork {
		return fmt.Errorf("rails: %w: more work than is allowed", ErrSize)
	}
	return nil
}

// working has the ports that work, each with the place of its host.
func (v *view) working(hosts []*host) iter.Seq2[int, port] {
	return func(yield func(int, port) bool) {
		for x, h := range hosts {
			for _, p := range h.ports {
				if !v.off(p) && !yield(x, p) {
					return
				}
			}
		}
	}
}

func bad(format string, a ...any) error {
	return fmt.Errorf("rails: %w: "+format, append([]any{ErrInput}, a...)...)
}

// read checks a site. Of what is down it keeps the ports and marks them, as they say what was meant.
func read(s Site, now bool) (*view, error) {
	ports := 0
	for _, h := range s.Hosts {
		ports += len(h.Ports) + len(h.Kind)
	}
	if len(s.Switches) > MaxSwitches || len(s.Hosts) > MaxHosts || ports > 2*MaxPorts || len(s.Links) > MaxLinks {
		return nil, fmt.Errorf("rails: %w: at most %d switches, %d hosts, %d ports and %d links",
			ErrSize, MaxSwitches, MaxHosts, MaxPorts, MaxLinks)
	}
	if s.Rails < 0 || s.Rails > MaxRails || s.Planes < 0 || s.Planes > MaxPlanes {
		return nil, bad("%d rails and %d planes: at most %d and %d", s.Rails, s.Planes, MaxRails, MaxPlanes)
	}
	v := &view{intent: s.Intent, now: now}
	v.switches = slices.SortedFunc(slices.Values(s.Switches), func(a, b Switch) int { return cmp.Compare(a.Name, b.Name) })
	index := map[string]int{}
	for i, w := range v.switches {
		if _, twice := index[w.Name]; twice || w.Name == "" || w.Level < 1 || w.Ports < 0 {
			return nil, bad("switch %q needs a name of its own and a level", w.Name)
		}
		index[w.Name] = i
	}
	for _, l := range s.Links {
		a, known := index[l.A]
		b, too := index[l.B]
		if !known || !too || a == b {
			return nil, bad("a cable from %q to %q", l.A, l.B)
		}
		if !now || !l.Down && !v.switches[a].Down && !v.switches[b].Down {
			v.links = append(v.links, [2]int{a, b})
		}
	}
	if err := v.readHosts(s, index); err != nil {
		return nil, err
	}
	return v, v.readLabels(s)
}

func (v *view) readHosts(s Site, index map[string]int) error {
	for _, in := range slices.SortedFunc(slices.Values(s.Hosts), func(a, b Host) int { return cmp.Compare(a.Name, b.Name) }) {
		if n := len(v.hosts); in.Name == "" || n > 0 && v.hosts[n-1].name == in.Name || in.Class < Unsaid || in.Class > Other {
			return bad("host %q needs a name of its own and a class", in.Name)
		}
		h := &host{name: in.Name, class: in.Class, group: in.Group, kind: slices.SortedFunc(slices.Values(in.Kind), order)}
		for i, l := range h.kind {
			if l.Rail < 1 || l.Rail > MaxRails || l.Plane < 1 || l.Plane > MaxPlanes || i > 0 && l == h.kind[i-1] {
				return bad("host %q is meant to have rail %d in plane %d, or that twice", in.Name, l.Rail, l.Plane)
			}
		}
		for _, p := range in.Ports {
			at, known := index[p.Switch]
			if !known || p.Rail < 0 || p.Rail > MaxRails || p.Plane < 0 || p.Plane > MaxPlanes {
				return bad("host %q has rail %d in plane %d at switch %q", in.Name, p.Rail, p.Plane, p.Switch)
			}
			h.ports = append(h.ports, port{p.Label, at, v.now && p.Down})
		}
		slices.SortStableFunc(h.ports, func(a, b port) int { return cmp.Or(order(a.Label, b.Label), a.at-b.at) })
		v.hosts = append(v.hosts, h)
	}
	return nil
}

func order(a, b Label) int { return cmp.Or(a.Rail-b.Rail, a.Plane-b.Plane) }

// readLabels finds what rails and planes there are, told or seen, and which numbers a host cannot have.
func (v *view) readLabels(s Site) error {
	for _, in := range s.Intent.Sets {
		var set uint64
		for _, i := range in {
			if i < 1 || i > MaxRails || (v.rails|set)&bit(i) != 0 {
				return bad("the intent has rail %d twice, or it cannot be", i)
			}
			set |= bit(i)
		}
		v.sets, v.rails = append(v.sets, set), v.rails|set
	}
	if all := uint64(1)<<s.Rails - 1; s.Rails > 0 {
		if v.rails != 0 && v.rails != all {
			return bad("the intent has %d of %d rails", bits.OnesCount64(v.rails), s.Rails)
		}
		v.rails = all
	}
	v.told = v.rails != 0
	var rails, planes uint64
	blank, most, twice := false, 0, 1
	for _, h := range v.hosts {
		if h.class == Other {
			continue
		}
		most = max(most, len(h.ports))
		for _, l := range h.kind {
			rails, planes = rails|bit(l.Rail), planes|bit(l.Plane)
		}
		numbers := map[int]int{}
		for _, p := range h.ports {
			rails, planes = rails|bit(p.Rail), planes|bit(p.Plane)
			if blank = blank || p.Rail == 0; p.Rail > 0 {
				numbers[p.Rail]++
				twice = max(twice, numbers[p.Rail])
			}
		}
	}
	if s.Planes > 0 {
		planes = 1<<s.Planes - 1
	} else if planes == 0 {
		planes = 1<<min(twice, MaxPlanes) - 1
	}
	if !v.told {
		v.rails = rails
		need := ceil(most, bits.OnesCount64(planes))
		if need > MaxRails {
			return bad("a host with %d ports", most)
		}
		for blank && bits.OnesCount64(v.rails) < need {
			v.rails |= v.rails + 1
		}
	}
	for i := range MaxRails {
		for q := range MaxPlanes {
			if v.rails>>i&1 != 0 && planes>>q&1 != 0 {
				v.every = append(v.every, Label{i + 1, q + 1})
			}
		}
	}
	for _, h := range v.hosts {
		if h.class == Railed {
			v.check(h, planes)
		}
	}
	return nil
}

// check finds the numbers that a host cannot have: there twice, not meant, or beyond the rails and planes that are told.
func (v *view) check(h *host, planes uint64) {
	if h.kind == nil && len(h.ports) == len(v.every) {
		h.kind = v.every
	}
	meant := h.kind
	if meant == nil {
		meant = v.every
	}
	beyond := func(l Label) bool { return bit(l.Rail)&^v.rails != 0 || bit(l.Plane)&^planes != 0 }
	for _, l := range h.kind {
		if beyond(l) {
			h.wrong = append(h.wrong, l)
		}
	}
	for i := range h.ports {
		p := &h.ports[i]
		if p.Plane == 0 && bits.OnesCount64(planes) == 1 {
			p.Plane = bits.Len64(planes)
		}
		_, is := slices.BinarySearchFunc(meant, p.Label, order)
		twice := i > 0 && h.ports[i-1].Label == p.Label
		if beyond(p.Label) || p.told() && (!is || twice) {
			h.wrong = append(h.wrong, p.Label)
		}
	}
	if h.wrong == nil && len(h.ports) > len(meant) {
		h.wrong = []Label{}
	}
	slices.SortFunc(h.wrong, order)
	h.wrong = slices.Compact(h.wrong)
}
