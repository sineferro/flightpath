// SPDX-License-Identifier: Apache-2.0

package report

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/cabling"
)

// RailOnly is a shape beside those of a file: leaves that share no rail have no way between them.
const RailOnly = "rail-only"

// Told is a network port by port. A key is where a file has what is told, so that a report can say which one is missing.
type Told struct {
	Name, Technology string
	Want             Want
	AcceptedBy       string // who has taken on that it is not what is wanted, or why, "" for nobody
	Now              bool   // whether it is told as it is now, and not as a file has it
	Needs            string // a key that is missing, without which nothing can be said, or ""
	Hosts            []Host
	Switches         []Switch
	Cables           []Link
}

// Want is what a network is meant to be, as far as that is told.
type Want struct {
	Shape      string   // cabling.FatTree, cabling.Classic, RailOnly, or ""
	Blocking   *big.Rat // at most
	Throughput *big.Rat // the worst-case throughput at least
	Rails      int
	Tolerance  cabling.Tolerance
}

// Host has adapters.
type Host struct {
	Name, Key string
	Group     string // the hosts whose rails share leaves, "" for not told
	Ports     []Adapter
}

// Adapter is a port of one.
type Adapter struct {
	Port
	Rail  int // from 1, 0 for not told, or NoRail
	Plane int // from 1
}

// NoRail is the rail of an adapter that is told to be in none, as those for storage.
const NoRail = -1

// Switch passes traffic on between all its ports.
type Switch struct {
	Name, Key string
	Level     int    // 1 for a leaf, 0 for not told
	Group     string // of a dragonfly, "" for not told
	Down      bool
	Ports     []SwitchPort
}

type SwitchPort struct {
	Port
	Joins Joins
}

// Joins is what a switch's port is meant for.
type Joins string

// What a port joins. Any is for not told.
const (
	Hosts    Joins = "hosts"
	Switches Joins = "switches"
	Any      Joins = "any"
)

// Port has a name that no other of the network has.
type Port struct {
	Name, Key  string
	Technology string // of a lane
	Lanes      int
}

// Link is a cable by the names of its two ports. One of them may be no port of the network.
type Link struct {
	Cable
	Down string // why it is, or ""
}

// Cabled tells what the file of a network has.
func Cabled(name string, d *cabling.Design) Told {
	t := Told{Name: name, Technology: d.Technology, AcceptedBy: d.AcceptedBy,
		Want: Want{Shape: d.Shape, Blocking: d.Blocking, Throughput: d.Throughput, Rails: d.Rails,
			Tolerance: d.Tolerance}}
	names := d.PortNames()
	text := func(e cabling.End) string { return e.Name + "/" + names(e) }
	port := func(of string, i int, key string) Port {
		return Port{text(cabling.End{Name: of, Port: i + 1}), key, d.Technology, d.Lanes}
	}
	for _, h := range d.Hosts {
		host := Host{Name: h.Name, Key: "hosts." + h.Name, Group: h.Group}
		for i, l := range d.Adapters {
			host.Ports = append(host.Ports, Adapter{port(h.Name, i, fmt.Sprintf("adapters.%d", i+1)), l.Rail, l.Plane})
		}
		t.Hosts = append(t.Hosts, host)
	}
	for _, s := range d.Switches {
		key := "switches." + s.Name
		w := Switch{Name: s.Name, Key: key, Level: s.Level, Group: s.Group}
		for i := range s.Ports {
			joins := Hosts
			if i >= s.Hosts {
				joins = Switches
			}
			w.Ports = append(w.Ports, SwitchPort{port(s.Name, i, key), joins})
		}
		t.Switches = append(t.Switches, w)
	}
	for _, c := range d.Cables {
		t.Cables = append(t.Cables, Link{Cable: Cable{text(c.A), text(c.B)}})
	}
	return t
}

// lane is what a lane carries each way in Gb/s. NVLink's is no data rate that is published, so its lanes are counted.
func lane(technology string) (*big.Rat, error) {
	if technology == cabling.NVLink {
		return big.NewRat(1, 1), nil
	}
	return topology.LaneRate(technology)
}

// net is one network on its way into a report.
type net struct {
	Network
	told   Told
	dead   map[string]bool // switches
	parts  topology.Parts
	full   []topology.Terminal   // one on each port for hosts that no switch is cabled to
	taken  map[string]bool       // the ports that a switch is cabled to
	cabled map[string]bool       // the ports with a cable
	groups map[string]string     // of switches
	cables map[[2]string][]Cable // between two switches, by their names in order
	placed []topology.Link       // the cables that are at ports for them, of those between switches
	stray  int                   // those that are not, and those that join no two switches
	astray int                   // the cables of hosts that are at a wrong switch or port
	rates  map[lanes]*big.Rat
	ports  map[string]port
	idle   string // the first host without a cable
	level  string // the key by which the first level would be told that is not, and so of a switch's group
	group  string
	apart  Uncovered
}

type lanes struct {
	count      int
	technology string
}

// port is one of a switch, or of a host where that is nil.
type port struct {
	Port
	of    *Switch
	joins Joins
}

// Of reports what a network is worth. The error is for a technology that is not known, and for what the packages of the figures
// refuse.
func Of(t Told) (*Network, error) {
	n, err := netOf(t)
	if err != nil {
		return nil, err
	}
	if err := n.report(); err != nil {
		return nil, err
	}
	return &n.Network, nil
}

func netOf(t Told) (*net, error) {
	family, err := cabling.Family(t.Technology)
	if err != nil {
		return nil, err
	}
	n := &net{Network: Network{Name: t.Name, Family: family, Technology: t.Technology, Unit: "Gb/s", Now: t.Now,
		Without: notTold(t.Needs), AcceptedBy: t.AcceptedBy}, told: t, dead: map[string]bool{}, taken: map[string]bool{},
		cabled: map[string]bool{}, groups: map[string]string{}, cables: map[[2]string][]Cable{}, rates: map[lanes]*big.Rat{},
		ports: map[string]port{}}
	if family == cabling.NVLink {
		n.Unit = "lanes"
	}
	return n, n.read()
}

func (n *net) read() error {
	for _, h := range n.told.Hosts {
		for _, p := range h.Ports {
			if err := n.port(port{Port: p.Port}); err != nil {
				return err
			}
		}
	}
	for i, s := range n.told.Switches {
		for _, p := range s.Ports {
			if err := n.port(port{p.Port, &n.told.Switches[i], p.Joins}); err != nil {
				return err
			}
		}
	}
	for _, c := range n.told.Cables {
		n.cable(c)
	}
	for _, h := range n.told.Hosts {
		n.attached(h)
	}
	for _, s := range n.told.Switches {
		n.passing(s)
	}
	if n.Switches == 0 {
		n.Without = Without{None: NoSwitch}
	}
	if len(n.groups) == 0 {
		n.groups = nil
	}
	slices.SortStableFunc(n.parts.Switches, func(a, b topology.Switch) int { return a.Level - b.Level })
	for _, s := range n.parts.Switches {
		if i := slices.IndexFunc(n.Radix, func(r Radix) bool { return slices.Equal(r.Ports, s.Ports) }); i >= 0 {
			n.Radix[i].Switches = append(n.Radix[i].Switches, s.Name)
		} else {
			n.Radix = append(n.Radix, Radix{s.Ports, []string{s.Name}})
		}
	}
	return nil
}

func (n *net) port(p port) error {
	n.ports[p.Name] = p
	key := lanes{p.Lanes, p.Technology}
	if n.rates[key] == nil {
		r, err := lane(p.Technology)
		if err != nil {
			return err
		}
		n.rates[key] = r.Mul(r, big.NewRat(int64(key.count), 1))
	}
	return nil
}

// rate is one number for all ports that are alike, so that these can be compared by it.
func (n *net) rate(p Port) *big.Rat { return n.rates[lanes{p.Lanes, p.Technology}] }

func (n *net) attached(h Host) {
	n.Hosts++
	var free []string
	for _, p := range h.Ports {
		if !n.cabled[p.Name] {
			free = append(free, p.Name)
		}
	}
	if len(free) == len(h.Ports) {
		free, n.idle = []string{h.Name}, cmp.Or(n.idle, h.Name)
	}
	n.NoCable = append(n.NoCable, free...)
}

func (n *net) passing(s Switch) {
	var ports []topology.Ports
	either, forHosts := "", false
	for _, p := range s.Ports {
		one := topology.Ports{Count: 1, Rate: n.rate(p.Port), Terminals: p.Joins == Hosts}
		alike := func(q topology.Ports) bool { return q.Rate == one.Rate && q.Terminals == one.Terminals }
		if i := slices.IndexFunc(ports, alike); i >= 0 {
			ports[i].Count++
		} else {
			ports = append(ports, one)
		}
		if forHosts = forHosts || one.Terminals; p.Joins == Any {
			either = cmp.Or(either, p.Key)
		}
		if one.Terminals && s.Level < 2 && !n.taken[p.Name] {
			n.full = append(n.full, topology.Terminal{Name: p.Name, Switch: s.Name, Rate: one.Rate})
		}
	}
	n.Switches++
	n.dead[s.Name] = s.Down
	n.parts.Switches = append(n.parts.Switches, topology.Switch{Name: s.Name, Level: s.Level, Ports: ports})
	if s.Group != "" {
		n.groups[s.Name] = s.Group
	} else {
		n.group = cmp.Or(n.group, s.Key+".group")
	}
	if s.Level == 0 {
		n.level = cmp.Or(n.level, s.Key+".level")
	}
	if either != "" && s.Level < 2 && !forHosts {
		n.NoFull = cmp.Or(n.NoFull, either+".joins")
	}
}

func (n *net) cable(c Link) {
	a, okA := n.ports[c.A]
	b, okB := n.ports[c.B]
	if !okA && !okB {
		return
	}
	n.Cables++
	n.cabled[c.A], n.cabled[c.B] = true, true
	if c.Down != "" {
		n.Down = append(n.Down, Down{c.Cable, c.Down})
	}
	wrong := func(why topology.Why) {
		n.stray++
		n.Misfits = append(n.Misfits, Misfit{topology.Misfit{Why: why}, []Cable{c.Cable}})
	}
	if !okA || !okB {
		wrong(outside)
		return
	}
	if a.of == nil { // the switch, if there is one, comes first
		a, b = b, a
	}
	stray, rate, other := n.stray, n.rate(a.Port), n.rate(b.Port)
	if other.Cmp(rate) < 0 {
		rate = other
	}
	switch {
	case a.of == nil:
		wrong(noSwitch)
		return
	case b.of == nil:
		n.parts.Terminals = append(n.parts.Terminals, topology.Terminal{Name: b.Name, Switch: a.of.Name, Rate: rate,
			Down: c.Down != ""})
		if a.joins == Switches {
			n.Misfits = append(n.Misfits, Misfit{topology.Misfit{Why: hostAtSwitches}, []Cable{c.Cable}})
		}
		if a.joins == Switches || a.of.Level > 1 {
			n.astray++
		}
		return
	case a.of == b.of:
		wrong(toItself)
		return
	case a.joins == Hosts || b.joins == Hosts:
		wrong(switchAtHosts)
	case n.told.Want.Shape != cabling.Classic && a.of.Level > 0 && a.of.Level == b.of.Level:
		wrong(oneLevel)
	}
	x, y := a.of.Name, b.of.Name
	n.parts.Links = append(n.parts.Links, topology.Link{A: x, B: y, Rate: rate, Down: c.Down != ""})
	if stray == n.stray {
		n.placed = append(n.placed, n.parts.Links[len(n.parts.Links)-1])
	}
	n.taken[a.Name], n.taken[b.Name] = true, true
	n.cables[pair(x, y)] = append(n.cables[pair(x, y)], c.Cable)
}

func pair(a, b string) [2]string { return [2]string{min(a, b), max(a, b)} }
