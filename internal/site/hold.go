// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/sineferro/libhootl/clock"
)

// holdLimit is how long a hold lasts at most, as who took it may be gone.
const holdLimit = 30 * time.Second

// hold is from a Hold to its release.
type hold struct {
	release []func()
	over    chan struct{}
}

// Hold has nothing change until Release, or for 30 s, so that snapshots of several programs can be of one instant. Acts, facts
// and changes of partitions wait meanwhile. A snapshot does not. A hold of a site that is held is none, and gives no more time.
func (s *Site) Hold() (err error) {
	s.holds.Lock()
	defer s.holds.Unlock()
	if s.isHeld() {
		return nil
	}
	if err := s.begin(); err != nil {
		return err
	}
	h := &hold{release: []func(){s.end}, over: make(chan struct{})}
	defer func() {
		if err != nil {
			h.let()
		}
	}()
	limited, cancel := context.WithTimeout(s.ctx, answerLimit)
	defer cancel()
	for _, n := range s.Networks {
		release, err := n.Hold(limited)
		if err != nil {
			return ErrNoAnswer
		}
		h.release = append(h.release, release)
	}
	s.gripping.Lock()
	defer s.gripping.Unlock()
	s.held = h
	limit := clock.Real().NewTimer(holdLimit)
	s.group.Go(func() {
		defer limit.Stop()
		select {
		case <-limit.C():
		case <-s.ctx.Done():
		case <-h.over:
			return
		}
		s.release(h)
	})
	return nil
}

// Release ends a hold. It does nothing where there is none.
func (s *Site) Release() {
	s.gripping.Lock()
	defer s.gripping.Unlock()
	if s.held != nil {
		s.held.let()
		s.held = nil
	}
}

func (s *Site) release(h *hold) {
	s.gripping.Lock()
	defer s.gripping.Unlock()
	if s.held == h {
		h.let()
		s.held = nil
	}
}

// let lets go of all, the last first.
func (h *hold) let() {
	for i := len(h.release) - 1; i >= 0; i-- {
		h.release[i]()
	}
	close(h.over)
}

func (s *Site) isHeld() bool {
	s.gripping.Lock()
	defer s.gripping.Unlock()
	return s.held != nil
}

// scratch has do with the path of a file that is not there, and erases it after.
func (s *Site) scratch(do func(file string) error) error {
	in := ""
	if s.Keep != "" {
		in = filepath.Dir(s.Keep)
	}
	dir, err := os.MkdirTemp(in, "snapshot-*")
	if err != nil {
		return ErrNotWritten
	}
	defer os.RemoveAll(dir) //nolint:errcheck // there is nobody to tell
	return do(filepath.Join(dir, "snapshot"))
}

// SnapshotBytes is a Snapshot that is in the answer: what Restore takes by RestoreBytes, here or in another program.
func (s *Site) SnapshotBytes() (b []byte, of Taken, err error) {
	err = s.scratch(func(file string) error {
		if of, err = s.Snapshot(file); err != nil {
			return err
		}
		if b, err = os.ReadFile(file); err != nil {
			return ErrNotWritten
		}
		return nil
	})
	return b, of, err
}

// WithBytes has do, which takes the file of a snapshot, with one that has these bytes.
func (s *Site) WithBytes(b []byte, do func(file string) ([]string, error)) (doubts []string, err error) {
	err = s.scratch(func(file string) error {
		if os.WriteFile(file, b, 0o600) != nil {
			return ErrNotWritten
		}
		doubts, err = do(file)
		return err
	})
	return doubts, err
}
