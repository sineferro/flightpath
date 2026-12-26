// SPDX-License-Identifier: Apache-2.0

package topology

import (
	"encoding/binary"
	"maps"
	"slices"

	"github.com/sineferro/flightpath/internal/union"
)

// FatTree is how far the cables are those of a fat-tree, a PGFT of Zahavi, with those that are down as well. Index i of the
// slices is for the switches of level i+1.
type FatTree struct {
	// Proved says that the cables, also those that are down, are those of a PGFT, perhaps with fewer leaves or pods than it has
	// room for: nothing is in Misfits, Pieces is 1 and there are 3 tiers at most, as the test proves nothing about the shape of
	// more. It says nothing of terminals but that they are on leaves: their number and their rates may differ.
	Proved   bool
	Pieces   int // in how many the fabric falls
	Children []int
	Parents  []int // how many switches above each is cabled to
	Trunk    []int // by how many cables each
	Misfits  []Misfit
}

// Misfit is a switch, or the cables between two, that differ from what most have. They are not the least that would have to
// change.
type Misfit struct {
	Switch string `json:"switch,omitempty"`
	To     string `json:"to,omitempty"` // empty where it is about the switch, and a terminal's name for AboveLeaves
	Why    Why    `json:"why"`
	Have   int    `json:"have,omitzero"` // how many of what Why speaks of there are; for AboveLeaves the level
	Want   int    `json:"want,omitzero"` // how many most have
}

// Why is a fixed word for what does not fit. docs/guides/fabric-report.md says what each means.
type Why string

const (
	AboveLeaves  Why = "above-leaves"
	SkipsLevel   Why = "skips-level"
	OtherRate    Why = "other-rate"
	OtherCables  Why = "other-cables"
	OtherParents Why = "other-parents"
	OtherTrunk   Why = "other-trunk"
	NoChild      Why = "no-child"
	Mixed        Why = "mixed"
	Crossed      Why = "crossed"
)

// joint is the cables between a switch and one above it.
type joint struct {
	to int32
	n  int
}

// FatTree needs the level of every switch.
func (f *Fabric) FatTree() (FatTree, error) {
	if err := f.levelled(); err != nil {
		return FatTree{}, err
	}
	tiers, err := f.Tiers()
	if err != nil {
		return FatTree{}, err
	}
	t := FatTree{}
	for _, x := range f.terminals {
		if f.level[x.at] != 1 {
			t.Misfits = append(t.Misfits, Misfit{f.names[x.at], x.name, AboveLeaves, f.level[x.at], 1})
		}
	}
	up, down := make([][]joint, len(f.names)), make([][]int32, len(f.names))
	rates := make([]map[int64]int, tiers+1) // how many cables have each rate, by the level below them
	for i := range rates {
		rates[i] = map[int64]int{}
	}
	pieces := union.New[int32](len(f.names))
	fits := func(l link) bool { return f.level[l.b] == f.level[l.a]+1 }
	for _, l := range f.links { // those between the same two switches follow each other
		pieces.Join(l.a, l.b)
		if !fits(l) {
			continue
		}
		rates[f.level[l.a]][l.rate]++
		if last := len(up[l.a]) - 1; last >= 0 && up[l.a][last].to == l.b {
			up[l.a][last].n++
		} else {
			up[l.a] = append(up[l.a], joint{l.b, 1})
			down[l.b] = append(down[l.b], l.a)
		}
	}
	for _, l := range f.links {
		why := SkipsLevel
		if fits(l) {
			if why = OtherRate; l.rate == most(rates[f.level[l.a]]) {
				continue
			}
		}
		n := len(t.Misfits)
		if n == 0 || t.Misfits[n-1] != (Misfit{f.names[l.a], f.names[l.b], why, t.Misfits[n-1].Have, 0}) {
			t.misfit(f, l.a, l.b, why, 0, 0)
			n++
		}
		t.Misfits[n-1].Have++
	}
	byLevel := make([][]int32, tiers+1)
	for s, l := range f.level {
		byLevel[l] = append(byLevel[l], int32(s)) // #nosec G115 -- MaxSwitches
		if int32(s) == pieces.Find(int32(s)) {    // #nosec G115 -- MaxSwitches
			t.Pieces++
		}
	}
	terminals := map[int]int{}
	perLeaf := make([]int, len(f.names))
	for _, x := range f.terminals {
		perLeaf[x.at]++
	}
	for _, s := range byLevel[1] {
		terminals[perLeaf[s]]++
	}
	t.Children = []int{most(terminals)}
	for level := 1; level < tiers; level++ {
		children, parents, trunk := t.blocks(f, byLevel[level], byLevel[level+1], up, down)
		t.Children, t.Parents, t.Trunk = append(t.Children, children), append(t.Parents, parents), append(t.Trunk, trunk)
	}
	if len(t.Misfits) == 0 {
		t.crossed(f, byLevel, down)
	}
	t.Proved = len(t.Misfits) == 0 && t.Pieces == 1 && tiers <= 3
	return t, nil
}

func (t *FatTree) misfit(f *Fabric, s, to int32, why Why, have, want int) {
	m := Misfit{f.names[s], "", why, have, want}
	if to >= 0 {
		m.To = f.names[to]
	}
	t.Misfits = append(t.Misfits, m)
}

// blocks looks at the cables between two levels. In a PGFT they form blocks: some switches below, each joined to the same
// switches above by the same number of cables. What the block of a switch is joined to is what most of the switches that it
// shares one above with are joined to.
func (t *FatTree) blocks(f *Fabric, lower, upper []int32, up [][]joint, down [][]int32) (children, parents, trunk int) {
	kind, kinds := map[int32]int{}, [][]joint{} // what each switch is joined to, by number
	numbers := map[string]int{}
	for _, s := range lower {
		var key []byte
		for _, j := range up[s] {
			key = binary.AppendUvarint(binary.AppendUvarint(key, uint64(j.to)), uint64(j.n)) // #nosec G115 -- an index, a count
		}
		n, known := numbers[string(key)]
		if !known {
			n = len(kinds)
			numbers[string(key)], kinds = n, append(kinds, up[s])
		}
		kind[s] = n
	}
	below := map[int32][]joint{} // of each switch above, how many of each kind it is joined to
	for _, z := range upper {
		times := map[int]int{}
		for _, s := range down[z] {
			times[kind[s]]++
		}
		for k, n := range times {
			below[z] = append(below[z], joint{int32(k), n}) // #nosec G115 -- MaxSwitches
		}
	}
	mostly := make([]int, len(kinds)) // what most of those are that share one above with a switch of each kind
	votes := make([]int, len(kinds))
	for k, above := range kinds {
		clear(votes)
		for _, j := range above {
			for _, b := range below[j.to] {
				votes[b.to] += b.n
			}
		}
		if mostly[k] = k; slices.Max(votes) > votes[k] {
			mostly[k] = slices.Index(votes, slices.Max(votes))
		}
	}
	block, parentsOf, trunkOf, childrenOf := map[int32]int{}, map[int]int{}, map[int]int{}, map[int]int{}
	for _, s := range lower {
		best := mostly[kind[s]]
		block[s] = best
		parentsOf[len(kinds[best])]++
		for _, j := range kinds[best] {
			trunkOf[j.n]++
		}
	}
	for _, z := range upper {
		childrenOf[len(down[z])]++
	}
	children, parents, trunk = most(childrenOf), most(parentsOf), most(trunkOf)
	before := len(t.Misfits)
	for _, s := range lower {
		have, want := map[int32]int{}, map[int32]int{}
		for _, j := range up[s] {
			have[j.to] = j.n
		}
		for _, j := range kinds[block[s]] {
			want[j.to] = j.n
			if _, joined := have[j.to]; !joined {
				have[j.to] = 0
			}
		}
		for _, to := range slices.Sorted(maps.Keys(have)) {
			if have[to] != want[to] {
				t.misfit(f, s, to, OtherCables, have[to], want[to])
			} else if want[to] != trunk {
				t.misfit(f, s, to, OtherTrunk, want[to], trunk)
			}
		}
		if len(want) != parents || parents == 0 {
			t.misfit(f, s, -1, OtherParents, len(want), parents)
		}
	}
	for _, z := range upper {
		if len(down[z]) == 0 {
			t.misfit(f, z, -1, NoChild, 0, children)
		}
	}
	if len(t.Misfits) > before {
		return children, parents, trunk
	}
	for _, z := range upper {
		if slices.ContainsFunc(down[z], func(s int32) bool { return kind[s] != kind[down[z][0]] }) {
			t.misfit(f, z, -1, Mixed, len(down[z]), children)
		}
	}
	return children, parents, trunk
}

// crossed looks whether each switch is joined to one switch in each part below it, where a part is what hangs together by
// lower levels. No count at a single switch shows it.
func (t *FatTree) crossed(f *Fabric, byLevel, down [][]int32) {
	set := union.New[int32](len(f.names))
	for level := 2; level < len(byLevel); level++ {
		before := slices.Clone(set)
		for _, z := range byLevel[level] {
			for _, s := range down[z] {
				set.Join(z, s)
			}
		}
		parts, own := map[int32]map[int32]bool{}, map[int32]map[int32]bool{} // of each part of this level, and of each switch
		for _, z := range byLevel[level] {
			root := set.Find(z)
			if own[z] = map[int32]bool{}; parts[root] == nil {
				parts[root] = map[int32]bool{}
			}
			for _, s := range down[z] {
				own[z][before.Find(s)], parts[root][before.Find(s)] = true, true
			}
		}
		for _, z := range byLevel[level] {
			want := len(parts[set.Find(z)])
			if have := len(own[z]); have != want {
				t.misfit(f, z, -1, Crossed, have, want)
			} else if len(down[z]) != want {
				t.misfit(f, z, -1, Crossed, len(down[z]), want)
			}
		}
	}
}

// most is the value that is there most often, the largest of several. 0 is one only if there is no other.
func most[T int | int64](times map[T]int) (value T) {
	for v, n := range times {
		if v > 0 && (value == 0 || n > times[value] || n == times[value] && v > value) {
			value = v
		}
	}
	return value
}
