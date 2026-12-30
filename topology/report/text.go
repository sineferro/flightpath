// SPDX-License-Identifier: Apache-2.0

package report

import (
	"cmp"
	"fmt"
	"io"
	"math/big"
	"slices"
	"strings"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
	"github.com/sineferro/flightpath/topology/rails"
	"github.com/sineferro/flightpath/topology/words"
)

// Write writes the report for people: for each network the same lines in the same order.
func (r *Report) Write(w io.Writer) error {
	var out strings.Builder
	for i, n := range r.Networks {
		if i > 0 {
			out.WriteByte('\n')
		}
		words.Title(&out, n.title())
		for _, l := range n.lines() {
			words.Line(&out, l[0], l[1])
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func (n *Network) title() string {
	technology := n.Family + strings.TrimPrefix(" "+n.Technology, " "+n.Family)
	out := fmt.Sprintf("%s: %s, %s, %s, %s, as ", n.Name, technology, words.Count(n.Hosts, "host"), words.Count(n.Switches,
		"switch"),
		words.Count(n.Cables, "cable"))
	if n.Now {
		out += fmt.Sprintf("it is now with %d down", len(n.Down))
	} else {
		out += "the file has it"
	}
	return out
}

// lines has the radix first, and the blocking factor and the worst-case throughput next, in every report.
func (n *Network) lines() [][2]string {
	gbps := func(r *big.Rat) string { return words.Rate(r) + " " + n.Unit }
	blocking := n.both(func(f *Figures) string {
		if f.Global == nil {
			return f.Blocking.text(cabling.Ratio)
		}
		return f.Blocking.text(cabling.Ratio) + " in a group, " + f.Global.text(cabling.Ratio) + " between groups"
	})
	if n.NoFull != "" {
		blocking += "\nwith all ports for hosts in use it cannot be told without " + n.NoFull
	}
	throughput := n.both(func(f *Figures) string { return f.Throughput.text((*big.Rat).RatString) })
	if n.Attached.Pair != nil {
		throughput += "\n" + n.both(func(f *Figures) string { return f.Pair.text() })
	}
	var radix, down, wanted []words.Note
	for _, r := range n.Radix {
		total, kinds := 0, []string{}
		for _, p := range r.Ports {
			total += p.Count
			kind := fmt.Sprint(p.Count, " of ", gbps(p.Rate))
			if p.Terminals {
				kind += " for hosts"
			}
			kinds = append(kinds, kind)
		}
		radix = append(radix, words.Note{Why: fmt.Sprintf("%d (%s)", total, strings.Join(kinds, ", ")), Names: r.Switches})
	}
	for _, d := range n.Down {
		down = append(down, words.Note{Why: d.Why, Names: []string{d.Cable.String()}})
	}
	for _, i := range n.Intended {
		wanted = append(wanted, words.Note{Why: i.text()})
	}
	if n.AcceptedBy != "" {
		wanted = append(wanted, words.Note{Why: "deviation accepted by: " + n.AcceptedBy})
	}
	var cut []words.Note
	for _, names := range n.CutOff {
		cut = append(cut, words.Note{Why: "no way to most others", Names: names})
	}
	hosts := slices.DeleteFunc(slices.Clone(n.NoCable), func(name string) bool { return strings.Contains(name, "/") })
	if len(hosts) > 0 {
		cut = append(cut, words.Note{Why: words.Count(len(hosts), "host") + " without any cable", Names: hosts})
	}
	ports := slices.DeleteFunc(slices.Clone(n.NoCable), func(name string) bool { return !strings.Contains(name, "/") })
	if len(ports) > 0 {
		cut = append(cut, words.Note{Why: words.Count(len(ports), "adapter port") + " without a cable", Names: ports})
	}
	if n.Attached.Pieces > 1 {
		why := words.Count(n.Attached.Pieces, "piece") + " that no cable joins, of which each figure is the worst"
		cut = append(cut, words.Note{Why: why})
	}
	told := func(notes []words.Note) string {
		if notes == nil && n.None != "" {
			return wordText[rails.Open] + n.missing()
		}
		return words.List(notes)
	}
	return [][2]string{
		{"radix", words.List(radix)},
		{"blocking factor", blocking},
		{"worst-case throughput", throughput},
		{"hop count", n.both(func(f *Figures) string { return f.Hops.text() })},
		{"bisection, one way", n.both(func(f *Figures) string { return f.Bisection.text(gbps) })},
		{"bisection (Dally), both ways", n.both(func(f *Figures) string { return f.BisectionOfAll.text(gbps) })},
		{"ways", n.ways()},
		{"rail-optimized", n.Rails.text()},
		{"cables down", words.List(down)},
		{"cut off", told(cut)},
		{"does not fit", told(append(n.Rails.wrong(), misfits(n.Misfits)...))},
		{"intended", words.List(wanted)},
	}
}

// ways says by which ways the lines above it hold.
func (n *Network) ways() string {
	out := waysText[n.Ways]
	switch {
	case n.None != "":
		return wordText[rails.Open] + n.missing()
	case n.Ways == UpThenDown:
		return out + "; any for bisection (Dally)"
	case n.AnyWay != "":
		return out + ", as " + n.AnyWay
	}
	return out + "; one cable between groups at most for the hop count"
}

// text is the score of one thing that is wanted: what was meant, whether it is so, how far off it is and by what.
func (i Intended) text() string {
	out := idealText[i.What] + " " + i.Want + ": " + wordText[i.Is] + i.missing()
	switch {
	case i.Is != rails.No:
	case i.None != "":
		out += ": " + i.why()
	case i.Pieces > 0:
		out += ": " + words.Count(i.Pieces, "piece")
	case i.Uncovered != "" && i.Off+i.Found == "" && len(i.Cause) == 0:
		return out + ": " + uncoveredText[i.Uncovered]
	case i.What == OfRails && i.Found != "":
		out += ": " + count(i.Found, "rail")
	}
	switch {
	case i.Between != nil:
		out += ", it is " + between(i.Between)
	case i.Is == rails.Open:
	case i.Unit == Times:
		out += ", it is " + i.Found
		if i.Is == rails.No {
			out += ", " + i.Off + " times that"
		}
	case i.Unit == Cables && i.Is == rails.No && i.What == OfShape && i.Want != RailOnly:
		// The size of a repair, which need not be the least.
		out += ", off by at most " + count(i.Off, "cable")
	case i.Unit == Cables:
		out += ", off by " + count(i.Off, "cable")
	case i.Is == rails.No:
		out += ", and no number says how far off"
	}
	if i.Is == rails.Yes || i.Is == rails.Open && i.Between == nil {
		return out
	}
	if len(i.Cause) > 0 {
		out += ", by " + words.Some(i.Cause)
	} else if i.What == OfBlocking && i.Unit == Times {
		out += ", by every leaf"
	}
	tolerance := i.Tolerance
	if i.What == OfShape || i.What == OfRails {
		tolerance = count(tolerance, "cable")
	}
	switch {
	case i.Tolerance == "":
		return out
	case i.Passes:
		return out + "; within the tolerance of " + tolerance
	case i.Uncovered != "":
		return out + "; a tolerance of " + tolerance + " does not cover " + uncoveredText[i.Uncovered]
	case (i.What == OfThroughput || i.What == OfBlocking) && !i.beyond():
		return out + "; it cannot be told whether that is within the tolerance of " + tolerance
	}
	return out + "; beyond the tolerance of " + tolerance
}

// beyond says of a throughput that it is surely below its tolerance, and of a blocking factor that it is surely above.
func (i Intended) beyond() bool {
	if i.What == OfBlocking {
		tolerance, _ := cabling.ReadRatio(i.Tolerance)
		found, told := cabling.ReadRatio(i.Found)
		return !told || found.Cmp(tolerance) > 0
	}
	tolerance, _ := new(big.Rat).SetString(i.Tolerance)
	high, told := new(big.Rat).SetString(i.Found)
	if i.Between != nil {
		high, told = i.Between.High, true
	}
	return !told || high.Cmp(tolerance) < 0
}

func between(b *topology.Bracket) string {
	if b.Low == nil {
		return "at most " + b.High.RatString()
	}
	return "at least " + b.Low.RatString() + ", at most " + b.High.RatString()
}

func count(n, what string) string {
	if n == "1" {
		return "1 " + what
	}
	return n + " " + what + "s"
}

// both is a figure with all ports for hosts in use and, where it is another, for the hosts that are attached.
func (n *Network) both(of func(*Figures) string) string {
	attached := of(&n.Attached)
	if n.None != "" {
		return wordText[rails.Open] + n.missing()
	} else if n.Full == nil {
		return attached + " for the hosts attached"
	}
	full, pieces := of(n.Full), ""
	if n.Full.Pieces > 1 && n.Full.Pieces != n.Attached.Pieces {
		pieces = ", in " + words.Count(n.Full.Pieces, "piece")
	}
	if full != attached || pieces != "" {
		return full + " with all ports for hosts in use" + pieces + "\n" + attached + " for the hosts attached"
	}
	return attached
}

func (f Figure) text(unit func(*big.Rat) string) string {
	if f.None != "" {
		return "none (" + f.why() + ")"
	}
	out := unit(f.High)
	if len(f.At) > 0 {
		out += " at " + words.Some(f.At)
	}
	if len(f.Against) > 0 {
		out += " against " + words.Some(f.Against)
	}
	if f.Low == nil {
		return fmt.Sprintf("at most %s (by %s; from below %s)", out, byText[f.HighBy], byText[f.LowBy])
	} else if f.Low.Cmp(f.High) < 0 {
		return fmt.Sprintf("at least %s, at most %s (from below by %s, from above by %s)", unit(f.Low), out,
			byText[f.LowBy], byText[f.HighBy])
	}
	return out
}

func (p *Pair) text() string {
	if p == nil {
		return "no two groups"
	}
	most := func(b topology.Bracket) string {
		if _, exact := b.Exact(); exact {
			return b.High.RatString()
		}
		return "at most " + b.High.RatString()
	}
	of := ""
	if p.Found {
		of = "the group of "
	}
	return fmt.Sprintf("%s by the direct cables, %s by any way, if %s alone sends to %s", most(p.Minimal), most(p.Any),
		of+p.From, of+p.To)
}

func (h Hops) text() string {
	if h.None != "" {
		return "none (" + h.why() + ")"
	}
	var parts []string
	for _, p := range h.Pairs {
		parts = append(parts, words.Count(p.Switches, "switch")+" between "+words.Count(int(p.Pairs), "pair"))
	}
	if h.CutOff > 0 {
		parts = append(parts, "no way between "+words.Count(int(h.CutOff), "pair"))
	}
	return strings.Join(parts, ", ")
}

func (r Rails) text() string {
	out := wordText[r.Word]
	switch r.Word {
	case rails.Open:
		if out += r.missing(); r.Needs == "" && r.None != NoSwitch {
			out += ": " + r.why()
		}
	case rails.Yes:
		out += ": " + r.yes()
	case rails.No:
		var why []string
		for _, w := range r.wrong() {
			why = append(why, w.Why)
		}
		slices.Sort(why)
		out += ": " + strings.Join(slices.Compact(why), ", ")
		if !r.Certain {
			out += ", by groups found from the cables"
		}
		if r.List != nil && r.List.None != "" {
			out += "\nno list of cables to move: " + noListText[r.List.None] + r.missing()
		}
		if len(r.Labels) > 0 {
			out += "\nor the cables are right, and the rails told of " + words.Some(r.Labels) + " are wrong"
		}
	}
	if r.Pairs != nil && r.Hosts != nil && r.Pairs.Of > 0 {
		out += fmt.Sprintf("\n%d of %s and %d of %s are right", r.Pairs.Good, words.Count(r.Pairs.Of, "pair"), r.Hosts.Good,
			words.Count(r.Hosts.Of, "host"))
	}
	if r.AsCabled != "" && r.AsCabled != r.Word {
		out += "\nas cabled " + wordText[r.AsCabled]
	}
	return out
}

func (r Rails) yes() string {
	var onLeaf, hosts []int
	found := ""
	for _, s := range r.Sets {
		onLeaf = append(onLeaf, len(s))
	}
	for _, g := range r.Groups {
		if hosts = append(hosts, g.Hosts); g.Found {
			found = " found from the cables"
		}
	}
	out := fmt.Sprintf("%s, %s on a leaf, %s of %s%s", words.Count(r.Count, "rail"), span(onLeaf), words.Count(len(hosts),
		"group"),
		span(hosts), found)
	if r.Planes > 1 {
		out = words.Count(r.Planes, "plane") + ", " + out
	}
	if r.Kind == rails.Only {
		out = "rail-only, with no way between rails, " + out
	}
	if len(r.Alone) > 0 {
		out += "\nnothing is said of " + words.Some(r.Alone) + ", with no other to compare"
	}
	return out
}

// unmoved are the faults that moving cables does not put right.
var unmoved = []rails.Rule{rails.Numbered, rails.NotJoined, rails.Dead}

// wrong has the act first: the cables to move and those that are missing. What the moves put right is not told again.
func (r Rails) wrong() []words.Note {
	var moves, bare []string
	var out []words.Note
	if r.List != nil {
		for _, m := range r.List.Moves {
			moves = append(moves, m.Port+" from "+m.From+" to "+m.To)
		}
	}
	for _, f := range r.Faults {
		names := slices.Concat(f.Ports, f.Switches, words.Texts(f.Cables))
		if len(names) == 0 {
			names = []string{cmp.Or(f.Host, f.Group)}
		}
		switch {
		case f.Rule == rails.NoCable:
			bare = append(bare, names...)
		case moves == nil || f.Cables != nil || slices.Contains(unmoved, f.Rule):
			out = append(out, words.Note{Why: ruleText[f.Rule], Names: names})
		}
	}
	if bare != nil {
		out = slices.Insert(out, 0, words.Note{Why: words.Count(len(bare), "adapter port") + " without a cable that works",
			Names: bare})
	}
	if moves != nil {
		out = slices.Insert(out, 0, words.Note{Why: words.Count(len(moves), "cable") + " to move", Names: moves})
	}
	return out
}

func misfits(all []Misfit) (out []words.Note) {
	for _, m := range all {
		one := words.Note{Why: whyText[m.Why], Names: words.Texts(m.Cables)}
		if m.Have != m.Want && m.Why != topology.AboveLeaves {
			one.Why += fmt.Sprintf(" (%d, most have %d)", m.Have, m.Want)
		}
		if len(m.Cables) == 0 {
			one.Names = []string{strings.TrimSuffix(m.Switch+" to "+m.To, " to ")}
		}
		out = append(out, one)
	}
	return out
}

func span(sizes []int) string {
	if least, most := slices.Min(sizes), slices.Max(sizes); least < most {
		return fmt.Sprintf("%d to %d", least, most)
	}
	return fmt.Sprint(sizes[0])
}
