// SPDX-License-Identifier: Apache-2.0

package site

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/files/bounded"
	"github.com/sineferro/libhootl/files/sealed"

	"github.com/sineferro/flightpath/fabric"
)

const keepAgain = time.Second // after it failed

var keptForm = sealed.Format{Program: "flightpath", Kind: "Kept", Version: 1, Most: maxSnapshot}

// Why a run cannot go on from what the last one kept.
var (
	ErrKept      = errors.New("site: the file of what the last run was is damaged, or of another version of flightpath")
	ErrKeptOther = errors.New("site: cables or power were changed, or acts waited, in a run of other networks or cables")
)

// Kept is what a run leaves for the next to go on from. The partitions are kept by their networks.
type Kept struct {
	Cables  []savedCable    `json:"cables"`
	Power   map[string]bool `json:"power"`
	Waiting []Waiting       `json:"waiting"`
	Doubts  []string        `json:"doubts"`
	Before  []string        `json:"before"`
	Ended   bool            `json:"ended"` // in order, and not by a kill
}

// Resume reads what the last run kept, nil where there is no file, and has the cables and the power be so. It is for before the
// networks start. Where they are of other files nothing of that is taken, and it is an error if anything was not in order: a name
// may mean something else by now.
func Resume(file string, cables *fabric.Cables) (*Kept, error) {
	b, err := keptForm.Read(file)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case isNoState(err):
		return nil, ErrKept
	case err != nil:
		return nil, err
	}
	k := new(Kept)
	if json.Unmarshal(b, k, json.RejectUnknownMembers(true)) != nil {
		return nil, ErrKept
	}
	switch err := cables.Restore(heldOf(k.Cables, k.Power)); {
	case err == nil:
		return k, nil
	case !errors.Is(err, fabric.ErrOther):
		return nil, ErrKept
	case !k.inOrder():
		return nil, ErrKeptOther
	}
	return k, nil
}

// isNoState tells a file that can be read, and has no state of the form that was asked for, from one that cannot be read.
func isNoState(err error) bool {
	return errors.Is(err, sealed.ErrOther) || errors.Is(err, sealed.ErrVersion) || errors.Is(err, sealed.ErrDamaged) ||
		errors.Is(err, bounded.ErrTooLong)
}

func (k *Kept) inOrder() bool {
	for _, on := range k.Power {
		if !on {
			return false
		}
	}
	return len(k.Waiting) == 0 &&
		!slices.ContainsFunc(k.Cables, func(c savedCable) bool { return c != savedCable{A: c.A, B: c.B, In: true} })
}

// resume tells how this run goes on from the last. The time of that was another, so no act that waited is done.
func (s *Site) resume(k *Kept) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doubts.AddEnded(k.Before...)
	s.tell(Event{Kind: Resumed, Value: strings.Join(k.Doubts, " ")})
	s.doubts.Raise(s.log.Last(), k.Doubts...)
	if !k.Ended {
		s.tell(Event{Kind: CutShort})
	}
	for _, w := range k.Waiting {
		text, _ := json.Marshal(w.entry()) //nolint:errcheck // it was read from JSON
		s.tell(Event{Kind: Dropped, Value: string(text)})
		s.Log.Warn("an act that waited will not be done", "act", string(text))
	}
	for _, n := range s.Networks {
		s.tell(Event{Kind: NewRun, Key: n.Name})
	}
	s.Log.Info("the networks go on from what the run directory kept", "why", s.why())
}

// store writes what the next run goes on from, where that is another than was written last. Who did an act does it before that is
// answered.
func (s *Site) store(ended bool) {
	if s.Keep == "" {
		return
	}
	s.storing.Lock()
	defer s.storing.Unlock()
	b, err := json.Marshal(s.keeps(ended), json.Deterministic(true))
	if err == nil && bytes.Equal(b, s.stored) {
		return
	}
	if err == nil {
		err = keptForm.Replace(s.Keep, func() ([]byte, error) { return b, nil })
	}
	s.stored = b
	if err != nil {
		s.stored = nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && !s.unkept {
		s.Log.Error("what the cables and the power are was not kept, and is tried for until it is", "error", err)
	}
	if s.unkept = err != nil; s.unkept {
		s.stir()
	}
}

func (s *Site) keeps(ended bool) *Kept {
	s.mu.Lock()
	defer s.mu.Unlock()
	has := s.Cables.Save()
	return &Kept{Cables: savedOf(has), Power: has.Power, Waiting: s.waiting, Doubts: s.doubts.Now(), Before: s.doubts.Ended(),
		Ended: ended}
}

// retry is when to store again, and nil where nothing is to be.
func (s *Site) retry() <-chan time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.unkept {
		return nil
	}
	return s.Base.After(keepAgain) // the time of the site may stand
}
