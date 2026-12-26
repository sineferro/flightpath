// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/operator"
)

const (
	apiVersion   = "flightpath/v0" // of a snapshot, and of what a run keeps
	snapshotKind = "Snapshot"
	maxSnapshot  = 1 << 30
	maxID        = math.MaxInt / 2 // of an act, so that the numbers after it are numbers too
)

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
		APIVersion string           `json:"apiVersion"`
		Kind       string           `json:"kind"`
		Cables     []savedCable     `json:"cables"`
		Power      map[string]bool  `json:"power"`
		Networks   map[string]saved `json:"networks"`
		Waiting    []left           `json:"waiting"` // in the order in which they will be done
		Doubts     []string         `json:"doubts"`
	}
	savedCable struct {
		A     string            `json:"a"`
		B     string            `json:"b"`
		In    bool              `json:"in"`
		To    string            `json:"to,omitzero"`
		Loss  float64           `json:"loss,omitzero"`
		Delay operator.Duration `json:"delay,omitzero"`
	}
	saved struct {
		Kind   string         `json:"kind"`
		Owns   string         `json:"owns"` // what the network gave
		Faults []fabric.Fault `json:"faults"`
	}
	left struct {
		ID int               `json:"id"`
		In operator.Duration `json:"in"`
		Act
	}
)

func savedOf(has fabric.Saved) (all []savedCable) {
	for _, l := range has.Links {
		c := savedCable{A: text(l.A), B: text(l.B), In: l.Up, Loss: l.Loss, Delay: operator.Duration{Duration: l.Delay}}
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

// Taken is what a snapshot is of.
type Taken struct {
	At     time.Time `json:"at" doc:"The instant that the snapshot is of."`
	Seq    uint64    `json:"seq" doc:"The number of the newest event that is in it."`
	Doubts []string  `json:"doubts" doc:"Why the run of the snapshot was not valid, as 'why' of the status."`
}

// Snapshot writes all that the site has to a new file, as it is at one instant. An act or a change of partitions meanwhile waits
// for its end. ErrNoFile is before anything was done.
func (s *Site) Snapshot(file string) (Taken, error) {
	if _, err := os.Lstat(file); err == nil {
		return Taken{}, ErrExists
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Taken{}, ErrNoFile
	}
	f, err := os.CreateTemp(filepath.Dir(file), ".snapshot-*") // so that a kill leaves no part under the name
	if err != nil {
		return Taken{}, ErrNoFile
	}
	defer os.Remove(f.Name()) //nolint:errcheck // there is nothing more to do
	defer f.Close()
	snap, taken, err := s.save()
	if err != nil {
		return Taken{}, err
	}
	if errors.Join(json.MarshalWrite(f, snap, json.Deterministic(true)), f.Sync()) != nil {
		return Taken{}, ErrNotWritten
	}
	if err := os.Link(f.Name(), file); errors.Is(err, fs.ErrExist) { // a rename would replace what is there
		return Taken{}, ErrExists
	} else if err != nil {
		return Taken{}, ErrNotWritten
	}
	if syncDir(file) != nil {
		os.Remove(file) //nolint:errcheck // as above
		return Taken{}, ErrNotWritten
	}
	return taken, nil
}

func (s *Site) save() (*snapshot, Taken, error) {
	if err := s.begin(); err != nil {
		return nil, Taken{}, err
	}
	defer s.end()
	for _, n := range s.Networks {
		release, err := n.Hold(s.ctx)
		if err != nil {
			return nil, Taken{}, err
		}
		defer release()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	has := s.Cables.Save()
	snap := &snapshot{APIVersion: apiVersion, Kind: snapshotKind, Cables: savedOf(has), Power: has.Power,
		Networks: map[string]saved{},
		Doubts:   append([]string{}, slices.Sorted(maps.Keys(s.doubts))...)}
	for _, n := range s.Networks {
		snap.Networks[n.Name] = saved{n.Kind, string(n.Save()), s.seen.networks[n.Name].Faults}
	}
	now := s.now()
	for _, w := range s.waiting {
		snap.Waiting = append(snap.Waiting, left{w.ID, operator.Duration{Duration: max(0, w.At.Sub(now))}, w.Act})
	}
	return snap, Taken{now, s.last, snap.Doubts}, nil
}

// Restore has all be as in a snapshot, and gives why the run of that was not valid, which holds for this one from now on. The
// acts that wait are those of the snapshot, with the time that they had left. After ErrHalf a network has not all
// that is in the snapshot, and the event says which part.
func (s *Site) Restore(file string) (doubts []string, err error) {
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
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0) // else a pipe is waited for until somebody writes to it
	if err != nil {
		return nil, ErrNoFile
	}
	defer f.Close()
	if is, err := f.Stat(); err != nil || !is.Mode().IsRegular() {
		return nil, ErrNoFile
	}
	b, err := io.ReadAll(io.LimitReader(f, maxSnapshot))
	if err != nil {
		return nil, ErrNoFile
	}
	var of struct{ APIVersion, Kind string }
	if json.Unmarshal(b, &of, json.MatchCaseInsensitiveNames(true)) != nil || of.Kind != snapshotKind {
		return nil, ErrSnapshot
	} else if of.APIVersion != apiVersion {
		return nil, ErrVersion
	}
	snap := new(snapshot)
	if json.Unmarshal(b, snap, json.RejectUnknownMembers(true)) != nil {
		return nil, ErrSnapshot
	}
	return snap, nil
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
		if w.ID < 1 || w.ID > maxID || given[w.ID] || w.In.Duration < 0 || s.known(w.Act) != nil {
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
	if err := s.Cables.Restore(heldOf(snap.Cables, snap.Power)); errors.Is(err, fabric.ErrOther) {
		return ErrOtherSite
	} else if err != nil {
		return ErrSnapshot
	}
	for word := range s.doubts {
		s.before[word] = true
	}
	clear(s.doubts)
	s.tell(Event{Kind: Restored, Value: strings.Join(snap.Doubts, " ")})
	for _, word := range snap.Doubts {
		s.doubts[word] = s.last
	}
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
