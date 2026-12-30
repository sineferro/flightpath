// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
)

// What follows is the definition word for word, by trying everything, and shares nothing with the code that it tests.

// told is a host with all told: the ports it is meant to have, and where they are.
type told struct {
	meant map[Label]bool
	at    map[Label]string
}

type meaning struct {
	site   Site
	rails  map[int]bool
	planes map[int]bool
	way    map[[2]string]bool // up and then down
	piece  map[string]string
}

func meaningOf(s Site) *meaning {
	m := &meaning{site: s, rails: map[int]bool{}, planes: map[int]bool{}, way: map[[2]string]bool{}, piece: map[string]string{}}
	most, blank, twice := 0, false, 1
	for i := range s.Rails {
		m.rails[i+1] = true
	}
	for i := range s.Planes {
		m.planes[i+1] = true
	}
	for _, h := range s.Hosts {
		if h.Class == Other {
			continue
		}
		labels := slices.Clone(h.Kind)
		count := map[int]int{}
		for _, p := range h.Ports {
			labels = append(labels, p.Label)
			count[p.Rail]++
			if blank = blank || p.Rail == 0; p.Rail > 0 {
				twice = max(twice, count[p.Rail])
			}
		}
		most = max(most, len(h.Ports))
		for _, l := range labels {
			if l.Rail > 0 {
				m.rails[l.Rail] = true
			}
			if l.Plane > 0 {
				m.planes[l.Plane] = true
			}
		}
	}
	for _, set := range s.Intent.Sets {
		for _, i := range set {
			m.rails[i] = true
		}
	}
	for q := 1; len(m.planes) < 1 || q <= twice && len(m.planes) == q-1; q++ {
		m.planes[q] = true
	}
	for i := 1; blank && s.Rails == 0 && len(m.rails)*len(m.planes) < most; i++ {
		m.rails[i] = true
	}
	level := map[string]int{}
	above := map[string][]string{}
	for _, w := range s.Switches {
		level[w.Name], m.piece[w.Name] = w.Level, w.Name
	}
	for range s.Switches {
		for _, l := range s.Links {
			low := min(m.piece[l.A], m.piece[l.B])
			m.piece[l.A], m.piece[l.B] = low, low
		}
	}
	for _, l := range s.Links {
		if level[l.A] < level[l.B] {
			above[l.A] = append(above[l.A], l.B)
		} else if level[l.B] < level[l.A] {
			above[l.B] = append(above[l.B], l.A)
		}
	}
	var climb func(string, func(string))
	climb = func(at string, see func(string)) {
		see(at)
		for _, up := range above[at] {
			climb(up, see)
		}
	}
	for _, a := range s.Switches {
		for _, b := range s.Switches {
			climb(a.Name, func(x string) {
				climb(b.Name, func(y string) {
					if x == y {
						m.way[[2]string{a.Name, b.Name}] = true
					}
				})
			})
		}
	}
	return m
}

// fillings yields every way to tell what is not told, each as the hosts that then have rails.
func (m *meaning) fillings(yield func(map[string]told)) {
	var every []Label
	for _, i := range keys(m.rails) {
		for _, q := range keys(m.planes) {
			every = append(every, Label{i, q})
		}
	}
	var choices [][]told // of each host; no ports at all and nothing meant stand for a host without rails
	for _, h := range m.site.Hosts {
		var mine []told
		if h.Class != Railed {
			mine = append(mine, told{})
		}
		if h.Class != Other {
			for set := range 1 << len(every) {
				meant := map[Label]bool{}
				for i, l := range every {
					if set>>i&1 != 0 {
						meant[l] = true
					}
				}
				lacks := slices.ContainsFunc(h.Kind, func(l Label) bool { return !meant[l] })
				if h.Kind != nil && (lacks || len(meant) != len(h.Kind)) {
					continue
				}
				eachFit(h.Ports, meant, map[Label]string{}, func(at map[Label]string) { mine = append(mine, told{meant, at}) })
			}
		}
		choices = append(choices, mine)
	}
	var pick func(n int, hosts map[string]told)
	pick = func(n int, hosts map[string]told) {
		if n == len(choices) {
			yield(hosts)
			return
		}
		for _, c := range choices[n] {
			if delete(hosts, m.site.Hosts[n].Name); c.meant != nil {
				hosts[m.site.Hosts[n].Name] = c
			}
			pick(n+1, hosts)
		}
	}
	pick(0, map[string]told{})
}

func eachFit(ports []Port, meant map[Label]bool, at map[Label]string, yield func(map[Label]string)) {
	if len(ports) == 0 {
		yield(maps.Clone(at))
		return
	}
	for l := range meant {
		p := ports[0]
		if _, used := at[l]; !used && (p.Rail == 0 || p.Rail == l.Rail) && (p.Plane == 0 || p.Plane == l.Plane) {
			at[l] = p.Switch
			eachFit(ports[1:], meant, at, yield)
			delete(at, l)
		}
	}
}

// says is "no", "nothing" to compare, or the kind.
func (m *meaning) says(hosts map[string]told, group func(string) string) string {
	type port struct {
		host string
		Label
		at string
	}
	var ends []port
	on := map[string]map[int]bool{}
	for _, name := range keys(hosts) {
		h := hosts[name]
		if len(h.at) < len(h.meant) {
			return "no"
		}
		for l, at := range h.at {
			ends = append(ends, port{name, l, at})
			put(on, at, l.Rail, true)
		}
	}
	home := map[string]string{}
	for name := range hosts {
		if home[name] = "said " + group(name); group(name) == "" {
			home[name] = name
		}
	}
	for range hosts {
		for _, a := range ends {
			for _, b := range ends {
				if a.at == b.at && group(a.host) == "" && group(b.host) == "" {
					low := min(home[a.host], home[b.host])
					home[a.host], home[b.host] = low, low
				}
			}
		}
	}
	part := func(rail int) int {
		return slices.IndexFunc(m.site.Intent.Sets, func(set []int) bool { return slices.Contains(set, rail) })
	}
	compared, joined, only := false, true, true
	for _, a := range ends {
		if len(on[a.at]) == len(m.rails) {
			return "no"
		}
		for _, b := range ends {
			if a.Plane != b.Plane {
				if m.piece[a.at] == m.piece[b.at] {
					return "no"
				}
				continue
			}
			if m.site.Intent.OwnLeaves && a.at == b.at && home[a.host] != home[b.host] {
				return "no"
			}
			if a.host != b.host && a.Rail == b.Rail && home[a.host] == home[b.host] {
				if compared = true; a.at != b.at {
					return "no"
				}
			}
			if at, has := hosts[a.host].at[b.Label]; a.at == b.at && has && at != a.at {
				return "no"
			}
			if len(m.site.Intent.Sets) > 0 {
				if same := part(a.Rail) == part(b.Rail); a.at == b.at && !same || a.host == b.host && same && a.at != b.at {
					return "no"
				}
			}
			if a.at != b.at {
				way, share := m.way[[2]string{a.at, b.at}], false
				for i := range on[a.at] {
					share = share || on[b.at][i]
				}
				joined, only = joined && way, only && way == share
			}
		}
	}
	want := m.site.Intent.Kind
	switch {
	case joined && want != Only && compared:
		return string(Optimized)
	case only && want != Optimized && compared:
		return string(Only)
	case joined && want != Only || only && want != Optimized:
		return "nothing"
	}
	return "no"
}

// all has what every filling says.
func (m *meaning) all(group func(string) string) map[string]bool {
	said := map[string]bool{}
	m.fillings(func(hosts map[string]told) { said[m.says(hosts, group)] = true })
	return said
}

// smallSite is of the kinds that go wrong: leaves shared by groups, unequal hosts, planes swapped, cables crossed, data missing.
func smallSite(r *rand.Rand) Site {
	shape := [][3]int{{2, 1, 4}, {2, 1, 3}, {3, 1, 3}, {2, 2, 3}, {4, 1, 3}, {3, 1, 4}}[r.IntN(6)]
	rails, planes, hosts := shape[0], shape[1], shape[2]
	pair := make([]int, rails)
	for i := range pair {
		if pair[i] = i; rails == 4 && r.IntN(3) > 0 || rails == 3 && r.IntN(4) == 0 {
			pair[i] = i % 2
		}
	}
	mode := r.IntN(5) // own leaves twice, all shared, the first shared, paired unlike
	named := r.IntN(3)
	w := wires{}
	groups := map[int]int{}
	for x := range hosts {
		g := r.IntN(2)
		groups[x+1] = g
		for i := range rails {
			set := pair[i]
			if mode == 4 && g == 1 && rails == 4 {
				set = i / 2
			}
			for q := range planes {
				own := g
				if mode == 2 || mode == 3 && set == 0 {
					own = 0
				}
				w[wire{x + 1, i + 1, q + 1}] = fmt.Sprintf("p%dl%d", q+1, own*4+set+1)
			}
		}
	}
	any := func() wire { return w.ports()[r.IntN(len(w))] }
	if planes == 2 && r.IntN(4) == 0 {
		x := 1 + r.IntN(hosts)
		w = w.crossed(wire{x, 1, 1}, wire{x, 1, 2}, wire{x, 2, 1}, wire{x, 2, 2})
	}
	if r.IntN(3) == 0 {
		if a, b := any(), any(); a != b {
			w = w.crossed(a, b)
		}
	}
	if r.IntN(10) == 0 {
		w[any()] = w[any()]
	}
	meant := maps.Clone(w)
	for x := range hosts {
		for r.IntN(5) == 0 {
			if k := any(); k.host == x+1 {
				delete(w, k)
				if r.IntN(2) == 0 {
					delete(meant, k)
				}
			}
		}
	}
	if len(w) == 0 {
		w = meant
	}
	s := w.site(0, r.IntN(4)/3+min(1, r.IntN(4)))
	for i := range s.Hosts {
		h := &s.Hosts[i]
		var x int
		_, _ = fmt.Sscanf(h.Name, "h%d", &x)
		if named > 0 && (named == 1 || r.IntN(4) > 0) {
			h.Group = fmt.Sprintf("g%d", groups[x])
		}
		h.Kind = nil
		for _, k := range meant.ports() {
			if k.host == x {
				h.Kind = append(h.Kind, Label{k.rail, k.plane})
			}
		}
	}
	if r.IntN(12) == 0 { // as many as the brute force bears
		for i := range min(3, len(s.Hosts)) {
			s.Hosts[len(s.Hosts)-1-i].Class = Unsaid
		}
	}
	for range max(0, r.IntN(5)-2) {
		h := &s.Hosts[r.IntN(len(s.Hosts))]
		switch p := r.IntN(len(h.Ports)); r.IntN(6) {
		case 0:
			h.Kind = nil
		case 1:
			h.Class, h.Kind = Unsaid, nil
		case 2, 3:
			h.Class = Unsaid
		case 4:
			h.Ports[p].Rail = 0
		case 5:
			if h.Ports[p].Plane = 0; r.IntN(2) == 0 {
				for i := range h.Ports {
					h.Ports[i].Rail = 0
				}
			}
		}
	}
	if r.IntN(6) == 0 && len(s.Links) > 0 {
		s.Links = slices.DeleteFunc(s.Links, func(Link) bool { return r.IntN(3) == 0 })
	}
	if r.IntN(6) == 0 { // some leaves joined one by one
		s.Links = nil
		for i := range 1 + r.IntN(3) {
			a, b := s.Hosts[r.IntN(len(s.Hosts))].Ports, s.Hosts[r.IntN(len(s.Hosts))].Ports
			s.spine(fmt.Sprintf("x%d", i), a[r.IntN(len(a))].Switch, b[r.IntN(len(b))].Switch)
		}
	}
	if r.IntN(2) == 0 {
		s.Rails, s.Planes = rails, planes
	}
	if h := s.Hosts[r.IntN(len(s.Hosts))]; r.IntN(12) == 0 {
		h.Ports[r.IntN(len(h.Ports))].Rail = 1 + r.IntN(rails)
	}
	s.Intent.OwnLeaves = r.IntN(6) == 0
	if r.IntN(8) == 0 {
		s.Intent.Kind = []Kind{Optimized, Only}[r.IntN(2)]
	}
	if r.IntN(10) == 0 {
		for set := range rails {
			var some []int
			for i, c := range pair {
				if c == set {
					some = append(some, i+1)
				}
			}
			if some != nil {
				s.Intent.Sets = append(s.Intent.Sets, some)
			}
		}
	}
	return s
}

// The answer is that of every filling. Where something is missing it may be left open though all say the same, and never more.
func TestMeaning(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	tally := map[string]int{}
	for n := range 5000 {
		s := smallSite(r)
		a, err := Cabled(s)
		if err != nil {
			t.Fatalf("%v\n%+v", err, s)
		}
		groups := map[string]string{}
		for _, h := range s.Hosts {
			groups[h.Name] = h.Group
		}
		m := meaningOf(s)
		said := m.all(func(host string) string { return groups[host] })
		want := string(Open)
		if len(said) == 1 && !said["nothing"] {
			want = keys(said)[0]
		} else if len(said) == 0 { // the host has a number twice
			want = "no"
		}
		got := map[Word]string{Yes: string(a.Kind), No: "no", Open: string(Open)}[a.Word]
		missing := len(a.Missing) > 0
		tally[got+" for "+want]++
		if got != want && (got != string(Open) || !missing) {
			t.Fatalf("site %d: %s, and all fillings say %v\n%s\n%+v", n, got, keys(said), a.text(), s)
		}
		if a.Word != No || !a.Certain || slices.ContainsFunc(s.Hosts, func(h Host) bool { return h.Group != "" }) {
			continue
		}
		tally["certain"]++
		for way := range 1 << (2 * len(s.Hosts)) { // four names are enough for every way to group four hosts
			in := func(host string) string {
				i := slices.IndexFunc(s.Hosts, func(h Host) bool { return h.Name == host })
				return fmt.Sprintf("g%d", way>>(2*i)&3)
			}
			said := m.all(in)
			if delete(said, "no"); len(said) > 0 {
				t.Fatalf("site %d is certain and some groups say %v\n%s\n%+v", n, keys(said), a.text(), s)
			}
		}
	}
	for _, k := range []string{"no for no", "rail-only for rail-only", "rail-optimized for rail-optimized", "certain",
		"cannot-be-told for cannot-be-told"} {
		if tally[k] < 100 {
			t.Errorf("too little of %s: %v", k, tally)
		}
	}
}
