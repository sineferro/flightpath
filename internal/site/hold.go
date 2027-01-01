// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/sineferro/libhootl/api/driven"
)

// holdLimit is how long a hold lasts at most, as who took it may be gone.
const holdLimit = 30 * time.Second

// Hold has nothing change until its Release, or for 30 s, so that snapshots of several programs can be of one instant. Acts,
// facts and changes of partitions wait meanwhile. A snapshot does not. It is driven.ErrHeld for a site that is held.
func (s *Site) Hold() (driven.Hold, error) {
	defer s.calls()()
	return s.holds.Take(func() (release func(), err error) {
		if err := s.begin(); err != nil {
			return nil, err
		}
		all := []func(){s.end}
		let := func() {
			for _, one := range slices.Backward(all) {
				one()
			}
		}
		defer func() {
			if err != nil {
				let()
			}
		}()
		limited, cancel := context.WithTimeout(s.ctx, answerLimit)
		defer cancel()
		for _, n := range s.Networks {
			one, err := n.Hold(limited)
			if err != nil {
				return nil, ErrNoAnswer
			}
			all = append(all, one)
		}
		return func() { s.group.Do(let) }, nil
	})
}

// Release ends the hold with an ID. It is driven.ErrNotHeld for one that is over.
func (s *Site) Release(id string) error {
	if err := s.holds.Release(id); err != nil {
		return err
	}
	s.calls()()
	return nil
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
func (s *Site) SnapshotBytes(hold string) (b []byte, of Taken, err error) {
	err = s.scratch(func(file string) error {
		if of, err = s.Snapshot(file, hold); err != nil {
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
