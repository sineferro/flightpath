// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"cmp"
	"encoding/binary"
	"maps"
	"slices"
)

// Repair is cables by their two switches: those to take away and those to put in, after which a fabric has its shape. It is one
// that does, and there may be a smaller one.
type Repair struct{ Out, In [][2]string }

// Changes is how many cables that is. One that is taken away and put in elsewhere, by one end or both, is one.
func (r Repair) Changes() int { return max(len(r.Out), len(r.In)) }

// Repair is what to change so that each piece is Proved, as small as it finds one, and there are so many pieces at most. As
// many cables as spare are to go anyhow, and so may be put in. There is none if the switches are not as many as such a tree
// has, if one has no right cable left to say where it belongs, for more than 3 tiers, or if the shape needs more than MaxLinks
// cables.
func (f *Fabric) Repair(spare, pieces int) (best Repair, ok bool) {
	tiers, err := f.Tiers()
	if err != nil || tiers > 3 {
		return best, false
	}
	rates, cables := make([]map[int64]int, tiers+1), [2]map[[2]int]int{{}, {}} // by the level below
	for i := range rates {
		rates[i] = map[int64]int{}
	}
	fits := func(l link) bool { return f.level[l.b] == f.level[l.a]+1 }
	for _, l := range f.links {
		if fits(l) {
			rates[f.level[l.a]][l.rate]++
		}
	}
	var wrong [][2]string
	in, sizes := make([]int, len(f.level)), make([]int, tiers+1) // the place of a switch in its level
	for s, l := range f.level {
		in[s] = sizes[l]
		sizes[l]++
	}
	for _, l := range f.links {
		if level := f.level[l.a]; fits(l) && l.rate == most(rates[level]) {
			cables[level-1][[2]int{in[l.a], in[l.b]}]++
		} else {
			wrong = append(wrong, [2]string{f.names[l.a], f.names[l.b]})
		}
	}
	names := make([][]string, tiers+1)
	for s, l := range f.level {
		names[l] = append(names[l], f.names[s])
	}
	try := func(trees ...[][]int) {
		pairs := 0
		for _, above := range trees {
			for _, all := range above {
				pairs += len(all)
			}
		}
		if pairs > MaxLinks { // each needs a cable
			return
		}
		r := Repair{Out: slices.Clone(wrong)}
		for i, above := range trees {
			have, pairs := map[[2]string]int{}, [][2]string{}
			for p, n := range cables[i] {
				have[[2]string{names[i+1][p[0]], names[i+2][p[1]]}] = n
			}
			for s, all := range above {
				for _, to := range all {
					pairs = append(pairs, [2]string{names[i+1][s], names[i+2][to]})
				}
			}
			r.Alike(have, pairs)
		}
		n, least := max(len(r.Out)+spare, len(r.In)), max(len(best.Out)+spare, len(best.In))
		if !ok || n < least || n == least && len(r.In)-len(r.Out) > len(best.In)-len(best.Out) {
			best, ok = r, true
		}
	}
	if tiers == 1 {
		return Repair{Out: wrong}, sizes[1] <= pieces
	}
	up := joints(cables[0], sizes[1])
	for n := range pieces {
		part := n + 1
		if tiers == 2 {
			if b, whole := blocks(up, sizes[2], max(1, sizes[2]/part), nil); whole && len(b.sets) <= part {
				try(b.above())
			}
			continue
		}
		parents := map[int]bool{}
		for _, above := range up {
			parents[len(above)] = true
		}
		for _, w := range slices.Sorted(maps.Keys(parents)) {
			if w == 0 || sizes[3]%(w*part) != 0 {
				continue
			}
			tops, whole := blocks(joints(cables[1], sizes[2]), sizes[3], sizes[3]/(w*part), nil)
			pods, whole2 := blocks(up, sizes[2], w, tops.of)
			if whole && whole2 {
				if middle, joined := pods.match(tops, cables[1], w); joined {
					try(pods.above(), middle)
				}
			}
		}
	}
	return best, ok
}

// Alike adds what to change so that each of these pairs has as many cables, and no other has one: the number of which the least
// has to change.
func (r *Repair) Alike(cables map[[2]string]int, pairs [][2]string) {
	want, times := map[[2]string]int{}, map[int]int{}
	for _, p := range pairs {
		times[cables[p]]++
	}
	trunk, size := 1, -1
	for _, t := range slices.Backward(slices.Sorted(maps.Keys(times))) {
		out, in := 0, 0
		for n, count := range times {
			out, in = out+count*max(0, n-t), in+count*max(0, t-n)
		}
		if n := max(out, in); t > 0 && (size < 0 || n < size) {
			trunk, size = t, n
		}
	}
	for p := range cables {
		want[p] = 0
	}
	for _, p := range pairs {
		want[p] = trunk
	}
	for _, p := range slices.SortedFunc(maps.Keys(want), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) }) {
		r.Out = append(r.Out, slices.Repeat([][2]string{p}, max(0, cables[p]-want[p]))...)
		r.In = append(r.In, slices.Repeat([][2]string{p}, max(0, want[p]-cables[p]))...)
	}
}

// joints has the cables of each switch of a level up.
func joints(cables map[[2]int]int, lower int) [][]joint {
	up := make([][]joint, lower)
	for p, n := range cables {
		up[p[0]] = append(up[p[0]], joint{int32(p[1]), n}) // #nosec G115 -- MaxSwitches
	}
	for _, all := range up {
		slices.SortFunc(all, func(a, b joint) int { return int(a.to - b.to) })
	}
	return up
}

// block is the switches of a level in sets of one size, and for each switch below them the set that it belongs to.
type block struct {
	sets [][]int
	of   []int
}

func (b block) above() [][]int {
	all := make([][]int, len(b.of))
	for s, set := range b.of {
		all[s] = b.sets[set]
	}
	return all
}

// blocks finds sets of w switches from what those below are joined to: first from what most of them have, then by name.
// A switch with most of its cables in a set that is there belongs to that. Those
// of a set are to be unlike in apart, if it is there.
func blocks(up [][]joint, uppers, w int, apart []int) (b block, ok bool) {
	kinds, times, order := make([]string, len(up)), map[string]int{}, make([]int, len(up))
	for s, all := range up {
		var key []byte
		for _, j := range all {
			key = binary.AppendUvarint(key, uint64(j.to)) // #nosec G115 -- an index
		}
		kinds[s], order[s] = string(key), s
		times[kinds[s]]++
	}
	off := func(s int) (n int) {
		seen := map[int]bool{}
		for _, j := range up[s] {
			if apart != nil && seen[apart[j.to]] {
				n++
			} else if apart != nil {
				seen[apart[j.to]] = true
			}
		}
		return n + max(len(up[s])-w, w-len(up[s]))
	}
	slices.SortStableFunc(order, func(x, y int) int { return cmp.Or(times[kinds[y]]-times[kinds[x]], off(x)-off(y)) })
	b.of = make([]int, len(up))
	set := slices.Repeat([]int{-1}, uppers)
	own := func(u int) {
		n := len(b.sets) - 1
		b.sets[n], set[u] = append(b.sets[n], u), n
	}
	belongs := func(s int) (best, n, free int) {
		votes := map[int]int{}
		for _, j := range up[s] {
			if of := set[j.to]; of < 0 {
				free += j.n
			} else if votes[of] += j.n; votes[of] > n || votes[of] == n && of < best {
				best, n = of, votes[of]
			}
		}
		return best, n, free
	}
	for _, s := range order {
		if _, n, free := belongs(s); free > n && len(b.sets) < uppers/w {
			b.sets = append(b.sets, nil)
			for _, j := range up[s] {
				if set[j.to] < 0 && len(b.sets[len(b.sets)-1]) < w {
					own(int(j.to))
				}
			}
		}
	}
	short := make([]map[int]int, uppers) // of those in no set, the sets of the switches below them
	for s, all := range up {
		b.of[s], _, _ = belongs(s)
		for _, j := range all {
			if set[j.to] < 0 {
				if short[j.to] == nil {
					short[j.to] = map[int]int{}
				}
				short[j.to][b.of[s]] += j.n
			}
		}
	}
	for u, of := range set {
		if of >= 0 {
			continue
		}
		best := -1
		for n, all := range b.sets {
			if len(all) < w && (best < 0 || short[u][n] > short[u][best]) {
				best = n
			}
		}
		if best < 0 {
			b.sets = append(b.sets, nil)
			best = len(b.sets) - 1
		}
		b.sets[best], set[u] = append(b.sets[best], u), best
	}
	used := make([]bool, len(b.sets))
	for s := range up {
		b.of[s], _, _ = belongs(s)
		used[b.of[s]] = true
	}
	return b, uppers%w == 0 && !slices.Contains(used, false)
}

// match gives each middle switch of a pod another set of cores, all pods of a piece the same sets.
func (b block) match(tops block, cables map[[2]int]int, w int) (above [][]int, ok bool) {
	of, shares := map[int]int{}, map[[2]int]int{} // the set of a core, and the cables of a middle switch to a set
	for n, cores := range tops.sets {
		for _, c := range cores {
			of[c] = n
		}
	}
	for p, n := range cables {
		shares[[2]int{p[0], of[p[1]]}] += n
	}
	perPod := map[[2]int]int{}
	for pod, middles := range b.sets {
		for _, m := range middles {
			for top := range tops.sets {
				if n := shares[[2]int{m, top}]; n > 0 {
					perPod[[2]int{pod, top}] += n
				}
			}
		}
	}
	pieces, whole := blocks(joints(perPod, len(b.sets)), len(tops.sets), w, nil)
	if !whole {
		return nil, false
	}
	above = make([][]int, len(tops.of))
	for pod, middles := range b.sets {
		var pairs [][2]int
		for _, m := range middles {
			for _, top := range pieces.sets[pieces.of[pod]] {
				pairs = append(pairs, [2]int{m, top})
			}
		}
		slices.SortStableFunc(pairs, func(x, y [2]int) int { return shares[y] - shares[x] })
		taken := map[int]bool{}
		for _, p := range pairs {
			if above[p[0]] == nil && !taken[p[1]] {
				above[p[0]], taken[p[1]] = tops.sets[p[1]], true
			}
		}
	}
	return above, true
}
