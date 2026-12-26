// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"cmp"
	"fmt"
	"maps"
	"math/bits"
	"slices"

	"github.com/sineferro/flightpath/internal/union"
)

func keys[K cmp.Ordered, V any](m map[K]V) []K { return slices.Sorted(maps.Keys(m)) }

func put[K, L comparable, V any](m map[K]map[L]V, k K, l L, x V) {
	if m[k] == nil {
		m[k] = map[L]V{}
	}
	m[k][l] = x
}

func (v *view) names(at ...int) []string {
	out := make([]string, len(at))
	for i, s := range at {
		out[i] = v.switches[s].Name
	}
	return out
}

// faults has all that contradicts the definition by what was told alone, so that nothing told later can mend it.
func (v *view) faults(hosts []*host, home []int, groups []Group) []Fault {
	out := v.joined(hosts)
	for _, h := range hosts {
		if f := v.lacking(h); f != nil {
			out = append(out, *f)
		}
	}
	out = append(out, v.spread(hosts, home, groups)...)
	on, told := v.masks(hosts), map[int]uint64{}
	for l, rails := range on {
		told[l.at] |= rails
	}
	for _, s := range keys(told) {
		if told[s] != 0 && told[s] == v.rails {
			out = append(out, Fault{Rule: AllOnOne, Switches: v.names(s)})
		}
		asked := 0
		for _, set := range v.sets {
			if told[s]&set != 0 {
				asked++
			}
		}
		if asked > 1 {
			out = append(out, Fault{Rule: NotAsked, Switches: v.names(s)})
		}
	}
	mixed := map[int][]Label{}
	for _, h := range hosts {
		out = append(out, v.ofHost(h, on, told, mixed)...)
	}
	for _, s := range keys(mixed) {
		slices.SortFunc(mixed[s], order)
		out = append(out, Fault{Rule: Mixed, Switches: v.names(s), Labels: slices.Compact(mixed[s])})
	}
	return out
}

// joined looks for switches with ports of two planes, and for pieces of joined switches that hold two. Two ports of a host with
// one number are of two planes, and so are more ports than there are rails.
func (v *view) joined(hosts []*host) []Fault {
	piece := union.New[int](len(v.switches))
	for _, l := range v.links {
		piece.Join(l[0], l[1])
	}
	ports := map[int]map[int]int{}   // switch, plane: how many
	broken := map[int]map[int]bool{} // piece, host
	count, seen := map[[2]int]int{}, map[[3]int]bool{}
	for x, p := range v.working(hosts) {
		c := piece.Find(p.at)
		one, number := [2]int{x, c}, [3]int{x, c, p.Rail}
		if count[one]++; count[one] > bits.OnesCount64(v.rails) || p.Rail > 0 && seen[number] {
			put(broken, c, x, true)
		}
		if seen[number] = true; p.Plane > 0 {
			put(ports, p.at, p.Plane, ports[p.at][p.Plane]+1)
		}
	}
	var out []Fault
	plane := make([]int, len(v.switches)) // that of most of its ports, 0 for none or as many of another
	first := map[int]map[int]int{}        // piece, plane: a switch
	for _, s := range keys(ports) {
		if plane[s] = most(ports[s]); len(ports[s]) > 1 {
			out = append(out, Fault{Rule: Planes, Switches: v.names(s)})
			delete(broken, piece.Find(s))
		}
		if _, old := first[piece.Find(s)][plane[s]]; !old && plane[s] > 0 {
			put(first, piece.Find(s), plane[s], s)
		}
	}
	var across map[int][][2]string
	for _, c := range keys(first) {
		if len(first[c]) > 1 {
			if delete(broken, c); across == nil {
				across = v.across(plane, piece)
			}
			f := Fault{Rule: Planes, Cables: across[c]}
			if f.Cables == nil {
				f.Switches = v.names(slices.Sorted(maps.Values(first[c]))...)
			}
			out = append(out, f)
		}
	}
	for _, c := range keys(broken) { // the planes that are told do not show it
		for _, x := range keys(broken[c]) {
			out = append(out, Fault{Rule: Planes, Host: hosts[x].name})
		}
	}
	return out
}

// most is what has the largest count, or 0 if there are two.
func most(count map[int]int) int {
	best, n := 0, 0
	for k, m := range count {
		if m > n {
			best, n = k, m
		} else if m == n {
			best = 0
		}
	}
	return best
}

// across has for each piece the cables that join its planes. A switch without ports is of the plane that most of its cables from
// below come from. A piece that still holds two planes without these cables has none.
func (v *view) across(plane []int, piece union.Sets[int]) map[int][][2]string {
	level := func(s int) int { return v.switches[s].Level }
	links := slices.Clone(v.links)
	for i, l := range links { // the lower end first
		if level(l[0]) > level(l[1]) {
			links[i] = [2]int{l[1], l[0]}
		}
	}
	slices.SortFunc(links, func(a, b [2]int) int { return cmp.Or(level(a[1])-level(b[1]), a[1]-b[1], a[0]-b[0]) })
	votes := map[int]int{}
	for i, l := range links {
		if q := plane[l[0]]; q > 0 && level(l[0]) < level(l[1]) {
			votes[q]++
		}
		if i+1 == len(links) || links[i+1][1] != l[1] {
			if plane[l[1]] == 0 {
				plane[l[1]] = most(votes)
			}
			clear(votes)
		}
	}
	out := map[int][][2]string{}
	rest := union.New[int](len(plane))
	for _, l := range slices.Compact(links) {
		if a, b := plane[l[0]], plane[l[1]]; a > 0 && b > 0 && a != b {
			c := piece.Find(l[0])
			out[c] = append(out[c], [2]string{v.switches[l[0]].Name, v.switches[l[1]].Name})
		} else {
			rest.Join(l[0], l[1])
		}
	}
	of := map[int]int{}
	for s, q := range plane {
		if q > 0 {
			if old, seen := of[rest.Find(s)]; seen && old != q {
				delete(out, piece.Find(s))
			}
			of[rest.Find(s)] = q
		}
	}
	return out
}

// lacking has the ports of a host without a cable that works. Those at a dead switch are its fault, not the host's.
func (v *view) lacking(h *host) *Fault {
	f := Fault{Rule: NoCable, Host: h.name}
	cabled, told := map[Label]bool{}, true
	for _, p := range h.ports {
		cabled[p.Label], told = true, told && p.told()
		if p.down && !v.switches[p.at].Down {
			f.Labels = append(f.Labels, p.Label)
		}
	}
	if len(h.kind) <= len(h.ports) && len(f.Labels) == 0 {
		return nil
	}
	for _, l := range h.kind {
		if told && !cabled[l] {
			f.Labels = append(f.Labels, l)
		}
	}
	return &f
}

type number struct {
	group int
	Label
}

// spread looks for groups whose hosts are not on the same leaves, by labels, and else by the count of ports on each leaf; and
// for leaves that are to serve one group and do not.
func (v *view) spread(hosts []*host, home []int, groups []Group) []Fault {
	at, serves := map[number]map[int]bool{}, map[int]map[int]bool{} // the leaves of a number, the groups of a leaf
	for x, p := range v.working(hosts) {
		if put(serves, p.at, home[x], true); p.told() {
			put(at, number{home[x], p.Label}, p.at, true)
		}
	}
	alike, of := map[string][]*host{}, map[string]int{}
	for x, h := range hosts {
		if v.full(h) {
			key := fmt.Sprint(home[x], h.kind)
			alike[key], of[key] = append(alike[key], h), home[x]
		}
	}
	var out []Fault
	shown := map[int]bool{}
	byNumber := func(a, b number) int { return cmp.Or(a.group-b.group, order(a.Label, b.Label)) }
	for _, n := range slices.SortedFunc(maps.Keys(at), byNumber) {
		if g := groups[n.group]; len(at[n]) > 1 {
			shown[n.group] = true
			out = append(out, Fault{Rule: Leaves, Group: g.Name, Found: g.Found, Labels: []Label{n.Label},
				Switches: v.names(keys(at[n])...)})
		}
	}
	for _, key := range keys(alike) {
		if g := of[key]; !shown[g] && differ(alike[key]) {
			shown[g] = true
			out = append(out, Fault{Rule: Unlike, Group: groups[g].Name, Found: groups[g].Found})
		}
	}
	for _, s := range keys(serves) {
		if f := (Fault{Rule: Shared, Switches: v.names(s)}); v.intent.OwnLeaves && len(serves[s]) > 1 {
			for g := range serves[s] {
				if groups[g].Found && len(serves[s]) == 2 { // it may be the other group
					f.Found, f.Group = true, groups[g].Name
				}
			}
			out = append(out, f)
		}
	}
	return out
}

// differ says that no numbering puts each number of these hosts, which are meant to have the same, on one leaf.
func differ(hosts []*host) bool {
	known := map[int]map[Label]bool{}
	var first map[int]int
	for _, h := range hosts {
		count := map[int]int{}
		for _, p := range h.ports {
			if count[p.at]++; p.told() {
				put(known, p.at, p.Label, true)
			}
		}
		if first == nil {
			first = count
		} else if !maps.Equal(first, count) {
			return true
		}
	}
	for s, labels := range known {
		if len(labels) > first[s] {
			return true
		}
	}
	return false
}

// ofHost holds a host against the rails that the leaves serve: on has those of each leaf and plane, told those of each switch.
// What it has elsewhere of a leaf's labels goes to mixed.
func (v *view) ofHost(h *host, on map[leaf]uint64, told map[int]uint64, mixed map[int][]Label) []Fault {
	mine := v.masks([]*host{h})
	have, seen := map[int]uint64{}, map[int]uint64{} // in a plane, at a switch
	for l, rails := range mine {
		have[l.plane] |= rails
		seen[l.at] |= rails
	}
	split := map[int]bool{}
	for l, rails := range mine {
		if l.plane == 0 {
			continue
		}
		elsewhere := have[l.plane] &^ rails
		for more := on[l] & elsewhere; more != 0; more &= more - 1 {
			mixed[l.at] = append(mixed[l.at], Label{bits.TrailingZeros64(more) + 1, l.plane})
		}
		for _, set := range v.sets {
			if rails&set != 0 && elsewhere&set != 0 {
				split[l.at] = true
			}
		}
	}
	blank := map[int]int{}
	for _, p := range v.working([]*host{h}) {
		if p.Rail == 0 {
			blank[p.at]++
		}
	}
	var out []Fault
	for _, s := range keys(seen) {
		if bits.OnesCount64(seen[s])+blank[s] >= bits.OnesCount64(v.rails) && told[s] != v.rails {
			out = append(out, Fault{Rule: AllOnOne, Host: h.name, Switches: v.names(s)})
		}
	}
	if len(split) > 0 {
		out = append(out, Fault{Rule: NotAsked, Host: h.name, Switches: v.names(keys(split)...)})
	}
	return out
}
