// SPDX-License-Identifier: Apache-2.0

package report

import (
	"cmp"
	"errors"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/internal/union"
	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
)

// calc is what any shape has figures by.
type calc interface {
	Throughput() (topology.Throughput, error)
	Bisection() (topology.Bracket, error)
	Hops() (topology.Hops, error)
}

type byWays struct {
	*topology.Fabric
	ways topology.Ways
}

func (f byWays) Throughput() (topology.Throughput, error) { return f.Fabric.Throughput(f.ways) }
func (f byWays) Bisection() (topology.Bracket, error)     { return f.Fabric.Bisection(f.ways) }
func (f byWays) Hops() (topology.Hops, error)             { return f.Fabric.Hops(f.ways) }

// report works out all that follows from the parts.
func (n *net) report() error {
	if n.None != "" {
		none := Figure{Without: n.Without}
		n.Attached = Figures{Ports: len(n.parts.Terminals), Blocking: none, Throughput: none, Hops: Hops{Without: n.Without},
			Bisection: none, BisectionOfAll: none}
		n.Rails.Word, n.Rails.Without = rails.Open, n.Without
		n.intended(false, Without{})
		return nil
	}
	shaped, open, ways := true, Without{}, topology.UpDown
	for _, p := range pieces(n.parts) {
		f, err := topology.New(p)
		if err != nil {
			return err
		}
		if islands := f.Islands(); len(islands) > 1 {
			n.CutOff = append(n.CutOff, islands[1:]...)
		}
		if n.told.Want.Shape == cabling.Classic {
			continue
		}
		tree, err := f.FatTree()
		if err != nil {
			ways, open, n.AnyWay = topology.AnyWay, notTold(n.level), failed(err).Detail
		}
		shaped = shaped && tree.Proved
		n.misfit(tree.Misfits)
	}
	if n.told.Want.Shape == cabling.Classic {
		d, err := dragonfly.Read(n.parts, n.groups)
		if shaped = err == nil && d.Whole(); err == nil {
			n.misfit(d.Misfits)
		} else if open = failed(err); open.None == NotTold {
			open.Needs = n.group
		}
	} else {
		n.NoFull = cmp.Or(n.level, n.NoFull)
	}
	var err error
	if n.Attached, err = n.figures(n.parts, ways); err != nil {
		return err
	}
	if n.NoFull == "" {
		whole := n.parts
		whole.Terminals = n.full
		full, err := n.figures(whole, ways)
		if err != nil {
			return err
		}
		n.Full = &full
	}
	if n.Ways = UpThenDown; ways == topology.AnyWay || n.told.Want.Shape == cabling.Classic {
		n.Ways = ByAny
	}
	n.askRails()
	n.intended(shaped, open)
	return nil
}

func (n *net) misfit(all []topology.Misfit) {
	for _, m := range all {
		out := Misfit{Misfit: m}
		if m.To != "" {
			out.Cables = n.cables[pair(m.Switch, m.To)]
		}
		n.Misfits = append(n.Misfits, out)
	}
}

// pieces is what no cable joins, each for itself.
func pieces(p topology.Parts) (all []topology.Parts) {
	index, at := map[string]int{}, map[int]int{}
	for i, s := range p.Switches {
		index[s.Name] = i
	}
	joined := union.New[int](len(index))
	for _, l := range p.Links {
		joined.Join(index[l.A], index[l.B])
	}
	of := func(name string) *topology.Parts { return &all[at[joined.Find(index[name])]] }
	for i, s := range p.Switches {
		if joined.Find(i) == i { // the least of its set, and so the first
			at[i] = len(all)
			all = append(all, topology.Parts{})
		}
		of(s.Name).Switches = append(of(s.Name).Switches, s)
	}
	for _, t := range p.Terminals {
		of(t.Switch).Terminals = append(of(t.Switch).Terminals, t)
	}
	for _, l := range p.Links {
		of(l.A).Links = append(of(l.A).Links, l)
	}
	return all
}

// figures has those of a network with the terminals that p has.
func (n *net) figures(p topology.Parts, ways topology.Ways) (Figures, error) {
	f := Figures{Ports: len(p.Terminals)}
	none := func(why Without) {
		for _, x := range []*Figure{&f.Blocking, &f.Throughput, &f.Bisection, &f.BisectionOfAll} {
			if x.High == nil {
				x.Without = cmp.Or(x.Without, why)
			}
		}
		if f.Hops.Pairs == nil && f.Hops.CutOff == 0 {
			f.Hops.Without = cmp.Or(f.Hops.Without, why)
		}
	}
	if n.told.Want.Shape == cabling.Classic {
		for _, piece := range pieces(p) {
			if len(piece.Terminals) > 0 {
				f.Pieces++
			}
		}
		if d, err := dragonfly.Read(p, n.groups); err != nil {
			none(failed(err))
		} else {
			if b, err := d.Blocking(); errors.Is(err, topology.ErrNoTerminals) {
				f.Blocking.None = FewPorts
			} else if err != nil {
				f.Blocking.Without = failed(err)
			} else {
				f.Blocking, f.Global = exactly(b.Local, b.LocalAt), new(exactly(b.Global, b.GlobalAt))
			}
			f.add(d, d.Fabric)
			if p, err := d.Pair(); err == nil {
				f.Pair = &Pair{n.groupOf(p.From[0]), n.groupOf(p.To[0]), n.groups == nil, p.Minimal, p.Any}
			}
		}
	} else if err := f.levels(p, ways); err != nil {
		return f, err
	}
	none(Without{None: FewPorts})
	return f, nil
}

func exactly(r *big.Rat, at string) Figure {
	return Figure{Bracket: topology.Bracket{Low: r, High: r}, At: []string{at}}
}

// levels goes by leaves and what is above them, piece by piece.
func (f *Figures) levels(p topology.Parts, ways topology.Ways) error {
	leaves := map[string]bool{} // with terminals
	for _, t := range p.Terminals {
		leaves[t.Switch] = true
	}
	tiers := slices.ContainsFunc(p.Switches, func(s topology.Switch) bool { return s.Level > 1 })
	for _, piece := range pieces(p) {
		if len(piece.Terminals) == 0 {
			continue
		}
		f.Pieces++
		one, err := topology.New(piece)
		if err != nil {
			return err
		}
		for _, s := range piece.Switches {
			if s.Level > 1 {
				delete(leaves, s.Name)
			} else if leaves[s.Name] && f.Blocking.None == "" {
				f.block(one, s.Name, tiers)
			}
		}
		f.add(byWays{one, ways}, one)
	}
	if len(f.Blocking.At) == len(leaves) {
		f.Blocking.At = nil
	}
	return nil
}

// block takes the blocking factor of a leaf if it is the worst.
func (f *Figures) block(of *topology.Fabric, leaf string, tiers bool) {
	ratio, err := of.Blocking(leaf)
	switch {
	case errors.Is(err, topology.ErrNoUplink) && !tiers:
		f.Blocking.None = NoTier
	case err != nil:
		f.Blocking = Figure{Without: failed(err)}
	case f.Blocking.High == nil || ratio.Cmp(f.Blocking.High) > 0:
		f.Blocking = exactly(ratio, leaf)
	case ratio.Cmp(f.Blocking.High) == 0:
		f.Blocking.At = append(f.Blocking.At, leaf)
	}
}

// add takes the figures of a piece that are worse than those so far.
func (f *Figures) add(c calc, of *topology.Fabric) {
	t, err := c.Throughput()
	f.Throughput.least(t.Bracket, t.Cut, err)
	b, err := c.Bisection()
	f.Bisection.least(b, topology.Cut{}, err)
	all, err := of.BisectionOfAll()
	if err == nil && b.Low != nil {
		if twice := new(big.Rat).Add(b.Low, b.Low); all.Low == nil || twice.Cmp(all.Low) > 0 {
			all.Low, all.LowBy = twice, byOneWay
		}
	}
	f.BisectionOfAll.least(all, topology.Cut{}, err)
	h, err := c.Hops()
	if err != nil {
		f.Hops = Hops{Without: failed(err)}
	}
	if f.Hops.None != "" {
		return
	}
	f.Hops.CutOff += h.CutOff
	for _, p := range h.Pairs {
		by := func(h topology.HopCount, n int) int { return h.Switches - n }
		i, known := slices.BinarySearchFunc(f.Hops.Pairs, p.Switches, by)
		if !known {
			f.Hops.Pairs = slices.Insert(f.Hops.Pairs, i, topology.HopCount{Switches: p.Switches})
		}
		f.Hops.Pairs[i].Pairs += p.Pairs
	}
}

func (f *Figure) least(b topology.Bracket, cut topology.Cut, err error) {
	switch {
	case f.None != "" || errors.Is(err, topology.ErrNoTerminals):
		return
	case err != nil:
		*f = Figure{Without: failed(err)}
		return
	case f.High == nil || f.Low != nil && (b.Low == nil || b.Low.Cmp(f.Low) < 0):
		f.Low, f.LowBy = b.Low, b.LowBy
	}
	if f.High == nil || b.High.Cmp(f.High) < 0 {
		f.High, f.HighBy, f.At, f.Against = b.High, b.HighBy, cut.Of, cut.Against
	}
}

// groupOf has the group of a switch, or the switch where nobody told it and it was found from the cables.
func (n *net) groupOf(name string) string { return cmp.Or(n.groups[name], name) }
