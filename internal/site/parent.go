// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"sync"
	"time"

	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
)

// Parent is what a site that is driven has beside its Config: another program sets its facts.
type Parent struct {
	Silence time.Duration // after which the run has no parent
	Base    clock.Clock   // by which that is, as a parent lives by the real time
	Time    *Line         // the site's time, which is Config.Clock too

	mu    sync.Mutex
	bmcs  map[string]fabricapi.BMC
	heard time.Time
	last  uint64 // the number of the last facts, held by the site's turn
	sum   [sha256.Size]byte
	set   fabricapi.Set
	line  uint64 // the number of the last line, held by mu
}

// BMC is where the facts say that an enclosure's BMC is.
func (p *Parent) BMC(enclosure string) (fabricapi.BMC, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, known := p.bmcs[enclosure]
	return b, known
}

func (p *Parent) hear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.heard = p.Base.Now()
}

func (p *Parent) silent() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Base.Now().Sub(p.heard) >= p.Silence
}

// Why a call is refused for who moves the site.
var (
	ErrDriven = errors.New("site: a parent sets the facts of this site")
	ErrFree   = errors.New("site: this site has no parent")
)

// OutOfStep is a number that is neither the last again nor the next.
type OutOfStep struct{ Expected uint64 }

func (OutOfStep) Error() string { return "site: out of step" }

// SetLine has the site's time go by the parent's line. A number that is not above the last is OutOfStep.
func (s *Site) SetLine(l fabricapi.Line) error {
	p := s.Parent
	if p == nil {
		return ErrFree
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if l.Number <= p.line {
		return OutOfStep{p.line + 1}
	}
	if err := p.Time.Set(l.Epoch, l.Site, l.Scale); err != nil {
		return err
	}
	p.line, p.heard = l.Number, p.Base.Now()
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
	body, err := json.Marshal(f, json.Deterministic(true))
	if err != nil {
		return fabricapi.Set{}, err
	}
	sum := sha256.Sum256(body)
	if err := s.begin(); err != nil {
		return fabricapi.Set{}, err
	}
	defer s.end()
	switch {
	case f.Number == p.last && f.Number > 0 && sum == p.sum:
		p.hear()
		return p.set, nil
	case f.Number != p.last+1:
		return fabricapi.Set{}, OutOfStep{p.last + 1}
	}
	state, out, err := s.stateOf(f.State)
	if err != nil {
		return fabricapi.Set{}, err
	}
	defer s.store(false)
	if err := s.apply(state, out, f.State.BMCs); err != nil {
		return fabricapi.Set{}, err
	}
	p.hear()
	p.last, p.sum, p.set = f.Number, sum, fabricapi.Set{Number: f.Number, Settled: map[string]bool{}}
	for _, n := range s.Networks {
		p.set.Settled[n.Name] = s.settled(n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	return p.set, nil
}

// apply has the BMCs be there before a network sees the run that they are of.
func (s *Site) apply(state fabric.State, out []fabric.End, bmcs map[string]fabricapi.BMC) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	p := s.Parent
	p.mu.Lock()
	was := p.bmcs
	p.bmcs = bmcs
	p.mu.Unlock()
	if err := s.Cables.Set(state, out...); err != nil {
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

func (s *Site) stateOf(of fabricapi.FactsState) (state fabric.State, out []fabric.End, err error) {
	state = fabric.State{Links: make([]fabric.Link, len(of.Links)), Enclosures: map[string]fabric.Enclosure{}}
	for i, l := range of.Links {
		is := fabric.Link{A: end(l.A), B: end(l.B), Up: l.Up, Loss: l.Loss, Delay: l.Delay.Duration}
		if l.To != "" {
			if is.To = end(l.To); !s.HasPort(is.To) {
				return state, nil, ErrUnknown
			}
		}
		if is.Delay < 0 || is.Delay > maxDelay {
			return state, nil, fabric.ErrQuality
		}
		state.Links[i] = is
		if l.Out {
			out = append(out, is.A)
		}
	}
	for name, e := range of.Enclosures {
		state.Enclosures[name] = fabric.Enclosure{Powered: e.Powered,
			Run: fabric.Run{Incarnation: e.Incarnation, Life: e.Life, Hardware: e.Hardware}}
	}
	return state, out, nil
}

func (s *Site) settled(n Member) bool {
	if is, _ := n.Status(); is.Phase != network.Up {
		return false
	}
	if n.Settle == nil {
		return true
	}
	limited, cancel := context.WithTimeout(s.ctx, answerLimit)
	defer cancel()
	return n.Settle(limited) == nil
}
