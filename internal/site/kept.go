// SPDX-License-Identifier: Apache-2.0

package site

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

const (
	keptKind  = "Kept"
	keepAgain = time.Second // after it failed
)

// Why a run cannot go on from what the last one kept.
var (
	ErrKept      = errors.New("site: the file of what the last run was is damaged, or of another version")
	ErrKeptOther = errors.New("site: cables or power were changed, or acts waited, in a run of other networks or cables")
)

// Kept is what a run leaves for the next to go on from. The partitions are kept by their networks.
type Kept struct {
	APIVersion string          `json:"apiVersion"`
	Kind       string          `json:"kind"`
	Cables     []savedCable    `json:"cables"`
	Power      map[string]bool `json:"power"`
	Waiting    []Waiting       `json:"waiting"`
	Doubts     []string        `json:"doubts"`
	Before     []string        `json:"before"`
	Ended      bool            `json:"ended"` // in order, and not by a kill
}

// Resume reads what the last run kept, nil where there is no file, and has the cables and the power be so. It is for before the
// networks start. Where they are of other files nothing of that is taken, and it is an error if anything was not in order: a name
// may mean something else by now.
func Resume(file string, cables *fabric.Cables) (*Kept, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	k := new(Kept)
	if json.Unmarshal(b, k, json.RejectUnknownMembers(true)) != nil || k.Kind != keptKind || k.APIVersion != apiVersion {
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
	for _, word := range k.Before {
		s.before[word] = true
	}
	s.tell(Event{Kind: Resumed, Value: strings.Join(k.Doubts, " ")})
	for _, word := range k.Doubts {
		s.doubts[word] = s.last
	}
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
		err = replace(s.Keep, b)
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
	return &Kept{APIVersion: apiVersion, Kind: keptKind, Cables: savedOf(has), Power: has.Power, Waiting: s.waiting,
		Doubts: slices.Sorted(maps.Keys(s.doubts)), Before: slices.Sorted(maps.Keys(s.before)), Ended: ended}
}

// retry is when to store again, and nil where nothing is to be.
func (s *Site) retry() <-chan time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.unkept {
		return nil
	}
	return s.Clock.After(keepAgain)
}

// replace leaves the old file or the new one, whole, whenever the process or the computer ends.
func replace(file string, b []byte) error {
	f, err := os.OpenFile(file+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), file); err != nil {
		return err
	}
	return syncDir(file)
}

// syncDir has the disk know the name of a file.
func syncDir(file string) error {
	dir, err := os.Open(filepath.Dir(file))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
