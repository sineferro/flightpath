// SPDX-License-Identifier: Apache-2.0

package cabling

import (
	"cmp"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/sineferro/flightpath/topology"
	"github.com/sineferro/flightpath/topology/dragonfly"
	"github.com/sineferro/flightpath/topology/rails"
)

// The bounds on what is made and read.
const (
	MaxRadix    = 1 << 10
	MaxHosts    = 1 << 16
	MaxAdapters = 64
	maxPlaces   = 1 << 17
	maxCables   = 1 << 21
	maxPods     = 1 << 7 // the radix up to which three tiers are looked for: the work grows with its third power
)

var (
	ErrBroken = errors.New("not a network")
	ErrAsk    = errors.New("no such network")
)

// The shapes. The second and the third are both read as a dragonfly.
const (
	FatTree    = "fat-tree"
	Classic    = "dragonfly"
	WithSpines = "dragonfly+"
)

// Ask is the few parameters of a network.
type Ask struct {
	Name     string // of the network, which is before those of its switches, so that no other has them. "" is none
	Shape    string // "" is FatTree
	Hosts    int
	Rails    int      // adapters of each host, each with a rail; 0 for adapters without rails
	Adapters int      // of each host, without rails; 0 is 1
	Radix    int      // the ports of every switch
	Planes   int      // 0 is 1
	OnLeaf   int      // rails that share a leaf; 0 is 1
	Group    int      // hosts whose rails share leaves, or as many as a leaf takes; 0 for the plan to choose
	Blocking *big.Rat // at most; nil is 1:1 for a fat-tree, and a balanced form for a dragonfly
}

func refuse(change, format string, a ...any) error {
	return fmt.Errorf("%w: "+format+": change %s", append(append([]any{ErrAsk}, a...), change)...)
}

// laid refuses a network of more cables than Read takes, before any is laid.
func laid(cables int64, change string) error {
	if cables > maxCables {
		return refuse(change, "%d cables are more than %d", cables, maxCables)
	}
	return nil
}

// Design is a network with what it was meant to be.
type Design struct {
	*Network
	Technology string   // of a lane, as topology.LaneRate has it
	Lanes      int      // of each cable
	Shape      string   // FatTree or Classic
	Blocking   *big.Rat // at most
	Throughput *big.Rat // the worst-case throughput at least
	Rails      int
	Tolerance  Tolerance
	AcceptedBy string // who has taken on that the network is not what it was meant to be, or why, as people wrote it
}

// Tolerance is how far a network may be from what it was meant to be before a check fails: nil and 0 for not at all.
type Tolerance struct {
	Blocking   *big.Rat // this blocking factor instead
	Throughput *big.Rat // this worst-case throughput instead
	Cables     int      // so many cables that do not fit
}

// Make plans the network that is asked for, and lays its cables. Of the trees of two tiers it is one with the fewest switches,
// if all leaves are cabled alike and each has as many cables to every spine. Of three tiers it is the one with the fewest among
// those with the largest groups that a leaf takes, and smaller groups can need fewer. Of dragonflies it is the one that is
// planned. Technology and Lanes are for the caller to add, as no cable depends on them.
func Make(a Ask) (*Design, error) {
	a.Shape, a.Planes, a.OnLeaf = cmp.Or(a.Shape, FatTree), cmp.Or(a.Planes, 1), cmp.Or(a.OnLeaf, 1)
	switch {
	case !slices.Contains([]string{FatTree, Classic, WithSpines}, a.Shape):
		return nil, refuse("shape", "%q is not %s, %s or %s", a.Shape, FatTree, Classic, WithSpines)
	case a.Hosts < 1 || a.Hosts > MaxHosts:
		return nil, refuse("hosts", "%d hosts are not within 1 to %d", a.Hosts, MaxHosts)
	case a.Radix < 3 || a.Radix > MaxRadix:
		return nil, refuse("radix", "switches with %d ports are not within 3 to %d", a.Radix, MaxRadix)
	case a.Planes < 1 || a.Planes > rails.MaxPlanes:
		return nil, refuse("planes", "%d planes are not within 1 to %d", a.Planes, rails.MaxPlanes)
	case a.Rails != 0 && a.Adapters != 0:
		return nil, refuse("rails or adapters", "every adapter has a rail, or none has")
	case a.Rails < 0 || a.Rails > MaxAdapters || a.Rails == 1:
		return nil, refuse("rails", "%d rails are not within 2 to %d, and one adapter makes none", a.Rails, MaxAdapters)
	case a.Adapters < 0 || a.Adapters > MaxAdapters:
		return nil, refuse("adapters", "%d adapters are not within 1 to %d", a.Adapters, MaxAdapters)
	case a.Blocking != nil && a.Blocking.Sign() <= 0:
		return nil, refuse("blocking", "a blocking factor is above 0")
	case a.Rails == 0 && (a.OnLeaf != 1 || a.Group != 0):
		return nil, refuse("rails", "what shares a leaf is said of rails, and there are none")
	case a.OnLeaf < 1 || a.Rails > 0 && (a.Rails%a.OnLeaf != 0 || a.OnLeaf == a.Rails):
		return nil, refuse("rails-on-leaf", "%d of %d rails on a leaf do not divide them, or are all", a.OnLeaf, a.Rails)
	case a.Group < 0 || a.Group > MaxHosts:
		return nil, refuse("group", "a group of %d hosts", a.Group)
	}
	plan := a.tree
	if a.Shape != FatTree {
		plan = a.dragonfly
	}
	d, err := plan()
	if err != nil {
		return nil, err
	}
	if a.Name != "" {
		d.call(a.Name + "-")
	}
	return d, nil
}

// call puts a text before the name of each switch.
func (n *Network) call(text string) {
	hosts := n.places()
	for i := range n.Switches {
		n.Switches[i].Name = text + n.Switches[i].Name
	}
	for i := range n.Cables {
		c := &n.Cables[i]
		if _, host := hosts[c.A.Name]; !host {
			c.A.Name = text + c.A.Name
		}
		c.B.Name = text + c.B.Name
	}
}

func (a Ask) tree() (*Design, error) {
	d := &Design{Shape: FatTree, Blocking: cmp.Or(a.Blocking, big.NewRat(1, 1)), Rails: a.Rails}
	w := rails.Want{Radix: a.Radix, Rails: a.Rails, Hosts: a.Hosts, Blocking: d.Blocking, OnLeaf: a.OnLeaf, Planes: a.Planes,
		Group: a.Group, Equal: true}
	places := a.Hosts * max(a.Adapters, 1)
	if a.Rails == 0 {
		if places <= a.Radix {
			d.Network = single(places, a.Radix, a.Planes)
			return d, d.gather(a.Hosts, a.Adapters)
		}
		if places > maxPlaces {
			return nil, refuse("hosts or adapters", "%d adapters are more than %d", places, maxPlaces)
		}
		w.Rails, w.Hosts = 1, places
	}
	p, err := rails.Two(w)
	if err == nil {
		if err := laid(int64(p.Cables), fewer(w)); err != nil {
			return nil, err
		}
		d.Network = Two(w, p)
	} else if errors.Is(err, rails.ErrNoRoom) {
		return nil, refuse("radix or blocking", "a leaf of %d ports has no room for a host at %s", a.Radix, Ratio(d.Blocking))
	} else if !errors.Is(err, rails.ErrTiers) {
		return nil, err
	} else if d.Network, err = three(w); err != nil {
		return nil, err
	}
	if a.Rails > 0 {
		return d, a.lone(d.Hosts)
	}
	return d, d.gather(a.Hosts, a.Adapters)
}

// lone refuses rails where each host is in a group of its own: no two hosts then show that their rails share leaves.
func (a Ask) lone(hosts []Host) error {
	change := "radix, blocking or rails-on-leaf"
	switch {
	case len(hosts) == 1:
		change = "hosts"
	case hosts[0].Group == hosts[1].Group:
		return nil
	case a.Group == 1:
		change = "group"
	}
	return refuse(change, "every host would be in a group of its own, and rails are shared by two hosts at least")
}

// three takes the pods with which three tiers have the fewest switches, and then the fewest cables, for the group that is told or
// the largest. It does not try smaller ones, which can need fewer switches.
func three(w rails.Want) (*Network, error) {
	if w.Blocking.Cmp(big.NewRat(1, 1)) != 0 {
		return nil, refuse("hosts, radix or blocking", "so many hosts need a third tier with %d ports a switch, which is "+
			"planned at 1:1 only", w.Radix)
	} else if w.Radix > maxPods {
		return nil, refuse("hosts", "so many hosts need a third tier, which is planned for up to %d ports a switch", maxPods)
	}
	w.Group, w.Equal = min(cmp.Or(w.Group, w.Radix), w.Radix/2/w.OnLeaf), false
	var best rails.Pods
	pod := 0
	for l := 1; 2*l <= w.Radix; l++ {
		p, err := rails.Three(w, l)
		if err == nil && (pod == 0 || cmp.Or(p.Switches-best.Switches, p.Cables-best.Cables) < 0) {
			best, pod = p, l
		}
	}
	if pod == 0 {
		return nil, refuse("hosts or radix", "so many hosts do not fit three tiers with %d ports a switch", w.Radix)
	}
	if err := laid(int64(best.Cables), fewer(w)); err != nil {
		return nil, err
	}
	return Three(w, pod, best), nil
}

// fewer is what to change for fewer cables.
func fewer(w rails.Want) string {
	if w.Rails == 1 {
		return "hosts, adapters or planes"
	}
	return "hosts, rails or planes"
}

// single has a switch for each plane.
func single(hosts, radix, planes int) *Network {
	n := &Network{}
	for x := range hosts {
		n.Hosts = append(n.Hosts, Host{Name: hostName(x)})
	}
	for q := range planes {
		n.Adapters = append(n.Adapters, rails.Label{Plane: q + 1})
		n.Switches = append(n.Switches, Switch{Name: leaf(q, planes, 0), Level: 1, Plane: q + 1, Hosts: radix, Ports: radix})
		for x, h := range n.Hosts {
			n.join(h.Name, q+1, leaf(q, planes, 0), x+1)
		}
	}
	return n
}

func (n *Network) places() map[string]int {
	at := map[string]int{}
	for i, h := range n.Hosts {
		at[h.Name] = i
	}
	return at
}

// gather makes hosts with several adapters of as many hosts with one, and leaves out those that nobody asked for. The second
// adapters come after the first ones of all hosts, so that those of a host are on several switches if
// there are more hosts than a switch has places.
func (d *Design) gather(hosts, adapters int) error {
	adapters = max(adapters, 1)
	planes, at := len(d.Adapters), d.places()
	d.Adapters, d.Hosts = slices.Repeat(d.Adapters, adapters), d.Hosts[:hosts]
	var cables []Cable
	for _, c := range d.Cables {
		if x, is := at[c.A.Name]; !is {
			cables = append(cables, c)
		} else if x < hosts*adapters {
			cables = append(cables, Cable{End{hostName(x % hosts), x/hosts*planes + c.A.Port}, c.B})
		}
	}
	d.Cables = cables
	return d.check()
}

func (a Ask) dragonfly() (*Design, error) {
	if a.Rails > 0 {
		return nil, refuse("rails", "a dragonfly has none, and its hosts have adapters")
	} else if a.Planes > 1 {
		return nil, refuse("planes", "a dragonfly is planned in one plane")
	}
	places := a.Hosts * max(a.Adapters, 1)
	plan, err := dragonfly.Plan(dragonfly.Want{Radix: a.Radix, Terminals: int64(places), Spines: a.Shape == WithSpines,
		Balanced: a.Blocking == nil, Blocking: a.Blocking})
	switch {
	case errors.Is(err, dragonfly.ErrNoDesign):
		return nil, refuse("hosts, radix or blocking", "no %s with %d ports a switch has places for %d adapters", a.Shape,
			a.Radix, places)
	case errors.Is(err, topology.ErrSize):
		return nil, refuse("radix", "a %s with %d ports a switch takes too long to plan", a.Shape, a.Radix)
	case err != nil:
		return nil, err
	case plan.Groups > dragonfly.MaxGroups || plan.Groups*(plan.Routers+plan.Spines) > topology.MaxSwitches:
		return nil, refuse("hosts", "%d groups are too many to be read back", plan.Groups)
	}
	f, err := plan.Figures()
	if err == nil {
		err = laid(int64(places)+f.Local+f.Global, "hosts or adapters")
	}
	if err != nil {
		return nil, err
	}
	n, err := Dragonfly(plan, a.Radix)
	if err != nil {
		return nil, err
	}
	d := &Design{Network: n, Shape: Classic, Blocking: a.Blocking}
	return d, d.gather(a.Hosts, a.Adapters)
}

// Ratio is a blocking factor as it is written: 2:1.
func Ratio(r *big.Rat) string { return r.Num().String() + ":" + r.Denom().String() }

// Worth is the figures of a design as the packages that judge a network read them from its cables, for the hosts that it has.
type Worth struct {
	Blocking   *big.Rat         // the worst of a leaf, or of a router in its group; nil for one switch
	Global     *big.Rat         // in a dragonfly, the worst of a group
	Throughput topology.Bracket // that of the worst plane; empty for fewer than two adapters
}

func (d *Design) Worth() (w Worth, err error) {
	one := big.NewRat(1, 1)
	if d.Shape == Classic {
		f, err := dragonfly.Read(d.Plane(1, one), d.Groups())
		if err != nil {
			return w, err
		}
		b, err := f.Blocking()
		if err != nil {
			return w, err
		}
		t, err := f.Throughput()
		return Worth{b.Local, b.Global, t.Bracket}, but(err, topology.ErrNoTerminals)
	}
	for q := range d.planes() {
		f, err := topology.New(d.Plane(q+1, one))
		if err != nil {
			return w, err
		}
		for _, s := range d.Switches {
			if s.Level != 1 || s.Plane != q+1 {
				continue
			}
			b, err := f.Blocking(s.Name)
			if err = but(err, topology.ErrNoUplink); err != nil {
				return w, err
			}
			if b != nil && (w.Blocking == nil || b.Cmp(w.Blocking) > 0) {
				w.Blocking = b
			}
		}
		t, err := f.Throughput(topology.UpDown)
		if err = but(err, topology.ErrNoTerminals); err != nil {
			return w, err
		}
		if t.High != nil && (w.Throughput.High == nil || t.High.Cmp(w.Throughput.High) < 0) {
			w.Throughput = t.Bracket
		}
	}
	return w, nil
}

// but is no error for one that says that there is no such figure.
func but(err, none error) error {
	if errors.Is(err, none) {
		return nil
	}
	return err
}
