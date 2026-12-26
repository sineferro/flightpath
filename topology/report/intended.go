// SPDX-License-Identifier: Apache-2.0

package report

import (
	"cmp"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/sineferro/flightpath/internal/union"
	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
	"github.com/sineferro/flightpath/topology/words"
)

// intended holds the network against what is wanted. open is why its shape cannot be told.
func (n *net) intended(shaped bool, open Without) {
	want := func(i Intended, is, not bool, open Without) {
		i.Is = rails.Open
		if n.None == "" && not {
			i.Is = rails.No
		} else if n.None == "" && is {
			i.Is = rails.Yes
		}
		if i.Is == rails.Yes && n.apart != "" { // each figure is of one piece, and the worst of them may be as wanted
			i = Intended{What: i.What, Want: i.Want, Is: rails.No, Tolerance: i.Tolerance, Uncovered: n.apart}
			if pieces, tooMany := n.pieces(); tooMany {
				i.Pieces = pieces
			}
			n.Intended = append(n.Intended, i)
			return
		}
		switch i.Is {
		case rails.Open:
			i.Without, i.Found, i.Off, i.Unit, i.Cause = cmp.Or(n.Without, open), "", "", "", nil
			if i.None == Bounds {
				n.tolerate(&i)
			} else {
				i.Between = nil
			}
		case rails.Yes:
			i.Passes, i.Cause = true, nil
			if i.What == OfShape || i.What == OfRails {
				i.Off, i.Unit = "0", Cables
			}
		default:
			n.tolerate(&i)
		}
		n.Intended = append(n.Intended, i)
	}
	n.apart = n.uncovered()
	if n.idle != "" && shaped {
		shaped, open = false, Without{None: NoCable, Needs: n.idle}
	}
	if s := n.told.Want.Shape; s == RailOnly {
		want(n.offRails(OfShape, s), n.Rails.Kind == rails.Only, n.Rails.Word == rails.No, n.Rails.Without)
	} else if s != "" {
		pieces, tooMany := n.pieces()
		i := n.offShape(s, len(n.Misfits) > 0 || tooMany)
		if tooMany {
			i.Pieces = pieces
		}
		want(i, shaped, len(n.Misfits) > 0 || tooMany, open)
	}
	if most := n.told.Want.Blocking; most != nil {
		i, is, not := n.offBlocking(most)
		want(i, is, not, cmp.Or(notTold(n.NoFull), open))
	}
	if least := n.told.Want.Throughput; least != nil {
		i, is, not, unsure := n.offThroughput(least)
		want(i, is, not, cmp.Or(unsure, notTold(n.NoFull), open))
	}
	if n.told.Want.Rails > 0 {
		yes, right := n.Rails.Word == rails.Yes, n.Rails.Count == n.told.Want.Rails
		i := n.offRails(OfRails, strconv.Itoa(n.told.Want.Rails))
		if yes && !right {
			i.Found = strconv.Itoa(n.Rails.Count)
		}
		want(i, yes && right, n.Rails.Word == rails.No || yes && !right, n.Rails.Without)
	}
}

// planes counts those that adapters are in, with rails or without.
func (n *net) planes() int {
	in := map[int]bool{}
	for _, h := range n.told.Hosts {
		for _, p := range h.Ports {
			in[p.Plane] = true
		}
	}
	return len(in)
}

// room is how many pieces the network may be in: one for each plane. One that is not meant to be a tree or a dragonfly may have
// one for each rail as well, and one for the adapters of a plane that are in none.
func (n *net) room() (pieces int) {
	if s := n.told.Want.Shape; s != "" && s != RailOnly {
		return max(1, n.planes())
	}
	const inRail, inNone = 1, 2
	planes := map[int]int{}
	for _, h := range n.told.Hosts {
		for _, p := range h.Ports {
			if p.Rail == NoRail {
				planes[p.Plane] |= inNone
			} else {
				planes[p.Plane] |= inRail
			}
		}
	}
	for _, has := range planes {
		if has&inRail != 0 {
			pieces += max(1, n.Rails.Count)
		}
		if has&inNone != 0 {
			pieces++
		}
	}
	return max(1, pieces)
}

// pieces is in how many the network is, and whether these are more than it has room for. Leaves without hosts are pieces of a
// tree or a dragonfly alone.
func (n *net) pieces() (all int, tooMany bool) {
	all = n.Attached.Pieces
	if s := n.told.Want.Shape; s != "" && s != RailOnly && n.Full != nil {
		all = max(all, n.Full.Pieces)
	}
	return all, all > n.room()
}

// uncovered is what no tolerance covers: more pieces than are meant, also by cables that are down, and two hosts that no switches
// join. A host passes nothing on, so one that is in two planes does not join them.
func (n *net) uncovered() Uncovered {
	if _, tooMany := n.pieces(); tooMany {
		return InPieces
	}
	number := make(map[string]int, len(n.parts.Switches))
	for i, s := range n.parts.Switches {
		number[s.Name] = i
	}
	cabled, up := union.New[int](len(number)), union.New[int](len(number))
	for _, l := range n.parts.Links {
		cabled.Join(number[l.A], number[l.B])
		if !l.Down {
			up.Join(number[l.A], number[l.B])
		}
	}
	at := map[string]int{} // the island of each port that is up
	left := map[int]int{}  // of a piece, the island that has such a port
	for _, t := range n.parts.Terminals {
		if t.Down {
			continue
		}
		s := number[t.Switch]
		piece, island := cabled.Find(s), up.Find(s)
		if other, is := left[piece]; is && other != island {
			return InPieces
		}
		at[t.Name], left[piece] = island, island
	}
	hosts, alone := 0, false
	var kinds [][]int // the islands that hosts are in, each once
	for _, h := range n.told.Hosts {
		if len(h.Ports) == 0 {
			continue
		}
		var in []int
		for _, p := range h.Ports {
			if island, is := at[p.Name]; is {
				in = append(in, island)
			}
		}
		slices.Sort(in)
		in = slices.Compact(in)
		hosts, alone = hosts+1, alone || len(in) == 0
		if !slices.ContainsFunc(kinds, func(k []int) bool { return slices.Equal(k, in) }) {
			kinds = append(kinds, in)
		}
	}
	if hosts > 1 && alone {
		return HostsCutOff
	}
	for i, a := range kinds {
		for _, b := range kinds[:i] {
			if !slices.ContainsFunc(a, func(island int) bool { return slices.Contains(b, island) }) {
				return HostsCutOff
			}
		}
	}
	return ""
}

func (n *net) tolerate(i *Intended) {
	i.Passes, i.Uncovered = n.within(*i), n.apart
}

// within says whether what is off is no further off than is tolerated. What no number says never is.
func (n *net) within(i Intended) bool {
	off, told := new(big.Rat).SetString(i.Off)
	switch t := n.told.Want.Tolerance; {
	case n.apart != "":
		return false
	case i.What == OfThroughput:
		low, told := new(big.Rat).SetString(i.Found)
		if i.Between != nil && i.Between.Low != nil {
			low, told = i.Between.Low, true
		}
		known := func(f *Figures) bool { return f != nil && (f.Throughput.None == "" || f.Throughput.None == FewPorts) }
		return told && known(n.Full) && known(&n.Attached) && t.Throughput != nil && low.Cmp(t.Throughput) >= 0
	case !told || i.What == OfBlocking && n.NoFull != "":
		return false
	case i.Unit == Times:
		return t.Blocking != nil && off.Mul(off, n.told.Want.Blocking).Cmp(t.Blocking) <= 0
	default:
		return off.Cmp(big.NewRat(int64(t.Cables), 1)) <= 0
	}
}

func (n *net) offCables(what Ideal, want string, off int, cause []string) Intended {
	i := Intended{What: what, Want: want, Cause: cause}
	if off > 0 {
		i.Off, i.Unit = strconv.Itoa(off), Cables
	}
	if n.told.Want.Tolerance.Cables > 0 {
		i.Tolerance = strconv.Itoa(n.told.Want.Tolerance.Cables)
	}
	return i
}

// offRails counts the cables to move, those that are missing and those that join two planes. No number says any other fault.
func (n *net) offRails(what Ideal, want string) Intended {
	var cables, others []string
	if n.Rails.List != nil {
		for _, m := range n.Rails.List.Moves {
			cables = append(cables, m.Port)
		}
	}
	moved := cables != nil
	for _, f := range n.Rails.Faults {
		switch {
		case f.Rule == rails.NoCable && len(f.Ports) > 0:
			cables = append(cables, f.Ports...)
		case f.Rule == rails.Planes && len(f.Cables) > 0:
			cables = append(cables, words.Texts(f.Cables)...)
		case !moved || slices.Contains(unmoved, f.Rule):
			others = append(others, slices.Concat(f.Ports, f.Switches)...)
			if len(f.Ports)+len(f.Switches) == 0 {
				others = append(others, cmp.Or(f.Host, f.Group))
			}
		}
	}
	if cables = slices.Compact(words.Natural(cables)); others != nil {
		return n.offCables(what, want, 0, slices.Compact(words.Natural(append(others, cables...))))
	}
	return n.offCables(what, want, len(cables), cables)
}

// offShape has how many cables to change where it is off, by a repair after which the network has the shape.
func (n *net) offShape(want string, off bool) Intended {
	var cause []string
	for _, m := range n.Misfits {
		names := words.Texts(m.Cables)
		if len(names) == 0 {
			names = []string{strings.TrimSuffix(m.Switch+" to "+m.To, " to ")}
		}
		cause = append(cause, names...)
	}
	cables := 0
	if off {
		r, ok := n.repair()
		if ok {
			cables = n.astray + max(n.stray+len(r.Out), len(r.In))
		}
		for _, c := range r.In {
			if ok && len(n.Misfits) == 0 {
				cause = append(cause, c[0]+" to "+c[1])
			}
		}
	}
	return n.offCables(OfShape, want, cables, slices.Compact(words.Natural(cause)))
}

// repair is of the cables that are at ports for them. There is none for a switch that has lost all of several cables: it is gone,
// and no cable is wrong.
func (n *net) repair() (r topology.Repair, ok bool) {
	parts := n.parts
	parts.Links = n.placed
	if n.told.Want.Shape == cabling.Classic {
		if d, err := dragonfly.Read(parts, n.groups); err == nil {
			r, ok = d.Repair(n.stray)
		}
	} else if f, err := topology.New(parts); err == nil {
		r, ok = f.Repair(n.stray, max(1, n.planes()))
		if one, each := n.repairEach(pieces(parts)); each && (!ok || one.Changes() < r.Changes()) {
			r, ok = one, true
		}
	}
	lost := map[string]int{}
	for _, c := range r.In {
		lost[c[0]]++
		lost[c[1]]++
	}
	for _, l := range n.parts.Links {
		delete(lost, l.A)
		delete(lost, l.B)
	}
	for _, cables := range lost {
		ok = ok && cables < 2
	}
	return r, ok
}

// repairEach is of planes that are unlike, each by itself.
func (n *net) repairEach(planes []topology.Parts) (all topology.Repair, ok bool) {
	for _, p := range planes {
		f, err := topology.New(p)
		if err != nil {
			return all, false
		}
		r, ok := f.Repair(0, 1)
		if !ok {
			return all, false
		}
		all.Out, all.In = append(all.Out, r.Out...), append(all.In, r.In...)
	}
	return all, len(planes) <= n.planes()
}

// offBlocking has the worst blocking factor of the hosts that are attached and of all ports for hosts.
func (n *net) offBlocking(most *big.Rat) (i Intended, is, not bool) {
	i = Intended{What: OfBlocking, Want: cabling.Ratio(most)}
	if t := n.told.Want.Tolerance.Blocking; t != nil {
		i.Tolerance = cabling.Ratio(t)
	}
	var all []Figure
	for _, f := range []*Figures{n.Full, &n.Attached} {
		if f != nil {
			all = append(all, f.Blocking)
		}
		if f != nil && f.Global != nil {
			all = append(all, *f.Global)
		}
	}
	is = n.Full != nil
	var worst *Figure
	for _, b := range all {
		none := b.High == nil
		if none && b.None != NoTier && b.None != FewPorts {
			is = false
			if b.None == NoUplink {
				i.Without = b.Without
				return i, false, true
			}
		}
		if !none && (worst == nil || b.High.Cmp(worst.High) > 0) {
			worst = &b
		}
	}
	if worst == nil {
		i.Found, i.Unit = "none", Times
		return i, is, false
	}
	off := new(big.Rat).Quo(worst.High, most)
	i.Found, i.Off, i.Unit, i.Cause = cabling.Ratio(worst.High), off.RatString(), Times, worst.At
	return i, is, off.Cmp(big.NewRat(1, 1)) > 0
}

// offThroughput has the worst of the hosts that are attached and of all ports for hosts. It is as wanted only if the lower bounds
// prove it, and off only if an upper one does. Between two pieces nothing is carried.
func (n *net) offThroughput(least *big.Rat) (i Intended, is, not bool, open Without) {
	i = Intended{What: OfThroughput, Want: least.RatString()}
	if t := n.told.Want.Tolerance.Throughput; t != nil {
		i.Tolerance = t.RatString()
	}
	if pieces, tooMany := n.pieces(); tooMany {
		i.Pieces = pieces
		return i, false, true, open
	}
	var worst Figure
	for _, f := range []*Figures{n.Full, &n.Attached} {
		switch {
		case f == nil || f.Throughput.None == FewPorts:
		case f.Throughput.None == Severed:
			i.Without = f.Throughput.Without
			return i, false, true, open
		case f.Throughput.None != "":
			open = cmp.Or(open, f.Throughput.Without)
		default:
			worst.least(f.Throughput.Bracket, topology.Cut{Of: f.Throughput.At, Against: f.Throughput.Against}, nil)
		}
	}
	if worst.High == nil {
		if i.Found, i.Unit = "none", Times; open.None != "" {
			i.Found = ""
		}
		return i, n.Full != nil && open.None == "", false, open
	}
	i.Cause = worst.At
	if exact, ok := worst.Exact(); ok {
		i.Found, i.Off, i.Unit = exact.RatString(), new(big.Rat).Quo(exact, least).RatString(), Times
	} else {
		i.Between = &worst.Bracket
	}
	if not = worst.High.Cmp(least) < 0; not || open.None != "" {
		return i, false, not, open
	}
	if worst.Low == nil || worst.Low.Cmp(least) < 0 {
		return i, false, false, Without{None: Bounds}
	}
	return i, n.Full != nil, false, open
}
