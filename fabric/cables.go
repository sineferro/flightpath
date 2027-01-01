// SPDX-License-Identifier: Apache-2.0

package fabric

import (
	"errors"
	"maps"
	"slices"
	"sync"
	"time"
)

// Cables is a Source that has the cables and the power itself, for who has no other place for them. Each act is done at once
// and whole, or refused with one of the errors here. A repeat changes nothing, and tells nobody. It is safe for concurrent use.
type Cables struct {
	board *Board

	mu    sync.Mutex
	links []Link // Up is whether a cable is in
	power map[string]Enclosure
	parts []*part
}

// Why an act on Cables is refused.
var (
	ErrNoCable     = errors.New("fabric: no cable is meant for this port")
	ErrNoEnclosure = errors.New("fabric: no cable is meant for this enclosure")
	ErrTaken       = errors.New("fabric: the port has another plug")
	ErrQuality     = errors.New("fabric: a loss is from 0 to 1, and a delay is not negative")
	ErrOther       = errors.New("fabric: these are other cables or enclosures")
)

// NewCables has these cables, for good, and power everywhere. Up of each is whether it is in.
func NewCables(links []Link) (*Cables, error) {
	c := &Cables{power: map[string]Enclosure{}}
	for _, l := range links {
		for _, e := range []End{l.A, l.B} {
			c.power[e.Enclosure] = Enclosure{Powered: true}
		}
	}
	if err := c.check(links); err != nil {
		return nil, err
	}
	c.links = slices.Clone(links)
	c.board = NewBoard(c.now())
	return c, nil
}

// State is a Source's. A cable is up while it is in, the enclosures where its plugs are have power, and it is not Misplaced.
func (c *Cables) State() (State, <-chan struct{}) { return c.board.State() }

// Part is a Source of some of the cables, those that of takes by the link as it was made, with the enclosures that their plugs
// are at and are meant for. Its state is another only when one of these is, so that what runs over it is not told of others.
//
// Has says which ports are those of the part's switches, by which several parts are several networks. A cable whose plug is moved
// to a port of another part's is gone from its own: it is not up, and has no To there. The other has it in Strays. Follows says
// whether a cable whose plug is moved within the part is up all the same, as in an Ethernet.
func (c *Cables) Part(of func(Link) bool, has func(End) bool, follows bool) Source {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := &part{has: has, follows: follows}
	for i, l := range c.links {
		if of(l) {
			p.links = append(p.links, i)
		}
	}
	c.parts = append(c.parts, p)
	p.Board = NewBoard(State{})
	c.changed() // the ports of this part may be where a plug of another already is
	return p
}

type part struct {
	*Board
	links []int // by their place in Cables
	has   func(End) bool
	shown State // Cables.mu is held

	follows bool
}

// elsewhere says whether the plug of a link is in a port of another part's than p. It requires c.mu.
func (c *Cables) elsewhere(p *part, l Link) bool {
	return l.Moved() && !p.has(l.To) && slices.ContainsFunc(c.parts, func(other *part) bool { return other.has(l.To) })
}

// Misplaced says whether the plug of a cable is moved to where no network has the cable up: to another part's port, or to any
// where its own does not follow it.
func (c *Cables) Misplaced(l Link) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.misplaced(slices.IndexFunc(c.links, func(o Link) bool { return o.A == l.A }), l)
}

// misplaced is of the cable at a place. It requires c.mu.
func (c *Cables) misplaced(at int, l Link) bool {
	return l.Moved() && slices.ContainsFunc(c.parts, func(p *part) bool {
		return slices.Contains(p.links, at) && (!p.follows || c.elsewhere(p, l))
	})
}

// show is the state of a part. It requires c.mu.
func (c *Cables) show(p *part, all State) State {
	s := State{Links: make([]Link, len(p.links)), Enclosures: map[string]Enclosure{}}
	for i, at := range p.links {
		l := all.Links[at]
		if c.elsewhere(p, l) {
			l.To = End{}
		}
		s.Links[i] = l
		for _, name := range []string{l.A.Enclosure, l.B.Enclosure, l.To.Enclosure} {
			if e, there := all.Enclosures[name]; there {
				s.Enclosures[name] = e
			}
		}
	}
	for at, l := range all.Links {
		if l.Moved() && p.has(l.To) && !slices.Contains(p.links, at) {
			s.Strays = append(s.Strays, l)
		}
	}
	return s
}

// changed requires c.mu. The parts have the state before an act returns, as the whole has it.
func (c *Cables) changed() {
	all := c.now()
	c.board.Set(all)
	c.tell(all)
}

// tell requires c.mu.
func (c *Cables) tell(all State) {
	for _, p := range c.parts {
		if is := c.show(p, all); !slices.Equal(is.Links, p.shown.Links) || !slices.Equal(is.Strays, p.shown.Strays) ||
			!maps.Equal(is.Enclosures, p.shown.Enclosures) {
			p.shown = is
			p.Set(is)
		}
	}
}

// Plug has the cable of a port be in, or out.
func (c *Cables) Plug(at End, in bool) error {
	return c.change(at, func(l *Link) { l.Up = in })
}

// Move has the plug of the cable's B be in another port, of an enclosure that has cables. Its own port has it back.
func (c *Cables) Move(at, to End) error {
	return c.change(at, func(l *Link) {
		if l.To = to; to == l.B {
			l.To = End{}
		}
	})
}

// Impair has the cable lose a part of what goes over it, and delay the rest, each way. Two zeros have it whole.
func (c *Cables) Impair(at End, loss float64, delay time.Duration) error {
	return c.change(at, func(l *Link) { l.Loss, l.Delay = loss, delay })
}

// Power has an enclosure have power, or none. With new power it is in another Run.
func (c *Cables) Power(enclosure string, on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, there := c.power[enclosure]
	if !there {
		return ErrNoEnclosure
	}
	if e.Powered == on {
		return nil
	}
	if e.Powered = on; on {
		e.Run.Life++
	}
	c.power[enclosure] = e
	c.changed()
	return nil
}

// Set has it all be as a state of the same cables and enclosures says, with the lives of that. Up of a link there is as in State,
// so a cable of an end without power, or that is Misplaced, counts as in, but for those that out names by either end, which are
// out whatever Up says.
func (c *Cables) Set(s State, out ...End) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(s.Links) != len(c.links) || len(s.Enclosures) != len(c.power) {
		return ErrOther
	}
	for name := range s.Enclosures {
		if _, there := c.power[name]; !there {
			return ErrOther
		}
	}
	given := map[[2]End]Link{}
	for _, l := range s.Links {
		given[[2]End{l.A, l.B}] = l
	}
	links := slices.Clone(c.links)
	for i, had := range links {
		l, there := given[[2]End{had.A, had.B}]
		if !there {
			return ErrOther
		}
		if l.To == l.B {
			l.To = End{}
		}
		for _, e := range l.plugs() {
			of, there := s.Enclosures[e.Enclosure]
			if !there {
				return ErrNoEnclosure
			}
			l.Up = l.Up || !of.Powered
		}
		l.Up = (l.Up || c.misplaced(i, l)) && !slices.Contains(out, l.A) && !slices.Contains(out, l.B)
		links[i] = l
	}
	if err := c.check(links); err != nil {
		return err
	}
	if slices.Equal(c.links, links) && maps.Equal(c.power, s.Enclosures) {
		return nil
	}
	c.links, c.power = links, maps.Clone(s.Enclosures)
	c.changed()
	return nil
}

// Saved is all that Cables has. Up of a link is whether it is in, which tells one that is out from one without power.
type Saved struct {
	Links []Link
	Power map[string]bool // of every enclosure
}

// Save is what it has, at one instant.
func (c *Cables) Save() Saved {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := Saved{Links: slices.Clone(c.links), Power: map[string]bool{}}
	for name, e := range c.power {
		s.Power[name] = e.Powered
	}
	return s
}

// Restore has it all be as Save gave it, at one instant, here or in another Cables of the same cables. An enclosure that gets
// power by it is in another Run, as by Power.
func (c *Cables) Restore(s Saved) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	same := func(a, b Link) bool { return a.A == b.A && a.B == b.B }
	if !slices.EqualFunc(c.links, s.Links, same) || len(s.Power) != len(c.power) {
		return ErrOther
	}
	power := maps.Clone(c.power)
	for name, on := range s.Power {
		e, there := power[name]
		if !there {
			return ErrOther
		}
		if on && !e.Powered {
			e.Run.Life++
		}
		e.Powered = on
		power[name] = e
	}
	if err := c.check(s.Links); err != nil {
		return err
	}
	if slices.Equal(c.links, s.Links) && maps.Equal(c.power, power) {
		return nil
	}
	c.links, c.power = slices.Clone(s.Links), power
	c.changed()
	return nil
}

func (c *Cables) change(at End, f func(*Link)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.links, func(l Link) bool { return l.A == at || l.B == at })
	if i < 0 {
		return ErrNoCable
	}
	next := slices.Clone(c.links)
	if f(&next[i]); next[i] == c.links[i] {
		return nil
	}
	if err := c.check(next); err != nil {
		return err
	}
	c.links = next
	c.changed()
	return nil
}

// plugs are where a cable is, or is to go.
func (l Link) plugs() [2]End {
	if l.Moved() {
		return [2]End{l.A, l.To}
	}
	return [2]End{l.A, l.B}
}

func (c *Cables) check(links []Link) error {
	meant, taken := map[End]bool{}, map[End]bool{}
	for _, l := range links {
		if !(l.Loss >= 0 && l.Loss <= 1) || l.Delay < 0 { // a loss may be no number
			return ErrQuality
		}
		for _, e := range []End{l.A, l.B} {
			if meant[e] {
				return ErrTaken
			}
			meant[e] = true
		}
		for _, e := range l.plugs() {
			if _, there := c.power[e.Enclosure]; !there {
				return ErrNoEnclosure
			}
			if l.Up && taken[e] {
				return ErrTaken
			}
			taken[e] = taken[e] || l.Up
		}
	}
	return nil
}

func (c *Cables) now() State {
	s := State{Links: slices.Clone(c.links), Enclosures: maps.Clone(c.power)}
	for i, l := range s.Links {
		at := l.plugs()
		s.Links[i].Up = l.Up && c.power[at[0].Enclosure].Powered && c.power[at[1].Enclosure].Powered && !c.misplaced(i, l)
	}
	return s
}
