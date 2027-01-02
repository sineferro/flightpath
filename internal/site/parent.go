// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
)

// Parent is what a site that is driven has beside its Config: another program sets its facts.
type Parent struct {
	Time *driven.Clock // the site's time, which is Config.Clock too

	heard *driven.Parent
	lined bool                        // the first line came. Site.mu is held
	steps driven.Steps[fabricapi.Set] // but for Fits, held by the site's turn

	mu   sync.Mutex
	bmcs map[string]fabricapi.BMC
}

// NewParent is one that is missed after a silence by the base clock, as a parent lives by the real time.
func NewParent(base clock.Clock, silence time.Duration) *Parent {
	return &Parent{Time: driven.NewClock(base), heard: driven.NewParent(base, silence)}
}

// BMC is where the facts say that an enclosure's BMC is.
func (p *Parent) BMC(enclosure string) (fabricapi.BMC, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, known := p.bmcs[enclosure]
	return b, known
}

// Why a call is refused for who moves the site.
var (
	ErrDriven = errors.New("site: a parent sets the facts of this site")
	ErrFree   = errors.New("site: this site has no parent")
)

// SetLine has the site's time go by the parent's line. The first says where the time begins, and what waits has as long left as
// it had. The errors are those of driven.Clock.
func (s *Site) SetLine(l fabricapi.Line) error {
	p := s.Parent
	if p == nil {
		return ErrFree
	}
	if l.Scale != 1 && s.hasDevices() {
		return ErrDevices
	}
	defer s.store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.now()
	if err := p.Time.Set(l); err != nil {
		return err
	}
	p.heard.Hear()
	if !p.lined {
		p.lined = true
		by := s.now().Sub(was)
		s.waiting = slices.Clone(s.waiting)
		for i := range s.waiting {
			s.waiting[i].At = s.waiting[i].At.Add(by)
		}
	}
	s.stir()
	return nil
}

// Scale is how fast the site's time goes against the real one.
func (s *Site) Scale() float64 {
	if s.Parent == nil {
		return 1
	}
	return s.Parent.Time.Scale()
}

// SetFacts has all the facts be as a parent says, and is over once each network that is up has them, or has had its time. The
// last number with the same body has the same answer, and nothing is done.
func (s *Site) SetFacts(f fabricapi.SetFacts) (fabricapi.Set, error) {
	p := s.Parent
	if p == nil {
		return fabricapi.Set{}, ErrFree
	}
	if p.steps.Fits(f.Number) {
		defer p.heard.Call()()
	}
	if err := s.begin(); err != nil {
		return fabricapi.Set{}, err
	}
	defer s.end()
	return p.steps.Do(f.Number, f, func() (fabricapi.Set, error) { return s.setFacts(f) })
}

// calls is for a call that a parent makes where there is one. The parent is not missed until over is called.
func (s *Site) calls() (over func()) {
	if s.Parent == nil {
		return func() {}
	}
	return s.Parent.heard.Call()
}

// setFacts requires the site's turn.
func (s *Site) setFacts(f fabricapi.SetFacts) (fabricapi.Set, error) {
	links, enclosures, err := s.factsOf(f.State)
	if err != nil {
		return fabricapi.Set{}, err
	}
	defer s.store(false)
	var bmcs map[string]fabricapi.BMC
	if f.State.NVLink != nil {
		bmcs = f.State.NVLink.BMCs
	}
	if err := s.apply(links, enclosures, bmcs); err != nil {
		return fabricapi.Set{}, err
	}
	set := fabricapi.Set{Number: f.Number, Settled: s.settled(func(limited context.Context, n Member) bool {
		return n.Settle(limited) == nil
	})}
	for _, n := range s.Networks {
		is, _ := n.Status()
		_, waited := set.Settled[n.Name]
		set.Settled[n.Name] = is.Phase == network.Up && (!waited || set.Settled[n.Name])
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	return set, nil
}

// apply has the BMCs be there before a network sees the run that they are of.
func (s *Site) apply(links []fabric.Link, enclosures map[string]fabric.Enclosure, bmcs map[string]fabricapi.BMC) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	p := s.Parent
	p.mu.Lock()
	was := p.bmcs
	p.bmcs = bmcs
	p.mu.Unlock()
	if err := s.Cables.Set(links, enclosures); err != nil {
		p.mu.Lock()
		p.bmcs = was
		p.mu.Unlock()
		if errors.Is(err, fabric.ErrOther) || errors.Is(err, fabric.ErrNoEnclosure) {
			return ErrOtherSite
		}
		return err
	}
	s.look()
	return nil
}

func (s *Site) factsOf(of fabricapi.FactsState) ([]fabric.Link, map[string]fabric.Enclosure, error) {
	links, enclosures := make([]fabric.Link, len(of.Links)), map[string]fabric.Enclosure{}
	for i, l := range of.Links {
		is := fabric.Link{A: end(l.A), B: end(l.B), Up: !l.Out, Loss: l.Loss, Delay: l.Delay.Duration}
		if l.To != "" {
			if is.To = end(l.To); !s.HasPort(is.A, is.To) {
				return nil, nil, ErrUnknown
			}
		}
		if is.Delay < 0 || is.Delay > maxDelay {
			return nil, nil, fabric.ErrQuality
		}
		links[i] = is
	}
	for name, e := range of.Enclosures {
		enclosures[name] = fabric.Enclosure{Powered: e.Powered,
			Run: fabric.Run{Incarnation: e.Incarnation, Life: e.Life, Hardware: e.Hardware}}
	}
	return links, enclosures, nil
}
