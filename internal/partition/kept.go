// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

var (
	errDisk     = errors.New("partition: the change cannot be written")
	errClosed   = errors.New("partition: they are closed, and do not change any more")
	errTaken    = errors.New("another process has the directory")
	errDocument = errors.New("partition: these are no partitions in the format of this program")
	errFabric   = errors.New("partition: these partitions are of another fabric")
)

const format = 1

// heading is what every document begins with.
type heading struct {
	Format int    `json:"format"`
	Fabric string `json:"fabric"` // whose partitions they are
}

// document is all that is kept.
type document[D any] interface {
	text() string // as its file has it
	clone() D
}

// kind is what tells one sort of partitions from another.
type kind[D any] struct {
	fabric string
	empty  func(heading) D                  // where there is no file
	read   func(document []byte) (D, error) // after its heading was found to be right
}

// kept is a document on disk. It is safe for concurrent use.
type kept[D document[D]] struct {
	kind kind[D]
	path string
	dir  *os.File // its lock is this process's

	turn chan struct{} // full for one change at a time

	disk   sync.Mutex // held after turn, while the file is replaced, and by Close
	closed bool

	mu       sync.Mutex // held after turn, and only to look at the rest or to replace it
	now      D
	replaced chan struct{} // closed once now is another
}

// keep reads the file, or begins one where there is none. The file's directory is its alone until it is closed.
func keep[D document[D]](path string, kind kind[D]) (*kept[D], error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	s := &kept[D]{kind: kind, path: path, dir: dir, turn: make(chan struct{}, 1), replaced: make(chan struct{})}
	if err := s.open(); err != nil {
		dir.Close()
		return nil, err
	}
	return s, nil
}

func (s *kept[D]) open() error {
	err := syscall.Flock(int(s.dir.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // it is small
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return fmt.Errorf("%w %s: stop it, or give another directory", errTaken, s.dir.Name())
	}
	if err != nil {
		return err
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		s.now = s.kind.empty(heading{format, s.kind.fabric})
		return s.write(s.now.text())
	}
	if err != nil {
		return err
	}
	if s.now, err = s.read(b); err != nil {
		return fmt.Errorf("%w: %s", err, s.path)
	}
	return nil
}

func (s *kept[D]) read(b []byte) (D, error) {
	var h heading
	var none D
	if json.Unmarshal(b, &h) != nil || h.Format != format {
		return none, errDocument
	}
	if h.Fabric != s.kind.fabric {
		return none, fmt.Errorf("%w, %q and not %q", errFabric, h.Fabric, s.kind.fabric)
	}
	return s.kind.read(b)
}

// Close lets another process have the directory, once a change that is being written is there. After it nothing changes any more.
func (s *kept[D]) Close() error {
	s.disk.Lock()
	defer s.disk.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.dir.Close()
}

// write replaces the file as a whole.
func (s *kept[D]) write(text string) error {
	next, err := os.OpenFile(s.path+".new", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = next.WriteString(text)
	if err := errors.Join(err, next.Sync(), next.Close()); err != nil {
		return err
	}
	if err := os.Rename(next.Name(), s.path); err != nil {
		return err
	}
	return s.dir.Sync()
}

func indented(document any) string {
	b, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		panic(err) // it has nothing that JSON has not
	}
	return string(b) + "\n"
}

// look gives the document, which the caller does not write to, and a channel that is closed once it is another.
func (s *kept[D]) look() (D, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.now, s.replaced
}

// change does f to a copy, which counts once the disk has it. Where it is refused nothing changed.
func (s *kept[D]) change(ctx context.Context, f func(*D) error) error {
	if err := s.begin(ctx); err != nil {
		return err
	}
	defer s.end()
	next := s.now.clone()
	if err := f(&next); err != nil {
		return err
	}
	return s.replace(next)
}

// Save is all that is kept, at one instant.
func (s *kept[D]) Save() []byte {
	d, _ := s.look()
	return []byte(d.text())
}

// Hold has no change begin until release is called, and waits for the one that is under way. Save goes on meanwhile, so that
// several of these are saved at one instant.
func (s *kept[D]) Hold(ctx context.Context) (release func(), err error) {
	if err := s.begin(ctx); err != nil {
		return nil, err
	}
	return sync.OnceFunc(s.end), nil
}

// Check gives the error by which Restore would refuse what was saved, and changes nothing.
func (s *kept[D]) Check(saved []byte) error {
	_, err := s.read(saved)
	return err
}

// Restore makes it what Save gave, here or in another program. Where it is refused, as it is of another fabric or none at all,
// nothing changed.
func (s *kept[D]) Restore(ctx context.Context, saved []byte) error {
	next, err := s.read(saved)
	if err != nil {
		return err
	}
	if err := s.begin(ctx); err != nil {
		return err
	}
	defer s.end()
	return s.replace(next)
}

// replace requires s.turn.
func (s *kept[D]) replace(next D) error {
	s.disk.Lock()
	defer s.disk.Unlock()
	if s.closed {
		return errClosed
	}
	if s.write(next.text()) != nil {
		// The file may have it all the same. A disk that does not take the old one either gets it with the next change.
		_ = s.write(s.now.text())
		return errDisk
	}
	s.become(next)
	return nil
}

func (s *kept[D]) become(d D) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = d
	close(s.replaced)
	s.replaced = make(chan struct{})
}

// begin takes s.turn.
func (s *kept[D]) begin(ctx context.Context) error {
	select {
	case s.turn <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *kept[D]) end() { <-s.turn }
