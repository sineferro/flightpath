// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sineferro/libhootl/testing/await"
)

// inStep says whether the Domain and its file have the partitions of the names.
func inStep(t *testing.T, s *Domain, want ...string) {
	t.Helper()
	file, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range s.All() {
		got = append(got, p.Name)
	}
	if !reflect.DeepEqual(got, want) || string(file) != string(s.Save()) {
		t.Errorf("there are %q, not %q; on disk\n%s", got, want, file)
	}
}

// The file is replaced and is not known to be, so the change is refused and is on disk no more.
func TestAChangeThatTheDiskHas(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "p.json"), 0)
	if err := create(s, "a", 0); err != nil {
		t.Fatal(err)
	}
	write := s.write
	s.write = func(text string) error { return errors.Join(write(text), errors.New("the directory is not synced")) }
	if err := create(s, "b", 0); !errors.Is(err, errDisk) {
		t.Error(err)
	}
	s.write = write
	inStep(t, s, "a")
	if err := create(s, "c", 0); err != nil {
		t.Error(err)
	}
	inStep(t, s, "a", "c")
}

// The directory may be another's by then, who finds in it what this one left.
func TestNothingChangesAfterTheClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	s := open(t, path, 0)
	if err := create(s, "a", 0); err != nil {
		t.Fatal(err)
	}
	before := s.Save()
	for range 2 {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}
	theirs := open(t, path, 0)
	for what, err := range map[string]error{"a new one": create(s, "b", 0), "a restore": s.Restore(ctx, before)} {
		if !errors.Is(err, errClosed) {
			t.Errorf("%s gave %v", what, err)
		}
	}
	inStep(t, s, "a")
	if err := create(theirs, "c", 0); err != nil {
		t.Error(err)
	}
	inStep(t, theirs, "a", "c")
}

// The partitions of another fabric are neither used nor replaced.
func TestPartitionsOfAnotherFabric(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	theirs, err := OpenDomain(path, "nvlink/sw-2", 0)
	if err != nil {
		t.Fatal(err)
	}
	theirs.Close()
	const says = `another fabric, "nvlink/sw-2" and not "nvlink/sw-1"`
	if _, err := OpenDomain(path, rack, 0); !errors.Is(err, errFabric) || !strings.Contains(err.Error(), says) ||
		!strings.Contains(err.Error(), path) {
		t.Errorf("it gave %v", err)
	}
	if file, err := os.ReadFile(path); err != nil || string(file) != string(theirs.Save()) {
		t.Errorf("the file is\n%s\n%v", file, err)
	}
}

// A limit that is lower than what the partitions have is told of, where it would else be passed over.
func TestAFileWithMoreGroupsThanThereAre(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.json")
	s := open(t, path, 0)
	if err := create(s, "a", 5); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := OpenDomain(path, rack, 4); !errors.Is(err, errGroups) {
		t.Errorf("it gave %v", err)
	}
	open(t, path, 5) // the directory is free
}

func TestAClientThatIsGoneWaitsForNoOther(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "p.json"), 0)
	release, err := s.Hold(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() { first <- create(s, "a", 0) }()
	gone, leave := context.WithCancel(ctx)
	leave()
	if err := s.Delete(gone, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("its change gave %v", err)
	}
	release()
	if err := await.Within(t, first, "the end of the first change"); err != nil {
		t.Error(err)
	}
	inStep(t, s, "a")
}
