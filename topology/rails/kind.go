// SPDX-License-Identifier: Apache-2.0

package rails

import (
	"cmp"
	"encoding/binary"
	"maps"
	"slices"
)

// ways has for each switch those that are reached from it by going up only. Two have a way up and then down if these meet.
type ways struct {
	v     *view
	class []int // of each switch: those of one class reach the same
	reach [][]uint64
}

func (v *view) ways() (*ways, error) {
	above := make([]map[int]bool, len(v.switches))
	bit := map[int]int{}
	for _, l := range v.links {
		low, high := l[0], l[1]
		if v.switches[low].Level > v.switches[high].Level {
			low, high = high, low
		}
		if v.switches[low].Level < v.switches[high].Level {
			if above[low] == nil {
				above[low] = map[int]bool{}
			}
			above[low][high] = true
			if _, seen := bit[high]; !seen {
				bit[high] = len(bit)
			}
		}
	}
	w := &ways{v: v, class: make([]int, len(v.switches))}
	words := (len(bit) + 63) / 64
	downward := make([]int, len(v.switches))
	pairs := len(downward)
	for s := range downward {
		downward[s] = s
		pairs += len(above[s])
	}
	if err := v.spend(128 * words * pairs); err != nil { // so much for the memory, too
		return nil, err
	}
	slices.SortStableFunc(downward, func(a, b int) int { return v.switches[b].Level - v.switches[a].Level })
	classes := map[string]int{}
	for _, s := range downward {
		set := make([]uint64, words)
		if n, below := bit[s]; below {
			set[n/64] |= 1 << (n % 64)
		}
		for t := range above[s] {
			for i, more := range w.reach[w.class[t]] {
				set[i] |= more
			}
		}
		raw := make([]byte, 0, 8*words)
		for _, x := range set {
			raw = binary.LittleEndian.AppendUint64(raw, x)
		}
		c, seen := classes[string(raw)]
		if !seen {
			c = len(w.reach)
			classes[string(raw)] = c
			w.reach = append(w.reach, set)
		}
		w.class[s] = c
	}
	return w, nil
}

func (w *ways) meet(c, d int) bool {
	w.v.work += int64(len(w.reach[c]))
	for i, x := range w.reach[c] {
		if x&w.reach[d][i] != 0 {
			return true
		}
	}
	return false
}

type leaf struct{ at, plane int }

// masks has the told rails of each leaf in each plane, of the ports that work.
func (v *view) masks(hosts []*host) map[leaf]uint64 {
	on := map[leaf]uint64{}
	for _, p := range v.working(hosts) {
		on[leaf{p.at, p.Plane}] |= bit(p.Rail)
	}
	return on
}

func inOrder[V any](on map[leaf]V) []leaf {
	return slices.SortedFunc(maps.Keys(on), func(a, b leaf) int { return cmp.Or(a.plane-b.plane, a.at-b.at) })
}

// scan is what all pairs of leaves of a plane say of the kind.
type scan struct {
	apart, sharing, across bool  // two have no way; two that share a rail have none; two that share none have one
	lonely, pair           []int // the leaves that have no way to the most others; the first two across
}

func (v *view) scan(hosts []*host, up *ways) (scan, error) {
	type like struct {
		plane, class int
		rails        uint64
	}
	on := v.masks(hosts)
	alike := map[like][]int{}
	for _, l := range inOrder(on) {
		if l.plane > 0 {
			k := like{l.plane, up.class[l.at], on[l]}
			alike[k] = append(alike[k], l.at)
		}
	}
	kinds := slices.SortedFunc(maps.Keys(alike), func(a, b like) int { return cmp.Or(a.plane-b.plane, alike[a][0]-alike[b][0]) })
	var r scan
	without := make([]int, len(kinds))
	for i, a := range kinds {
		if err := v.spend(8 * len(kinds)); err != nil {
			return r, err
		}
		for j, b := range kinds[:i+1] {
			if a.plane != b.plane || i == j && len(alike[a]) < 2 {
				continue
			}
			switch way, share := up.meet(a.class, b.class), a.rails&b.rails != 0; {
			case !way:
				r.apart, r.sharing = true, r.sharing || share
				if without[i] += len(alike[b]); i == j {
					without[i]--
				} else {
					without[j] += len(alike[a])
				}
			case !share && !r.across:
				r.across, r.pair = true, []int{alike[b][0], alike[a][0]}
			}
		}
	}
	worst := slices.Max(append(without, 1))
	for i, k := range kinds {
		if without[i] == worst {
			r.lonely = append(r.lonely, alike[k]...)
		}
	}
	slices.Sort(r.lonely)
	r.lonely = slices.Compact(r.lonely)
	return r, nil
}

// kind is how the leaves are joined, or else the leaves that show that it is neither way, or not the one asked for. If some hosts
// or numbers are not known it has such leaves only where nothing told later can mend it.
func (v *view) kind(hosts []*host, up *ways, exact bool) (Kind, []int, error) {
	r, err := v.scan(hosts, up)
	want := v.intent.Kind
	switch {
	case err != nil:
		return "", nil, err
	case !r.apart && want != Only:
		return Optimized, nil, nil
	case !r.sharing && !r.across && want != Optimized:
		return Only, nil, nil
	case !exact && (!r.apart || !r.sharing && want != Optimized):
		return "", nil, nil
	case !r.apart || want == Only && !r.sharing:
		return "", r.pair, nil
	}
	return "", r.lonely, nil
}
