// SPDX-License-Identifier: Apache-2.0

package dragonfly

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/topology"
)

// How one side of a bracket is proved, beside the reasons that fabric has.
const (
	ByRandom topology.By = "random-router"
	ByGlobal topology.By = "two-global-cables"
	ByDirect topology.By = "direct-cables"
	ByEven   topology.By = "even-split"
	Split    topology.By = "split-group"
	ByWorst  topology.By = "worst-case"
	NoWay    topology.By = "no-way"
)

// Blocking has the two blocking factors of a dragonfly, each the largest there is. Neither is the worst-case throughput: a full
// balanced one is at 1 for both, or below, and keeps about half of its rate under the worst traffic.
type Blocking struct {
	Local    *big.Rat // rates of the terminals of a router or leaf over those of its cables in the group
	LocalAt  string
	Global   *big.Rat // rates of the terminals of a group over those of its cables to other groups
	GlobalAt string   // the first switch of the group
}

// Blocking counts what is up. Radix comes before it in a report, and is what Fabric.Radix has.
func (d *Dragonfly) Blocking() (b Blocking, err error) {
	b.Local, b.Global = new(big.Rat), new(big.Rat)
	if d.total == 0 {
		return b, fmt.Errorf("dragonfly: the blocking factor: %w", topology.ErrNoTerminals)
	}
	worse := func(rate, up int64, name string, most *big.Rat, at *string) {
		if rate > 0 && up == 0 {
			err = cmp.Or(err, fmt.Errorf("dragonfly: %w: %q", topology.ErrNoUplink, name))
		} else if rate > 0 && big.NewRat(rate, up).Cmp(most) > 0 {
			most.SetFrac64(rate, up)
			*at = name
		}
	}
	for s, rate := range d.rate {
		up := int64(0)
		for _, j := range d.local[s] {
			up += j.capacity
		}
		worse(rate, up, d.names[s], b.Local, &b.LocalAt)
	}
	for g, out := range d.between {
		worse(d.inject[g], sum(out), d.Groups[g][0], b.Global, &b.GlobalAt)
	}
	return b, err
}

func sum(all []int64) (total int64) {
	for _, x := range all {
		total += x
	}
	return total
}

// Throughput is the worst-case throughput, as fabric has it, with the bounds that the groups give. The formula of a plan has no
// part in it. The lower bound needs a random router on the way: a routing that keeps to minimal ways has what Neighbours says.
func (d *Dragonfly) Throughput() (topology.Throughput, error) { return d.worst() }

func (d *Dragonfly) throughput() (topology.Throughput, error) {
	t, err := d.Fabric.Throughput(topology.AnyWay)
	if err != nil {
		return t, err
	}
	if low, err := d.twoPhase(); err == nil && (t.Low == nil || low.Cmp(t.Low) > 0) {
		t.Low, t.LowBy = low, ByRandom
	} else if t.Low == nil && errors.Is(err, topology.ErrNotTold) {
		t.LowBy = NoWay
	}
	busy := d.busy()
	if len(busy) < 2 {
		return t, nil
	}
	if _, high := d.shift(busy); high.Cmp(t.High) < 0 {
		t.High, t.HighBy, t.Cut = high, ByGlobal, topology.Cut{}
	}
	if _, exact := t.Exact(); exact {
		return t, nil
	}
	most := func(g int) int64 { return min(d.inject[g], d.total-d.inject[g]) }
	narrow := slices.MinFunc(busy, func(a, b int) int {
		return topology.Compare(sum(d.between[a]), most(a), sum(d.between[b]), most(b))
	})
	a, b := d.narrowest(busy)
	group, err := d.cut([]int{narrow}, slices.DeleteFunc(busy, func(g int) bool { return g == narrow }))
	if err != nil {
		return t, err
	}
	group.Against = nil // which is all others
	pair, err := d.cut([]int{a}, []int{b})
	for _, cut := range []topology.Cut{group, pair} {
		if err == nil && cut.Flow.Share().Cmp(t.High) < 0 {
			t.High, t.HighBy, t.Cut = cut.Flow.Share(), topology.ByCut, cut
		}
	}
	return t, err
}

// busy are the groups with terminals that are up.
func (d *Dragonfly) busy() (groups []int) {
	for g, rate := range d.inject {
		if rate > 0 {
			groups = append(groups, g)
		}
	}
	return groups
}

// of names the switches of some groups that have terminals which are up, and these.
func (d *Dragonfly) of(groups []int) (switches, terminals []string) {
	for _, g := range groups {
		for _, s := range d.members[g] {
			if len(d.up[s]) > 0 {
				switches = append(switches, d.names[s])
			}
			for _, i := range d.up[s] {
				terminals = append(terminals, d.parts.Terminals[i].Name)
			}
		}
	}
	return switches, terminals
}

func (d *Dragonfly) cut(from, to []int) (c topology.Cut, err error) {
	of, a := d.of(from)
	against, b := d.of(to)
	flow, err := d.Fabric.Flow(topology.AnyWay, a, b)
	return topology.Cut{Of: of, Against: against, Flow: flow}, err
}

// narrowest are the two groups with the least capacity between them for what they send.
func (d *Dragonfly) narrowest(busy []int) (a, b int) {
	a, b = busy[0], busy[1]
	sent := func(i, j int) int64 { return min(d.inject[i], d.inject[j]) }
	for x, i := range busy {
		for _, j := range busy[:x] {
			if topology.Compare(d.between[j][i], sent(j, i), d.between[a][b], sent(a, b)) < 0 {
				a, b = j, i
			}
		}
	}
	return a, b
}

// shift has each group send to the one so many places on for which the bound by global cables is the least: the direct ones
// carry their capacity at most, and all else uses two, of all that there are.
func (d *Dragonfly) shift(busy []int) (by int, least *big.Rat) {
	all, most, demand := int64(0), int64(0), int64(0) // the least is most over demand
	for _, out := range d.between {
		all += sum(out)
	}
	for s := 1; s < len(busy); s++ {
		carried, sent := all, int64(0)
		for x, i := range busy {
			j := busy[(x+s)%len(busy)]
			carried += d.between[i][j]
			sent += 2 * min(d.inject[i], d.inject[j])
		}
		if by == 0 || topology.Compare(carried, sent, most, demand) < 0 {
			by, most, demand = s, carried, sent
		}
	}
	return by, atMost1(big.NewRat(most, demand))
}

// Pattern is the part of its rate that each terminal keeps if all of a group send to another group, whoever sends to whom
// there, and as much as the smaller of the two can.
type Pattern struct {
	From, To []string         // the first switch of each group and of that which it sends to
	CutOff   []string         // that of each group with terminals that are cut off from most others: these are left out
	Minimal  topology.Bracket // over the cables between the two groups alone, as minimal routing has it
	Any      topology.Bracket // by third groups too, with ideal routing
}

// Pair is for the two groups with the fewest cables for what they send, with all others idle. No other two have less by
// minimal ways, from above.
func (d *Dragonfly) Pair() (Pattern, error) { return d.pattern(false) }

// Neighbours is for all groups at once, each on the one so many places on for which it is worst with ideal routing. By minimal
// ways another number of places can be worse, but none has less from above than Pair, as each two groups are so many apart.
func (d *Dragonfly) Neighbours() (Pattern, error) { return d.pattern(true) }

func (d *Dragonfly) pattern(all bool) (p Pattern, err error) {
	if d, p.CutOff, err = d.together(); err != nil {
		return p, err
	}
	busy := d.busy()
	if len(busy) < 2 {
		if err = topology.ErrNoTerminals; p.CutOff != nil {
			err = topology.ErrCutOff
		}
		return p, fmt.Errorf("dragonfly: two groups: %w", err)
	}
	to := slices.Repeat([]int{-1}, len(d.members))
	if all {
		by, high := d.shift(busy)
		for x, i := range busy {
			to[i] = busy[(x+by)%len(busy)]
		}
		p.Any = topology.Bracket{High: high, HighBy: ByGlobal}
	} else {
		a, b := d.narrowest(busy)
		cut, err := d.cut([]int{a}, []int{b})
		if err != nil {
			return p, err
		}
		to[a], p.Any = b, topology.Bracket{High: cut.Flow.Share(), HighBy: topology.ByCut}
	}
	for i, j := range to {
		if j >= 0 {
			p.From, p.To = append(p.From, d.Groups[i][0]), append(p.To, d.Groups[j][0])
		}
	}
	t, err := d.Throughput()
	if err != nil {
		return p, err
	}
	if p.Any.Low, p.Any.LowBy = t.Low, ByWorst; t.Low == nil {
		p.Any.LowBy = t.LowBy
	}
	p.Minimal = d.direct(to)
	return p, nil
}

// together is the same with the terminals down that are cut off from most others, and the groups that have such.
func (d *Dragonfly) together() (*Dragonfly, []string, error) {
	islands := d.Fabric.Islands()
	if len(islands) < 2 {
		return d, nil, nil
	}
	most := map[string]bool{}
	for _, name := range islands[0] {
		most[name] = true
	}
	parts, told, cut := d.parts, map[string]string{}, []string(nil)
	parts.Terminals = slices.Clone(parts.Terminals)
	for _, group := range d.Groups {
		for _, name := range group {
			told[name] = group[0]
		}
	}
	for i, t := range parts.Terminals {
		if !t.Down && !most[t.Name] {
			parts.Terminals[i].Down = true
			cut = append(cut, d.Groups[d.group[d.at[i]]][0])
		}
	}
	if cut == nil {
		return d, nil, nil
	}
	slices.Sort(cut)
	rest, err := Read(parts, told)
	return rest, slices.Compact(cut), err
}

// Hops has the hop count by minimal ways, which take one global cable at most, and one cable in a group between two routers. A
// way over two global cables can be shorter: Fabric.Hops has the shortest, up to some size. By a random router on the way it
// is 7 at most, and by a random group 6; with spines 7. It needs every cable of the groups to be up.
func (d *Dragonfly) Hops() (h topology.Hops, err error) {
	if len(d.Misfits) > 0 && (d.Misfits[0].Why == NoPlace || d.Misfits[0].Why == topology.AboveLeaves) { // which come first
		return h, fmt.Errorf("dragonfly: minimal ways with what does not fit at %q: %w", d.Misfits[0].Switch, topology.ErrInput)
	}
	count := func(s int) int64 { return int64(len(d.up[s])) }
	pairs, far := [5]int64{}, 2 // the switches to another router of the group
	if d.Plus {
		far = 3
	}
	at := make([]int64, len(d.members))
	for g, members := range d.members {
		same, spines, cabled := int64(0), 0, 0
		for _, s := range members {
			if d.spine(s) {
				spines++
			}
			cabled += len(d.local[s])
			at[g] += count(s)
			same += count(s) * (count(s) - 1) / 2
		}
		if n := len(members); !d.Plus && cabled != n*(n-1) || d.Plus && cabled != 2*spines*(n-spines) {
			return h, fmt.Errorf("dragonfly: minimal ways with a cable down or missing in %q: %w", d.names[members[0]],
				topology.ErrInput)
		}
		pairs[1] += same
		pairs[far] += at[g]*(at[g]-1)/2 - same
	}
	for key, ends := range d.ends {
		i, j := key[0], key[1]
		if i > j {
			continue
		}
		reached := func(ends []joint) (terminals int64) {
			for _, e := range ends {
				terminals += count(e.to)
			}
			return terminals
		}
		a, b := reached(ends), reached(d.ends[[2]int{j, i}])
		pairs[3] += a*at[j] + (at[i]-a)*b
		pairs[4] += (at[i] - a) * (at[j] - b)
	}
	for _, t := range d.trunks {
		if t.up > 0 && d.group[t.a] != d.group[t.b] {
			pairs[2] += count(t.a) * count(t.b)
			pairs[3] -= count(t.a) * count(t.b)
		}
	}
	n := int64(len(d.parts.Terminals))
	h.CutOff = n * (n - 1) / 2
	for switches, n := range pairs {
		if n > 0 {
			h.Pairs = append(h.Pairs, topology.HopCount{Switches: switches, Pairs: n})
			h.CutOff -= n
		}
	}
	return h, nil
}

// Bisection is that of topology, one way, with the bounds that the groups give.
func (d *Dragonfly) Bisection() (topology.Bracket, error) {
	b, err := d.Fabric.Bisection(topology.AnyWay)
	if err != nil {
		return b, err
	}
	if _, exact := b.Exact(); exact {
		return b, nil
	}
	a, rest := d.halves()
	flow, err := d.Fabric.Flow(topology.AnyWay, a, rest)
	if err != nil {
		return b, err
	}
	if flow.Rate.Cmp(b.High) < 0 {
		b.High, b.HighBy = flow.Rate, topology.ByHalf
	}
	if t, err := d.Throughput(); err == nil && t.Low != nil {
		if low := d.Fabric.BisectionFrom(t.Low); b.Low == nil || low.Cmp(b.Low) > 0 {
			b.Low, b.LowBy = low, topology.ByThroughput
		}
	}
	return b, nil
}

// halves splits the terminals by whole groups, and the last group in two, with the other groups on the side to which they have
// more cables from it.
func (d *Dragonfly) halves() (a, rest []string) {
	busy, pull := d.busy(), make([]int64, len(d.members))
	last := busy[len(busy)-1]
	carriers := slices.DeleteFunc(slices.Clone(d.members[last]), func(s int) bool { return d.spine(s) != d.Plus })
	for g := range d.members {
		for _, e := range d.ends[[2]int{last, g}] {
			if i := slices.Index(carriers, e.to); i >= 0 && i < len(carriers)/2 {
				pull[g] += e.capacity
			} else {
				pull[g] -= e.capacity
			}
		}
	}
	order := busy[:len(busy)-1]
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(pull[b], pull[a]) })
	_, names := d.of(slices.Insert(slices.Clone(order), len(busy)/2, last))
	return names[:len(names)/2], names[len(names)/2:]
}
