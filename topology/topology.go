// SPDX-License-Identifier: Apache-2.0

// Package topology works out the figures of a network fabric from its cables: radix, blocking factor, worst-case throughput,
// bisection bandwidth, hops. All are capacities in one direction, which no routing by the Ways asked for can better and a real
// one may miss. Arithmetic is exact. docs/math/topology.md has the definitions and the proofs.
package topology

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/sineferro/flightpath/internal/union"
)

// The bounds on what New takes.
const (
	MaxSwitches  = 1 << 16
	MaxTerminals = 1 << 20
	MaxLinks     = 1 << 21
	MaxLevel     = 16
)

// maxUnits bounds the sum of all rates in the common unit, so that no sum of capacities overflows an int64.
const maxUnits = 1 << 58

// What a figure's error wraps. A figure that does not exist is an error and never a number.
var (
	ErrInput       = errors.New("not a fabric")
	ErrSize        = errors.New("too large")
	ErrUnknown     = errors.New("no such name")
	ErrLevels      = errors.New("the levels do not give an up and a down")
	ErrNotTold     = errors.New("not told")
	ErrNoTerminals = errors.New("too few terminals that are up")
	ErrNoUplink    = errors.New("no cable up")
	ErrCutOff      = errors.New("terminals are cut off from each other")
)

// Parts is a fabric as it is told. Rates are data rates in one direction, all in the same unit.
type Parts struct {
	Switches  []Switch
	Terminals []Terminal
	Links     []Link
}

// Switch has its level, 1 for a leaf, or 0 where nobody told it: cables alone cannot tell an empty leaf from a core.
type Switch struct {
	Name  string
	Level int
	Ports []Ports // as configured, none for not told
}

// Ports are ports of one rate, each of which can end a cable by itself.
type Ports struct {
	Count     int      `json:"count"`
	Rate      *big.Rat `json:"rate"`
	Terminals bool     `json:"terminals"` // whether they are meant for terminals
}

// Terminal is one port of an adapter with its cable to a switch. It passes on no traffic of others.
type Terminal struct {
	Name, Switch string
	Rate         *big.Rat
	Down         bool
}

// Link is one cable between two switches.
type Link struct {
	A, B string
	Rate *big.Rat
	Down bool
}

// Fabric is a fabric read and checked. It does not change.
type Fabric struct {
	unit      *big.Rat // what the whole numbers below count
	names     []string
	index     map[string]int32
	level     []int
	ports     [][]ports
	links     []link
	trunks    []link // the links that are up, those between the same two switches added up
	terminals []terminal
	terminal  map[string]int32
	rate      []int64 // of the terminals that are up, by switch
	count     []int64
}

type ports struct {
	rate, count int64
	terminals   bool
}

// link has the switch of the higher level in b, or else that of the later name.
type link struct {
	a, b int32
	rate int64
	down bool
}

type terminal struct {
	name string
	at   int32
	rate int64
	down bool
}

// New checks the parts. The order in which they come changes no figure.
func New(p Parts) (*Fabric, error) {
	if len(p.Switches) > MaxSwitches || len(p.Terminals) > MaxTerminals || len(p.Links) > MaxLinks {
		return nil, fmt.Errorf("topology: %w: at most %d switches, %d terminals and %d links",
			ErrSize, MaxSwitches, MaxTerminals, MaxLinks)
	}
	units, unit, err := scale(p)
	if err != nil {
		return nil, err
	}
	f := &Fabric{unit: unit, index: map[string]int32{}, terminal: map[string]int32{}}
	switches := slices.SortedFunc(slices.Values(p.Switches), func(a, b Switch) int { return cmp.Compare(a.Name, b.Name) })
	for i, s := range switches {
		if _, twice := f.index[s.Name]; twice || s.Name == "" {
			return nil, fmt.Errorf("topology: %w: switch %q has no name of its own", ErrInput, s.Name)
		}
		if s.Level < 0 || s.Level > MaxLevel {
			return nil, fmt.Errorf("topology: %w: switch %q has level %d", ErrInput, s.Name, s.Level)
		}
		f.index[s.Name] = int32(i) // #nosec G115 -- MaxSwitches
		f.names, f.level = append(f.names, s.Name), append(f.level, s.Level)
		f.ports = append(f.ports, configured(s.Ports, units))
	}
	f.rate, f.count = make([]int64, len(switches)), make([]int64, len(switches))
	used := make([][]int64, len(switches)) // the rates of the cables at each, also of those that are down
	terminals := slices.SortedFunc(slices.Values(p.Terminals), func(a, b Terminal) int { return cmp.Compare(a.Name, b.Name) })
	for _, t := range terminals {
		at, known := f.index[t.Switch]
		if _, twice := f.terminal[t.Name]; twice || t.Name == "" || !known {
			return nil, fmt.Errorf("topology: %w: terminal %q at switch %q", ErrInput, t.Name, t.Switch)
		}
		f.terminal[t.Name] = int32(len(f.terminals)) // #nosec G115 -- MaxTerminals
		f.terminals = append(f.terminals, terminal{t.Name, at, units[t.Rate], t.Down})
		used[at] = append(used[at], units[t.Rate])
		if !t.Down {
			f.rate[at] += units[t.Rate]
			f.count[at]++
		}
	}
	for _, l := range p.Links {
		a, knownA := f.index[l.A]
		b, knownB := f.index[l.B]
		if !knownA || !knownB || a == b {
			return nil, fmt.Errorf("topology: %w: link from %q to %q", ErrInput, l.A, l.B)
		}
		if cmp.Or(cmp.Compare(f.level[a], f.level[b]), cmp.Compare(a, b)) > 0 {
			a, b = b, a
		}
		f.links = append(f.links, link{a, b, units[l.Rate], l.Down})
		used[a], used[b] = append(used[a], units[l.Rate]), append(used[b], units[l.Rate])
	}
	for s, rates := range used {
		if len(f.ports[s]) > 0 && !fit(f.ports[s], rates) {
			return nil, fmt.Errorf("topology: %w: switch %q has not the ports for its cables", ErrInput, f.names[s])
		}
	}
	slices.SortFunc(f.links, func(x, y link) int { return cmp.Or(cmp.Compare(x.a, y.a), cmp.Compare(x.b, y.b)) })
	for _, l := range f.links {
		if n := len(f.trunks); l.down {
			continue
		} else if n > 0 && f.trunks[n-1].a == l.a && f.trunks[n-1].b == l.b {
			f.trunks[n-1].rate += l.rate
		} else {
			f.trunks = append(f.trunks, l)
		}
	}
	return f, nil
}

// scale finds the largest unit of which every rate is a whole number, and each rate in it.
func scale(p Parts) (map[*big.Rat]int64, *big.Rat, error) {
	times := map[*big.Rat]int64{} // how often each rate is there
	for _, s := range p.Switches {
		for _, q := range s.Ports {
			if q.Count < 1 || q.Count > MaxLinks {
				return nil, nil, fmt.Errorf("topology: %w: switch %q has %d ports of a kind", ErrInput, s.Name, q.Count)
			}
			times[q.Rate] += int64(q.Count)
		}
	}
	for _, t := range p.Terminals {
		times[t.Rate]++
	}
	for _, l := range p.Links {
		times[l.Rate]++
	}
	den, num := big.NewInt(1), new(big.Int)
	for r := range times {
		if r == nil || r.Sign() <= 0 {
			return nil, nil, fmt.Errorf("topology: %w: a rate that is not above 0", ErrInput)
		}
		if g := new(big.Int).GCD(nil, nil, den, r.Denom()); r.Num().BitLen() < 64 && r.Denom().BitLen() < 64 {
			den.Mul(den, g.Div(r.Denom(), g))
		}
		if r.Num().BitLen() >= 64 || r.Denom().BitLen() >= 64 || den.BitLen() >= 64 {
			return nil, nil, fmt.Errorf("topology: %w: the rates have no common unit of a sane size", ErrSize)
		}
	}
	whole := func(r *big.Rat) *big.Int {
		x := new(big.Int).Div(den, r.Denom())
		return x.Mul(x, r.Num())
	}
	for r := range times {
		num.GCD(nil, nil, num, whole(r))
	}
	units, sum := map[*big.Rat]int64{}, new(big.Int)
	for r, n := range times {
		x := whole(r)
		x.Div(x, num)
		units[r] = x.Int64()
		if sum.Add(sum, x.Mul(x, big.NewInt(n))); sum.Cmp(big.NewInt(maxUnits)) > 0 {
			return nil, nil, fmt.Errorf("topology: %w: the rates add up to too many of their common unit", ErrSize)
		}
	}
	if len(times) == 0 {
		num.SetInt64(1)
	}
	return units, new(big.Rat).SetFrac(num, den), nil
}

// configured adds up the ports that are alike, the slowest first.
func configured(told []Ports, units map[*big.Rat]int64) (all []ports) {
	at := map[ports]int{}
	for _, p := range told {
		kind := ports{units[p.Rate], 0, p.Terminals}
		if _, known := at[kind]; !known {
			at[kind], all = len(all), append(all, kind)
		}
		all[at[kind]].count += int64(p.Count)
	}
	slices.SortStableFunc(all, func(a, b ports) int { return cmp.Compare(a.rate, b.rate) })
	return all
}

// fit gives each cable, the slowest first, the slowest free port that can carry it. If that leaves one without, no other way
// does better, as two cables can always change places.
func fit(have []ports, cables []int64) bool {
	free := slices.Clone(have)
	i := 0
	for _, c := range slices.Sorted(slices.Values(cables)) {
		for i < len(free) && (free[i].rate < c || free[i].count == 0) {
			i++
		}
		if i == len(free) {
			return false
		}
		free[i].count--
	}
	return true
}

// rat is so many units as a rate.
func (f *Fabric) rat(units int64) *big.Rat {
	return new(big.Rat).Mul(f.unit, new(big.Rat).SetInt64(units))
}

// Unit is the largest rate of which every rate is a whole number of times, and so every capacity and every maximum flow.
func (f *Fabric) Unit() *big.Rat { return f.rat(1) }

func (f *Fabric) lookup(name string) (int32, error) {
	s, known := f.index[name]
	if !known {
		return 0, fmt.Errorf("topology: %w: switch %q", ErrUnknown, name)
	}
	return s, nil
}

// Radix is the ports of a switch as configured, by rate, the slowest first. It is not told from the cables.
func (f *Fabric) Radix(name string) ([]Ports, error) {
	s, err := f.lookup(name)
	if err != nil {
		return nil, err
	}
	if len(f.ports[s]) == 0 {
		return nil, fmt.Errorf("topology: the ports of switch %q: %w", name, ErrNotTold)
	}
	var out []Ports
	for _, p := range f.ports[s] {
		out = append(out, Ports{int(p.count), f.rat(p.rate), p.terminals})
	}
	return out, nil
}

// Tiers is the highest level. It needs the level of every switch.
func (f *Fabric) Tiers() (int, error) {
	if len(f.level) == 0 {
		return 0, fmt.Errorf("topology: no switch: %w", ErrNotTold)
	}
	if s := slices.Index(f.level, 0); s >= 0 {
		return 0, fmt.Errorf("topology: the level of switch %q: %w", f.names[s], ErrNotTold)
	}
	return slices.Max(f.level), nil
}

// levelled is why there is no up and down, or nil. Cables that are down count: a failure brings no figure into being.
func (f *Fabric) levelled() error {
	if s := slices.Index(f.level, 0); s >= 0 {
		return fmt.Errorf("topology: %w: switch %q has none", ErrLevels, f.names[s])
	}
	for _, l := range f.links {
		if f.level[l.a] == f.level[l.b] {
			return fmt.Errorf("topology: %w: a cable joins %q and %q of one level", ErrLevels, f.names[l.a], f.names[l.b])
		}
	}
	return nil
}

// Blocking is the blocking factor of a leaf, the rates of the terminals at it that are up over those of its cables up that are
// up. Below 1 it has more up than down. It does not see where the cables go: Flow and Throughput do. It needs the level of the
// leaf and of the switches that it is cabled to.
func (f *Fabric) Blocking(leaf string) (*big.Rat, error) {
	s, err := f.lookup(leaf)
	if err != nil {
		return nil, err
	}
	if f.level[s] != 1 {
		return nil, fmt.Errorf("topology: %w: switch %q is not told to be a leaf", ErrLevels, leaf)
	}
	var up int64
	for _, l := range f.links {
		if l.a != s && l.b != s {
			continue
		}
		if other := l.a + l.b - s; f.level[other] == 0 {
			return nil, fmt.Errorf("topology: %w: switch %q has none", ErrLevels, f.names[other])
		} else if f.level[other] > 1 && !l.down {
			up += l.rate
		}
	}
	if up == 0 {
		return nil, fmt.Errorf("topology: %w: switch %q", ErrNoUplink, leaf)
	}
	return big.NewRat(f.rate[s], up), nil
}

// Islands has the terminals that can reach each other by any way, the most first. What is cut off is all but the first
// island, unless the second is as large. A terminal whose own cable is down is one by itself.
func (f *Fabric) Islands() [][]string {
	set := union.New[int32](len(f.names))
	for _, t := range f.trunks {
		set.Join(t.a, t.b)
	}
	at := map[int32]int{}
	var islands [][]string
	for _, t := range f.terminals {
		i, known := at[set.Find(t.at)]
		if !known || t.down {
			i = len(islands)
			islands = append(islands, nil)
			if !t.down {
				at[set.Find(t.at)] = i
			}
		}
		islands[i] = append(islands[i], t.name)
	}
	slices.SortStableFunc(islands, func(a, b []string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a[0], b[0]))
	})
	return islands
}
