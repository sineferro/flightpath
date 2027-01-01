// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"math"
	"slices"
	"strings"

	"github.com/sineferro/libhootl/clock/duration"
	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/libhootl/files/sealed"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
)

const (
	maxSnapshot = 1 << 30         // and what a run keeps
	maxID       = math.MaxInt / 2 // of an act, so that the numbers after it are numbers too
)

var snapshotForm = sealed.Format{Program: "flightpath", Kind: "Snapshot", Version: 1, Most: maxSnapshot}

// Why there is no snapshot, or no restore of one. Nothing was changed then, but for ErrHalf.
var (
	ErrExists     = errors.New("site: there is a file of this name")
	ErrNotWritten = errors.New("site: the file cannot be written")
	ErrNoFile     = errors.New("site: no file can be read there, or none can be made")
	ErrSnapshot   = errors.New("site: this is no snapshot")
	ErrVersion    = errors.New("site: the snapshot is of another version of the format")
	ErrOtherSite  = errors.New("site: the snapshot is of other networks or cables")
	ErrHalf       = errors.New("site: a part of the snapshot did not come to be")
)

type (
	snapshot struct {
		Cables   []savedCable     `json:"cables"`
		Power    map[string]bool  `json:"power"`
		Networks map[string]saved `json:"networks"`
		Waiting  []left           `json:"waiting"` // in the order in which they will be done
		Doubts   []string         `json:"doubts"`
	}
	savedCable struct {
		A     string            `json:"a"`
		B     string            `json:"b"`
		In    bool              `json:"in"`
		To    string            `json:"to,omitzero"`
		Loss  float64           `json:"loss,omitzero"`
		Delay duration.Duration `json:"delay,omitzero"`
	}
	saved struct {
		Kind   string         `json:"kind"`
		Owns   string         `json:"owns"` // what the network gave
		Faults []fabric.Fault `json:"faults"`
	}
	left struct {
		ID int               `json:"id"`
		In duration.Duration `json:"in"`
		Act
	}
)

func savedOf(has fabric.Saved) (all []savedCable) {
	for _, l := range has.Links {
		c := savedCable{A: text(l.A), B: text(l.B), In: l.Up, Loss: l.Loss, Delay: duration.Of(l.Delay)}
		if l.Moved() {
			c.To = text(l.To)
		}
		all = append(all, c)
	}
	return all
}

func heldOf(all []savedCable, power map[string]bool) fabric.Saved {
	h := fabric.Saved{Power: power}
	for _, c := range all {
		h.Links = append(h.Links, fabric.Link{A: end(c.A), B: end(c.B), Up: c.In, To: end(c.To), Loss: c.Loss,
			Delay: c.Delay.Duration})
	}
	return h
}

// Snapshot writes all that the site has to a new file, as it is at one instant. An act or a change of partitions meanwhile waits
// for its end. ErrNoFile is before anything was done. It is taken under the hold with the ID that is given, or is
// driven.ErrNotHeld. Without one it is for who saves this site alone, and a hold that there may be is no matter.
func (s *Site) Snapshot(file, hold string) (Taken, error) {
	defer s.calls()()
	var taken *Taken
	var refused error
	err := snapshotForm.New(file, func() ([]byte, error) {
		snap, of, err := s.save(hold)
		if err != nil {
			refused = err
			return nil, err
		}
		taken = &of
		return json.Marshal(snap, json.Deterministic(true))
	})
	switch {
	case err == nil:
		return *taken, nil
	case refused != nil:
		return Taken{}, refused
	case errors.Is(err, fs.ErrExist):
		return Taken{}, ErrExists
	case taken != nil:
		return Taken{}, ErrNotWritten
	}
	return Taken{}, ErrNoFile
}

// save takes the site and its networks for itself, where no hold has them already.
func (s *Site) save(hold string) (snap *snapshot, of Taken, err error) {
	err = s.holds.While(hold, func() error { snap, of = s.saved(); return nil })
	if err == nil || hold != "" {
		return snap, of, err
	}
	if err := s.begin(); err != nil {
		return nil, of, err
	}
	defer s.end()
	for _, n := range s.Networks {
		release, err := n.Hold(s.ctx)
		if err != nil {
			return nil, of, err
		}
		defer release()
	}
	snap, of = s.saved()
	return snap, of, nil
}

// saved requires that nothing of the site moves.
func (s *Site) saved() (*snapshot, Taken) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	has := s.Cables.Save()
	snap := &snapshot{Cables: savedOf(has), Power: has.Power, Networks: map[string]saved{},
		Doubts: append([]string{}, s.doubts.Now()...)}
	for _, n := range s.Networks {
		snap.Networks[n.Name] = saved{n.Kind, string(n.Save()), s.seen.networks[n.Name].Faults}
	}
	now := s.now()
	for _, w := range s.waiting {
		snap.Waiting = append(snap.Waiting, left{w.ID, duration.Of(max(0, w.At.Sub(now))), w.Act})
	}
	return snap, Taken{At: now, Seq: s.log.Last(), Doubts: snap.Doubts}
}

// Restore has all be as in a snapshot, and gives why the run of that was not valid, which holds for this one from now on. The
// acts that wait are those of the snapshot, with the time that they had left. After ErrHalf a network has not all
// that is in the snapshot, and the event says which part.
func (s *Site) Restore(file string) (doubts []string, err error) {
	defer s.calls()()
	snap, err := read(file)
	if err != nil {
		return nil, err
	}
	if err := s.begin(); err != nil {
		return nil, err
	}
	defer s.end()
	defer s.store(false)
	if err := s.fits(snap); err != nil {
		return nil, err
	}
	if err := s.become(snap); err != nil {
		return nil, err
	}
	var broken error
	for _, n := range s.Networks {
		broken = errors.Join(broken, n.Restore(s.ctx, []byte(snap.Networks[n.Name].Owns)))
	}
	broken = errors.Join(broken, s.settle())
	for _, n := range s.Networks {
		broken = errors.Join(broken, s.faults(n, snap.Networks[n.Name].Faults))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	if broken != nil {
		s.tell(Event{Kind: HalfRestored, Error: broken.Error()}) // which the next run has too
	}
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	if broken != nil {
		return nil, ErrHalf
	}
	return snap.Doubts, nil
}

func read(file string) (*snapshot, error) {
	b, err := snapshotForm.Read(file)
	switch {
	case errors.Is(err, sealed.ErrVersion):
		return nil, ErrVersion
	case isNoState(err) && !errors.Is(err, bounded.ErrNotRegular):
		return nil, ErrSnapshot
	case err != nil:
		return nil, ErrNoFile
	}
	snap := new(snapshot)
	if json.Unmarshal(b, snap, json.RejectUnknownMembers(true)) != nil {
		return nil, ErrSnapshot
	}
	return snap, nil
}

// CheckRestore gives the error by which Restore would refuse a file, as things are now, and changes nothing. A restore can still
// come to ErrHalf.
func (s *Site) CheckRestore(file string) (doubts []string, err error) {
	snap, err := read(file)
	if err != nil {
		return nil, err
	}
	if err := s.fits(snap); err != nil {
		return nil, err
	}
	same := func(c savedCable, l fabric.Link) bool { return c.A == text(l.A) && c.B == text(l.B) }
	has := s.Cables.Save()
	if !slices.EqualFunc(snap.Cables, has.Links, same) || len(snap.Power) != len(has.Power) {
		return nil, ErrOtherSite
	}
	for name := range snap.Power {
		if _, there := has.Power[name]; !there {
			return nil, ErrOtherSite
		}
	}
	if _, err := fabric.NewCables(heldOf(snap.Cables, nil).Links); err != nil {
		return nil, ErrSnapshot
	}
	return snap.Doubts, nil
}

// fits looks at all that can be refused before anything is changed. The cables are held to it by their own Restore.
func (s *Site) fits(snap *snapshot) error {
	if len(snap.Networks) != len(s.Networks) {
		return ErrOtherSite
	}
	for _, n := range s.Networks {
		of, there := snap.Networks[n.Name]
		if !there || of.Kind != n.Kind {
			return ErrOtherSite
		}
		unknown := func(f fabric.Fault) bool { return !slices.Contains(fabric.Kinds, f.Kind) }
		if n.Check([]byte(of.Owns)) != nil || slices.ContainsFunc(of.Faults, unknown) {
			return ErrSnapshot
		}
		if is, _ := n.Status(); is.Phase != network.Up && len(of.Faults) > 0 {
			return network.ErrDown
		}
	}
	if slices.ContainsFunc(snap.Doubts, func(word string) bool { return !slices.Contains(Lasting, word) }) {
		return ErrSnapshot
	}
	given := map[int]bool{}
	for _, w := range snap.Waiting {
		if w.ID < 1 || w.ID > maxID || given[w.ID] || w.In.Duration < 0 {
			return ErrSnapshot
		}
		if err := s.known(w.Act); errors.Is(err, ErrDriven) {
			return ErrDriven
		} else if err != nil {
			return ErrSnapshot
		}
		given[w.ID] = true
	}
	return nil
}

// become has the cables, the power, the acts and the doubts of the snapshot, or changes nothing.
func (s *Site) become(snap *snapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	if s.Parent != nil {
		same := func(c savedCable, l fabric.Link) bool { return c.A == text(l.A) && c.B == text(l.B) }
		if !slices.EqualFunc(snap.Cables, s.Cables.Save().Links, same) {
			return ErrOtherSite
		}
	} else if err := s.Cables.Restore(heldOf(snap.Cables, snap.Power)); errors.Is(err, fabric.ErrOther) {
		return ErrOtherSite
	} else if err != nil {
		return ErrSnapshot
	}
	s.doubts.EndAll(s.log.Last())
	s.tell(Event{Kind: Restored, Value: strings.Join(snap.Doubts, " ")})
	s.doubts.Raise(s.log.Last(), snap.Doubts...)
	s.look()
	now := s.now()
	s.waiting = nil
	for _, w := range snap.Waiting {
		s.given = max(s.given, w.ID)
		s.wait(Waiting{w.ID, now.Add(w.In.Duration), w.Act})
	}
	return nil
}

// faults mends those of a network that the snapshot has not, and makes the others.
func (s *Site) faults(n Member, want []fabric.Fault) (broken error) {
	is, _ := n.Status()
	for _, f := range is.Faults {
		if !slices.Contains(want, f) {
			broken = errors.Join(broken, s.unlessDown(n.Mend, f))
		}
	}
	for _, f := range want {
		broken = errors.Join(broken, s.fault(n.Fail, f))
	}
	return broken
}

// unlessDown is for a mend: a network that has just failed has no faults any more.
func (s *Site) unlessDown(do func(context.Context, fabric.Fault) error, f fabric.Fault) error {
	if err := s.fault(do, f); !errors.Is(err, network.ErrDown) {
		return err
	}
	return nil
}

// As the API has them.
type (
	Taken = fabricapi.Taken
)
