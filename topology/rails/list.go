// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
)

// List is the cables to move so that each number of a group is, in each plane, on the leaf that has most of it already, or one of
// those that have as many. No list for these groups is shorter. Cables that are missing are among the faults.
type List struct {
	Moves []Move `json:"moves,omitempty"`
	None  NoList `json:"none,omitempty"` // why there is no list, where there is none
}

type Move struct {
	Host string `json:"host"`
	Label
	From string `json:"from"`
	To   string `json:"to"`
}

// NoList is a fixed word for why there is no list. docs/guides/fabric-report.md says what each means.
type NoList string

const (
	NoGroups   NoList = "groups-not-told"
	NotAligned NoList = "not-aligned"
	NoRoom     NoList = "no-room"
	Alone      NoList = "alone"
)

const maxTies = 32 // each takes as long as the answer itself

// measure works out the shares, the list and the hosts whose labels may be wrong. All that was meant is known.
func (v *view) measure(a *past, hosts []*host, broken int, was *past) error {
	if was != nil {
		a.List, a.Regrouped, a.Labels, a.home, a.target = was.List, was.Regrouped, was.Labels, was.home, was.target
	} else if err := v.list(a, hosts); err != nil {
		return err
	}
	if a.List.None == NoGroups {
		return nil
	}
	good, all := map[number]map[int]int{}, map[number]int{}
	for x, h := range hosts {
		for _, l := range h.kind {
			all[number{a.home[x], l}]++
		}
	}
	for x, p := range v.working(hosts) {
		n := number{a.home[x], p.Label}
		put(good, n, p.at, good[n][p.at]+1)
	}
	a.Pairs = &Share{}
	for n, count := range all {
		a.Pairs.Of += count * (count - 1) / 2
		for _, c := range good[n] {
			a.Pairs.Good += c * (c - 1) / 2
		}
	}
	if a.List.None != "" {
		return nil
	}
	wrong := map[string]bool{}
	for _, m := range a.List.Moves {
		wrong[m.Host] = true
	}
	a.Hosts = &Share{Of: len(hosts) + broken}
	for _, h := range hosts {
		if v.full(h) && !wrong[h.name] {
			a.Hosts.Good++
		}
	}
	return nil
}

// list sends every number to its fullest leaf, and is given if that leaves no port on a wrong one. Where several leaves are as
// full, and it does, each other one is tried, and kept if less is wrong then.
func (v *view) list(a *past, hosts []*host) error {
	a.List = &List{}
	groups := a.Groups
	if slices.ContainsFunc(a.Faults, func(f Fault) bool { return f.Found }) {
		ok, err := v.regroup(a, hosts)
		if err != nil || !ok {
			a.List.None = NoGroups
			return err
		}
		groups = slices.Concat(groups, a.Regrouped)
	}
	target, ties := fullest(hosts, a.home)
	best := v.toward(a, hosts, groups, target)
	if a.Regrouped != nil && len(best.moves) == 0 {
		a.List.None, a.Regrouped = NoGroups, nil
		return nil
	}
	for _, t := range ties {
		if best.wrong == 0 {
			break
		}
		was := target[t.number]
		target[t.number] = t.at
		if other := v.toward(a, hosts, groups, target); other.wrong < best.wrong {
			best = other
		} else {
			target[t.number] = was
		}
	}
	a.Labels = slices.Compact(slices.Sorted(slices.Values(append(a.Labels, best.labels...))))
	a.List.None = best.none
	if best.none == "" {
		a.List.Moves, a.target = best.moves, target
	}
	return nil
}

// trial is the moves to some leaves, and what is wrong after them.
type trial struct {
	moves  []Move
	labels []string // the hosts whose moves only change their ports among their leaves
	wrong  int      // faults and ports without room
	none   NoList   // why they are no list
}

func (v *view) toward(a *past, hosts []*host, groups []Group, target map[number]int) (t trial) {
	used, more := map[int]int{}, map[int]bool{} // the ports of a leaf after the moves, and where some come to
	for _, h := range v.hosts {
		if h.class != Railed || h.wrong != nil {
			for _, p := range h.ports {
				used[p.at]++
			}
		}
	}
	for x, h := range hosts {
		var from, onto []int
		for _, p := range h.ports {
			to := target[number{a.home[x], p.Label}]
			if used[to]++; to != p.at {
				more[to], from, onto = true, append(from, p.at), append(onto, to)
				t.moves = append(t.moves, Move{h.name, p.Label, v.switches[p.at].Name, v.switches[to].Name})
			}
		}
		slices.Sort(from)
		slices.Sort(onto)
		if from != nil && slices.Equal(from, onto) {
			t.labels = append(t.labels, h.name)
		}
	}
	for s := range more {
		if ports := v.switches[s].Ports; ports > 0 && used[s] > ports {
			t.wrong += used[s] - ports
			t.none = NoRoom
		}
	}
	after := moved(hosts, a.home, target)
	for _, f := range v.faults(after, a.home, groups) {
		if !f.misplaced() || f.Rule == Planes && len(f.Switches) != 1 {
			continue
		}
		if t.wrong++; t.none != Alone {
			t.none = NotAligned
		}
		if v.alone(f, after, a.home) {
			t.none = Alone
		}
	}
	return t
}

// alone says whether a fault is one of a host without another in its group, or of a leaf that has such a host.
func (v *view) alone(f Fault, hosts []*host, home []int) bool {
	size := map[int]int{}
	for _, g := range home {
		size[g]++
	}
	for x, h := range hosts {
		if size[home[x]] == 1 && (f.Host == h.name || slices.ContainsFunc(h.ports, func(p port) bool {
			return slices.Contains(f.Switches, v.switches[p.at].Name)
		})) {
			return true
		}
	}
	return false
}

// tie is a number and another leaf that has as many of it.
type tie struct {
	number
	at int
}

// fullest has the leaf with most of each number. Of several it is the one with most of that number of all groups, and then that
// of the first host. The others are ties.
func fullest(hosts []*host, home []int) (out map[number]int, ties []tie) {
	in, all := map[number]map[int]int{}, map[port]int{}
	each := func(do func(number, port)) {
		for x, h := range hosts {
			for _, p := range h.ports {
				do(number{home[x], p.Label}, port{Label: p.Label, at: p.at})
			}
		}
	}
	each(func(n number, p port) {
		put(in, n, p.at, in[n][p.at]+1)
		all[p]++
	})
	out = map[number]int{}
	each(func(n number, p port) {
		if at, seen := out[n]; !seen || cmp.Or(in[n][p.at]-in[n][at], all[p]-all[port{Label: p.Label, at: at}]) > 0 {
			out[n] = p.at
		}
	})
	each(func(n number, p port) {
		t := tie{n, p.at}
		if len(ties) < maxTies && p.at != out[n] && in[n][p.at] == in[n][out[n]] && !slices.Contains(ties, t) {
			ties = append(ties, t)
		}
	})
	return out, ties
}

func moved(hosts []*host, home []int, target map[number]int) []*host {
	out := make([]*host, len(hosts))
	for x, h := range hosts {
		to := *h
		to.ports = slices.Clone(h.ports)
		for i, p := range to.ports {
			to.ports[i].at = target[number{home[x], p.Label}]
		}
		out[x] = &to
	}
	return out
}

// regroup parts the groups that were found and are at fault, as one wrong cable may have joined two. Hosts with the same leaf for
// each number, two or more, are a group. A host by itself goes to the group with which more than half of its ports agree, and
// so do more to one of twice their number, and those of a smaller kind if all agree. Where a host is left, or two groups are as
// good, only the site can tell.
func (v *view) regroup(a *past, hosts []*host) (bool, error) {
	part := map[string]bool{}
	for _, f := range a.Faults {
		part[f.Group] = part[f.Group] || f.Found
	}
	alike := map[string][]int{}
	for x, h := range hosts {
		if g := a.Groups[a.home[x]]; g.Found && part[g.Name] {
			at := make([]int, 0, 3*len(h.ports))
			for _, p := range h.ports {
				at = append(at, p.Rail, p.Plane, p.at)
			}
			key := fmt.Sprint(at)
			alike[key] = append(alike[key], x)
		}
	}
	single := func(xs []int) int { return max(2-len(xs), 0) }
	alikes := slices.SortedFunc(maps.Values(alike), func(a, b []int) int {
		return cmp.Or(single(a)-single(b), len(hosts[b[0]].ports)-len(hosts[a[0]].ports), len(b)-len(a), a[0]-b[0])
	})
	serves, size := map[port][]int{}, map[int]int{} // a label at a leaf: the groups that have it there
	a.home = slices.Clone(a.home)
	for _, xs := range alikes {
		ports := hosts[xs[0]].ports
		agree := map[int]int{}
		for _, p := range ports {
			if err := v.spend(8 * len(serves[p])); err != nil {
				return false, err
			}
			for _, g := range serves[p] {
				agree[g]++
			}
		}
		g := most(agree)
		switch n := agree[g]; {
		case n == len(ports) || 2*n > len(ports) && 2*len(xs) <= size[g]:
		case len(xs) == 1:
			return false, nil
		default:
			g = len(a.Groups) + len(size)
			for _, p := range ports {
				serves[p] = append(serves[p], g)
			}
		}
		size[g] += len(xs)
		for _, x := range xs {
			a.home[x] = g
		}
	}
	a.Regrouped = make([]Group, len(size))
	for x := len(hosts) - 1; x >= 0; x-- {
		if g := a.home[x]; g >= len(a.Groups) {
			a.Regrouped[g-len(a.Groups)] = Group{hosts[x].name, true, size[g]}
		}
	}
	return true, nil
}
