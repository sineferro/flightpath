// SPDX-License-Identifier: Apache-2.0

// Package routes works out what the forwarding tables of a network make of its cables: the way of each pair, the load of each
// cable under the patterns of MPI and RDMA, max-min fair rates, effective bisection bandwidth, and whether the ways can
// deadlock. Loads are fluid and steady, and arithmetic is exact. docs/math/routes.md has the model and the sources.
package routes

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"math/big"
	"slices"
	"sync"

	"github.com/sineferro/flightpath/topology"
)

const (
	MaxSwitches = 1 << 14
	MaxLID      = 0xBFFF // the last that is not multicast
	NoPort      = 255    // in a table: the switch drops the packet

	maxPort = 254
	maxLMC  = 7
)

// The bounds on the work of one call, some seconds. Tests lower them.
var (
	maxWork   = 1 << 30 // cables passed
	maxPassed = 1 << 26 // cables passed by the flows of one filling, which are all kept
	maxDigits = 1 << 12 // bits of a denominator
	maxSearch = 1 << 28 // dependencies looked at for a shorter cycle
)

var (
	ErrInput   = errors.New("not a network")
	ErrSize    = errors.New("too large")
	ErrNoWay   = errors.New("the tables give no way")
	ErrNotTold = errors.New("not told")
)

// Parts is a network as its subnet manager left it: one subnet, as each numbers its LIDs by itself. Without SL all traffic has
// service level 0. It says false for a pair that it does not know.
type Parts struct {
	Switches  []Switch
	Terminals []Terminal
	Cables    []Cable
	SL        func(slid, dlid uint16) (sl uint8, known bool)
}

// Switch has its forwarding table and, where one was set, its SL2VL table by port in and port out. A row that is used and missing
// is ErrNotTold.
type Switch struct {
	Name, Description string
	Level             int // as the package topology has it, 0 for not told
	LID               uint16
	Table             []uint8 // the port out for each LID, NoPort or beyond the end for none
	Lanes             map[[2]uint8][16]uint8
}

// Terminal is one port of an adapter. It has 2^LMC LIDs from its first one on, and one cable.
type Terminal struct {
	Name, Description string
	LID               uint16
	LMC               uint8
}

// End is a port of a switch, or a terminal, whose number is only passed on.
type End struct {
	Node string
	Port int
}

// Cable carries its rate each way at once.
type Cable struct {
	A, B End
	Rate *big.Rat
}

// Channel is one direction of a cable.
type Channel struct{ From, To End }

// Network is parts read and checked. It does not change.
//
// Channel c < len(terminals) leads from terminal c to its switch; that from port p of switch s is first[s]+p.
type Network struct {
	switches  []Switch
	terminals []Terminal
	sl        func(slid, dlid uint16) (uint8, bool)
	index     map[string]int32 // a switch, or ^ a terminal
	owner     []int32          // the terminal of each LID, or -1
	first     []int32
	to        []int32 // where each channel leads: a switch, ^ a terminal, or nowhere
	from, end []End
	rate      []int32 // of each channel, in rates
	rates     []*big.Rat
	ideal     func() *big.Rat // worked out once, and only if it is asked for
}

const nowhere = -1 << 31

// New checks the parts. Tables may say anything: Faults tells what is wrong with them.
func New(p Parts) (*Network, error) {
	if len(p.Switches) > MaxSwitches || len(p.Terminals) > MaxLID {
		return nil, fmt.Errorf("routes: %w: at most %d switches and %d terminals", ErrSize, MaxSwitches, MaxLID)
	}
	n := &Network{switches: p.Switches, terminals: p.Terminals, sl: p.SL, index: map[string]int32{},
		owner: slices.Repeat([]int32{-1}, MaxLID+1)}
	name := func(s string, i int) error {
		if _, twice := n.index[s]; twice || s == "" {
			return fmt.Errorf("routes: %w: %q is no name of its own", ErrInput, s)
		}
		n.index[s] = int32(i) // #nosec G115 -- the bounds above
		return nil
	}
	holder := map[int]string{}
	hold := func(lid int, name string) error {
		if other, twice := holder[lid]; twice {
			return fmt.Errorf("routes: %w: LID %d is at %q and %q; each subnet needs a Network of its own",
				ErrInput, lid, other, name)
		}
		holder[lid] = name
		return nil
	}
	for i, t := range p.Terminals {
		if err := name(t.Name, ^i); err != nil {
			return nil, err
		}
		last := int(t.LID) + 1<<min(t.LMC, maxLMC) - 1
		if t.LID == 0 || t.LMC > maxLMC || last > MaxLID {
			return nil, fmt.Errorf("routes: %w: the LIDs of %q", ErrInput, t.Name)
		}
		for lid := int(t.LID); lid <= last; lid++ {
			if err := hold(lid, t.Name); err != nil {
				return nil, err
			}
			n.owner[lid] = int32(i) // #nosec G115 -- MaxLID
		}
	}
	ports := make([]int, len(p.Switches))
	for i, s := range p.Switches {
		if err := name(s.Name, i); err != nil {
			return nil, err
		}
		if s.LID > MaxLID {
			return nil, fmt.Errorf("routes: %w: the LID of %q", ErrInput, s.Name)
		}
		if s.LID > 0 {
			if err := hold(int(s.LID), s.Name); err != nil {
				return nil, err
			}
		}
	}
	for _, c := range p.Cables {
		for _, e := range []End{c.A, c.B} {
			at, known := n.index[e.Node]
			if !known || at >= 0 && (e.Port < 1 || e.Port > maxPort) {
				return nil, fmt.Errorf("routes: %w: a cable at %q port %d", ErrInput, e.Node, e.Port)
			}
			if at >= 0 {
				ports[at] = max(ports[at], e.Port)
			}
		}
	}
	channels := int32(len(p.Terminals)) // #nosec G115 -- MaxLID
	for _, last := range ports {
		n.first = append(n.first, channels)
		channels += int32(last) + 1 // #nosec G115 -- maxPort
	}
	n.to = slices.Repeat([]int32{nowhere}, int(channels))
	n.from, n.end, n.rate = make([]End, channels), make([]End, channels), make([]int32, channels)
	known := map[string]int32{}
	for _, c := range p.Cables {
		if c.Rate == nil || c.Rate.Sign() <= 0 {
			return nil, fmt.Errorf("routes: %w: a rate that is not above 0", ErrInput)
		}
		key := c.Rate.RatString()
		rate, have := known[key]
		if !have {
			rate = int32(len(n.rates)) // #nosec G115 -- no more than channels
			known[key], n.rates = rate, append(n.rates, c.Rate)
		}
		a, b := n.index[c.A.Node], n.index[c.B.Node]
		if a < 0 && b < 0 {
			return nil, fmt.Errorf("routes: %w: %q is cabled to a terminal", ErrInput, c.A.Node)
		}
		if a == b {
			return nil, fmt.Errorf("routes: %w: a cable from %q to itself", ErrInput, c.A.Node)
		}
		for _, d := range []struct {
			from, to End
			lead     int32
		}{{c.A, c.B, b}, {c.B, c.A, a}} {
			i := n.channel(d.from)
			if n.to[i] != nowhere {
				return nil, fmt.Errorf("routes: %w: %q port %d has two cables", ErrInput, d.from.Node, d.from.Port)
			}
			n.to[i], n.from[i], n.end[i], n.rate[i] = d.lead, d.from, d.to, rate
		}
	}
	for i, t := range p.Terminals {
		if n.to[i] == nowhere {
			return nil, fmt.Errorf("routes: %w: %q has no cable", ErrInput, t.Name)
		}
	}
	n.ideal = sync.OnceValue(n.leastOfAny)
	return n, nil
}

// channel is that out of a port that exists.
func (n *Network) channel(e End) int32 {
	at := n.index[e.Node]
	if at < 0 {
		return ^at
	}
	return n.first[at] + int32(e.Port) // #nosec G115 -- maxPort
}

func (n *Network) named(c int32) Channel { return Channel{n.from[c], n.end[c]} }

// atTerminal is whether one end of a channel is a terminal.
func (n *Network) atTerminal(c int32) bool { return n.to[c] < 0 || int(c) < len(n.terminals) }

// Why is a fixed word for what is wrong with a way.
type Why string

const (
	Unreachable Why = "unreachable" // no entry for the LID
	DeadEnd     Why = "dead-end"    // no cable at the port
	Astray      Why = "astray"      // the port leads to another terminal, or to the switch itself
	Loop        Why = "loop"
	Detour      Why = "detour" // longer than the shortest way
)

// next is the channel out of switch s towards a LID, or -1 and why there is none, with the port.
func (n *Network) next(s int32, lid uint16) (c int32, port int, why Why) {
	table := n.switches[s].Table
	if int(lid) >= len(table) || table[lid] == NoPort {
		return -1, NoPort, Unreachable
	}
	port = int(table[lid])
	if port == 0 {
		return -1, port, Astray
	}
	c = n.first[s] + int32(port)                                                                     // #nosec G115 -- maxPort
	if s+1 < int32(len(n.first)) && c >= n.first[s+1] || int(c) >= len(n.to) || n.to[c] == nowhere { // #nosec G115 -- MaxSwitches
		return -1, port, DeadEnd
	}
	if n.to[c] < 0 && n.to[c] != ^n.owner[lid] {
		return -1, port, Astray
	}
	return c, port, ""
}

// walk adds the channels from switch s to a LID, and says where it ends if not there. In a loop it stops after a round at most
// (Brent's method).
func (n *Network) walk(way []int32, s int32, lid uint16) ([]int32, End, Why) {
	anchor, steps, most := s, 0, 1
	for {
		c, port, why := n.next(s, lid)
		if why != "" {
			return way, End{n.switches[s].Name, port}, why
		}
		way = append(way, c)
		before := s
		if s = n.to[c]; s < 0 {
			return way, End{}, ""
		}
		if s == anchor {
			return way, End{n.switches[before].Name, port}, Loop
		}
		if steps++; steps == most {
			anchor, steps, most = s, 0, 2*most
		}
	}
}

// Flow is steady traffic from one terminal to another, by their places in Parts.Terminals, on the way of the LID with number
// Path of the 2^LMC that the receiver has.
type Flow struct{ From, To, Path int }

func (n *Network) lay(way []int32, f Flow) ([]int32, error) {
	if min(f.From, f.To, f.Path) < 0 || max(f.From, f.To) >= len(n.terminals) || f.From == f.To ||
		f.Path >= 1<<n.terminals[f.To].LMC {
		return nil, fmt.Errorf("routes: %w: a flow from terminal %d to %d on path %d", ErrInput, f.From, f.To, f.Path)
	}
	lid := n.terminals[f.To].LID + uint16(f.Path)                         // #nosec G115 -- within 2^LMC
	way, at, why := n.walk(append(way, int32(f.From)), n.to[f.From], lid) // #nosec G115 -- a terminal
	if why != "" {
		return nil, fmt.Errorf("routes: %w: %q to %q: %s, at %q port %d",
			ErrNoWay, n.terminals[f.From].Name, n.terminals[f.To].Name, why, at.Node, at.Port)
	}
	return way, nil
}

// Way is the channels that a flow takes, from the sender's cable to the receiver's.
func (n *Network) Way(f Flow) (way []Channel, err error) {
	all, err := n.lay(nil, f)
	for _, c := range all {
		way = append(way, n.named(c))
	}
	return way, err
}

// Fault is a way that does not arrive, or not as shortly as cables allow, for the terminals of one switch to one LID.
type Fault struct {
	From      string // the switch
	Terminals int    // how many of its terminals have this way
	To        string
	LID       uint16
	Why       Why
	At        End // where it goes wrong: for a loop a port in it, for a longer way the first that leads no nearer
	Switches  int // on the way, for a longer one
	Least     int // on the shortest way by the cables, 0 for none
}

// Faults looks at every pair of terminals and every LID.
func (n *Network) Faults() iter.Seq[Fault] {
	return func(yield func(Fault) bool) {
		at := make([][]int32, len(n.switches)) // the terminals of each switch
		for t := range n.terminals {
			at[n.to[t]] = append(at[n.to[t]], int32(t)) // #nosec G115 -- MaxLID
		}
		into := make([][]int32, len(n.switches)) // the switches that each is cabled to
		for c := len(n.terminals); c < len(n.to); c++ {
			if s := n.to[c]; s >= 0 {
				into[s] = append(into[s], n.index[n.from[c].Node])
			}
		}
		var way []int32
		for d, receivers := range at {
			if len(receivers) == 0 {
				continue
			}
			least := nearness(into, int32(d)) // #nosec G115 -- MaxSwitches
			for _, t := range receivers {
				to := n.terminals[t]
				for lid := to.LID; lid < to.LID+1<<to.LMC; lid++ {
					for s, senders := range at {
						f := Fault{From: n.switches[s].Name, Terminals: len(senders), To: to.Name, LID: lid, Least: least[s]}
						if s == d {
							f.Terminals--
						}
						if f.Terminals < 1 {
							continue
						}
						way, f.At, f.Why = n.walk(way[:0], int32(s), lid) // #nosec G115 -- MaxSwitches
						if f.Why == "" && len(way) > f.Least {
							f.Why, f.Switches = Detour, len(way)
							i := slices.IndexFunc(way, func(c int32) bool {
								return n.to[c] < 0 || least[n.to[c]] >= least[n.index[n.from[c].Node]]
							})
							f.At = n.from[way[i]]
						}
						if f.Why != "" && !yield(f) {
							return
						}
					}
				}
			}
		}
	}
}

// nearness is how many switches are on the shortest way from each to one, both counted, and 0 for no way.
func nearness(into [][]int32, one int32) []int {
	near, queue := make([]int, len(into)), []int32{one}
	near[one] = 1
	for ; len(queue) > 0; queue = queue[1:] {
		for _, s := range into[queue[0]] {
			if near[s] == 0 {
				near[s] = near[queue[0]] + 1
				queue = append(queue, s)
			}
		}
	}
	return near
}

// Fabric is the same network for the package topology, with these terminals up, or all of them for none given.
func (n *Network) Fabric(terminals ...int) (*topology.Fabric, error) {
	var p topology.Parts
	for _, s := range n.switches {
		p.Switches = append(p.Switches, topology.Switch{Name: s.Name, Level: s.Level})
	}
	for i, t := range n.terminals {
		p.Terminals = append(p.Terminals, topology.Terminal{Name: t.Name, Switch: n.switches[n.to[i]].Name,
			Rate: n.rates[n.rate[i]], Down: len(terminals) > 0})
	}
	for _, t := range terminals {
		if t < 0 || t >= len(p.Terminals) {
			return nil, fmt.Errorf("routes: %w: terminal %d", ErrInput, t)
		}
		p.Terminals[t].Down = false
	}
	for c := len(n.terminals); c < len(n.to); c++ {
		a, b := n.from[c], n.end[c]
		if n.to[c] >= 0 && cmp.Or(cmp.Compare(a.Node, b.Node), cmp.Compare(a.Port, b.Port)) < 0 {
			p.Links = append(p.Links, topology.Link{A: a.Node, B: b.Node, Rate: n.rates[n.rate[c]]})
		}
	}
	return topology.New(p)
}
