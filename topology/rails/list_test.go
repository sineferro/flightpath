// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"testing"
)

// aligned is the definition for cables where every number and group is told, room among it.
func aligned(w wires, rails, group int, room map[string]int, sets [][]int, own bool) bool {
	type place struct{ group, rail, plane int }
	at, count, on := map[place]string{}, map[string]int{}, map[string]map[int]bool{}
	planes, groups := map[string]int{}, map[string]int{}
	set := func(rail int) int {
		return slices.IndexFunc(sets, func(s []int) bool { return slices.Contains(s, rail) })
	}
	for k, l := range w {
		p := place{(k.host - 1) / group, k.rail, k.plane}
		if old, seen := at[p]; seen && old != l || planes[l] > 0 && planes[l] != k.plane {
			return false
		}
		if g, seen := groups[l]; own && seen && g != p.group {
			return false
		}
		at[p], planes[l], groups[l] = l, k.plane, p.group
		put(on, l, k.rail, true)
		if count[l]++; count[l] > room[l] || len(on[l]) == rails {
			return false
		}
	}
	for k, l := range w {
		for i := range on[l] {
			if other, has := w[wire{k.host, i, k.plane}]; has && other != l || sets != nil && set(i) != set(k.rail) {
				return false
			}
		}
		for o, m := range w {
			if sets != nil && o.host == k.host && o.plane == k.plane && set(o.rail) == set(k.rail) && m != l {
				return false
			}
		}
	}
	return true
}

// fewest tries 0, 1, 2.. moves up to a number, and is -1 if none does.
func fewest(w wires, leaves []string, most int, right func(wires) bool) int {
	ports := w.ports()
	now := maps.Clone(w)
	var try func(from, left int) bool
	try = func(from, left int) bool {
		if left == 0 {
			return right(now)
		}
		for i := from; i < len(ports); i++ {
			k := ports[i]
			for _, l := range leaves {
				if l != w[k] {
					now[k] = l
					if try(i+1, left-1) {
						return true
					}
				}
			}
			now[k] = w[k]
		}
		return false
	}
	for n := range most + 1 {
		if try(0, n) {
			return n
		}
	}
	return -1
}

// Each list is right, and as short as the shortest of all.
func TestList(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(3, 4))
	tally := map[NoList]int{}
	for n := range 1500 {
		shape := [][5]int{{2, 2, 2, 1, 1}, {1, 3, 2, 1, 1}, {2, 3, 2, 1, 1}, {1, 2, 3, 1, 1}, {2, 2, 3, 1, 1}, {1, 2, 4, 2, 1},
			{3, 2, 2, 1, 1}, {2, 2, 4, 2, 1}, {1, 2, 2, 1, 2}, {2, 1, 3, 1, 1}}[r.IntN(10)]
		groups, hosts, rails := shape[0], shape[1], shape[2]
		right := base(groups, hosts, rails, shape[3])
		if shape[4] == 2 {
			for k, l := range maps.Clone(right) {
				right[wire{k.host, k.rail, 2}] = "p2" + l[2:]
			}
		}
		share, shared := r.IntN(3), rails/shape[3]
		for k, l := range right {
			var at int
			_, _ = fmt.Sscanf(l[3:], "%d", &at)
			if own := (at - 1) % shared; share == 1 || share == 2 && own == 0 { // the first group's leaves serve all, or one does
				right[k] = l[:3] + fmt.Sprint(own+1)
			}
		}
		room := map[string]int{}
		for _, l := range right {
			room[l]++
		}
		for _, l := range keys(room) {
			room[l] += []int{0, 0, 1, 9}[r.IntN(4)]
		}
		if r.IntN(3) == 0 {
			room["p1l9"] = 1 + r.IntN(hosts+1)
		}
		w := maps.Clone(right)
		for range 1 + r.IntN(2) {
			ports := w.ports()
			a, b := ports[r.IntN(len(ports))], ports[r.IntN(len(ports))]
			if r.IntN(3) == 0 {
				w[a] = keys(room)[r.IntN(len(room))]
			} else if a != b {
				w = w.crossed(a, b)
			}
		}
		full := map[string]int{}
		for _, l := range w {
			full[l]++
		}
		if slices.ContainsFunc(keys(full), func(l string) bool { return full[l] > room[l] }) {
			continue
		}
		s := w.site(hosts, 0)
		for _, l := range keys(room) {
			s.room(room[l], l)
		}
		var sets [][]int
		if r.IntN(2) == 0 {
			for i := range shared {
				var set []int
				for j := i; j < rails; j += shared {
					set = append(set, j+1)
				}
				sets = append(sets, set)
			}
		}
		own := share == 0 && r.IntN(3) == 0
		s.Intent = Intent{Sets: sets, OwnLeaves: own}
		a := ask(t, s, Cabled)
		most := 3
		if len(w) < 9 {
			most = 4
		}
		ok := func(x wires) bool { return aligned(x, rails, hosts, room, sets, own) }
		least := fewest(w, keys(room), most, ok)
		if least < 0 && a.List.None == "" && len(a.List.Moves) > most {
			continue
		}
		if a.List.None != "" && least == 1 && hosts > 1 || a.List.None == Alone && hosts > 1 {
			t.Fatalf("list %d: %s\none move is enough\n%v\n%+v", n, a.text(), w, s)
		}
		if tally[a.List.None]++; a.List.None != "" {
			continue
		}
		after := maps.Clone(w)
		for _, m := range a.List.Moves {
			var x int
			_, _ = fmt.Sscanf(m.Host, "h%d", &x)
			if k := (wire{x, m.Rail, m.Plane}); after[k] != m.From || m.From == m.To {
				t.Fatalf("list %d moves %+v, which is at %s", n, m, after[k])
			} else {
				after[k] = m.To
			}
		}
		if got := len(a.List.Moves); !ok(after) || got != least {
			t.Fatalf("list %d: %s\nleast %d, right after it: %v\n%v\n%+v", n, a.text(), least, ok(after), w, s)
		}
	}
	for k, least := range map[NoList]int{"": 1000, NotAligned: 40, NoRoom: 1, Alone: 40} {
		if tally[k] < least {
			t.Errorf("too little of %q: %v", k, tally)
		}
	}
}

// One cable at a wrong leaf has a list of one move, which makes the site right, if another host of its group has a port with that
// number. Here each cable of small sites goes to each other leaf, and to a new one, and the first host may be of a smaller kind.
// A number that no other host has gives no list, or an empty one where the fault is how leaves are joined.
func TestListOfOneCable(t *testing.T) {
	t.Parallel()
	none := map[NoList]int{}
	for _, shape := range [][5]int{{1, 2, 2, 1, 1}, {2, 2, 2, 1, 1}, {1, 3, 2, 1, 1}, {2, 2, 3, 1, 1}, {2, 2, 4, 2, 1},
		{1, 3, 4, 2, 1}, {1, 2, 2, 1, 2}, {2, 3, 3, 1, 1}, {2, 2, 2, 1, 2}, {1, 2, 4, 2, 2}, {1, 2, 3, 1, 2}} {
		groups, hosts, rails, onLeaf, planes := shape[0], shape[1], shape[2], shape[3], shape[4]
		for n := range 4 {
			smaller, spines := n%2 == 1, n/2
			right := base(groups, hosts, rails, onLeaf)
			if spines == 0 { // all groups are on the leaves of the first
				right = base(1, groups*hosts, rails, onLeaf)
			}
			for k, l := range maps.Clone(right) {
				if smaller && k.host == 1 && k.rail == rails {
					delete(right, k)
				} else if planes == 2 {
					right[wire{k.host, k.rail, 2}] = "p2" + l[2:]
				}
			}
			answer := func(w wires) Answer { return ask(t, w.site(hosts, spines), Cabled) }
			if a := answer(right); a.Word != Yes {
				t.Fatalf("%v: %s", shape, a.text())
			}
			for _, k := range right.ports() {
				alone := smaller && hosts == 2 && k.host == 2 && k.rail == rails
				onto := append(slices.Collect(maps.Values(right)), fmt.Sprintf("p%dl9", k.plane))
				for _, l := range slices.Compact(slices.Sorted(slices.Values(onto))) {
					wrong := right.but(wires{k: l})
					a := answer(wrong)
					switch {
					case a.Word != No:
					case alone && a.List.None != "":
						none[a.List.None]++
					case alone && len(a.List.Moves) == 0 && (a.Faults[0].Rule == Planes || a.Faults[0].Rule == NotJoined):
						none["joined wrongly"]++
					case a.List.None != "" || len(a.List.Moves) != 1:
						t.Errorf("%v, %d spines, %v to %s: %s", shape, spines, k, l, a.text())
					default:
						m := a.List.Moves[0]
						var x int
						_, _ = fmt.Sscanf(m.Host, "h%d", &x)
						if a := answer(wrong.but(wires{{x, m.Rail, m.Plane}: m.To})); a.Word != Yes {
							t.Errorf("%v, %d spines, %v to %s and %+v: %s", shape, spines, k, l, m, a.text())
						}
					}
				}
			}
		}
	}
	if none[NotAligned] == 0 || none["joined wrongly"] == 0 || len(none) != 2 {
		t.Errorf("where no other host has the number: %v", none)
	}
}
