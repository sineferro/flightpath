// SPDX-License-Identifier: Apache-2.0

package partition

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func subnetAt(t *testing.T, path, fabric string) *Subnet {
	t.Helper()
	s, err := OpenSubnet(path, fabric, func(GUID) bool { return true }, 9)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func add(t *testing.T, s *Subnet, key PKey) {
	t.Helper()
	if err := s.Add(t.Context(), Keyed{Key: key, Members: []Member{{GUID: 1}}}); err != nil {
		t.Fatal(err)
	}
}

func count(s *Subnet) int { all, _ := s.All(); return len(all) }

func TestSaveAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "partitions.json")
	s := subnetAt(t, path, "f")
	add(t, s, 1)
	saved := s.Save()
	add(t, s, 2)
	_, replaced := s.All()
	if err := s.Restore(t.Context(), saved); err != nil || count(s) != 1 || string(s.Save()) != string(saved) {
		t.Fatalf("it is %s, %v; want %s", s.Save(), err, saved)
	}
	select {
	case <-replaced:
	default:
		t.Error("nobody is told of it")
	}
	s.Close()
	if s = subnetAt(t, path, "f"); string(s.Save()) != string(saved) {
		t.Errorf("the file has %s", s.Save())
	}
	add(t, s, 3) // on what was restored
	if count(s) != 2 {
		t.Error(s.All())
	}
}

func TestRestoreRefuses(t *testing.T) {
	s := subnetAt(t, filepath.Join(t.TempDir(), "partitions.json"), "f")
	add(t, s, 1)
	saved := string(s.Save())
	for text, want := range map[string]error{
		"": errDocument, "{": errDocument, `{"format":2,"fabric":"f"}`: errDocument, `{"format":1,"fabric":"other"}`: errFabric,
		`{"format":1,"fabric":"f","partitions":[{"key":"0x0001"}]}`: errDocument,
	} {
		if err := s.Restore(t.Context(), []byte(text)); !errors.Is(err, want) || string(s.Save()) != saved {
			t.Errorf("%s: %v, and it is %s", text, err, s.Save())
		}
	}
	const empty = `{"format":1,"fabric":"f"}`
	if err := errors.Join(os.Remove(s.path), os.Mkdir(s.path, 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := s.Restore(t.Context(), []byte(empty)); !errors.Is(err, errDisk) || string(s.Save()) != saved {
		t.Errorf("%v, and it is %s", err, s.Save())
	}
	if err := os.Remove(s.path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s.turn <- struct{}{}
	if err := s.Restore(ctx, []byte(empty)); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	<-s.turn
}

func TestHoldAndCheck(t *testing.T) {
	s := subnetAt(t, filepath.Join(t.TempDir(), "partitions.json"), "f")
	release, err := s.Hold(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.turn) != 1 {
		t.Error("a change may begin")
	}
	saved := s.Save()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := s.Add(ctx, Keyed{Key: 1}); err == nil || string(s.Save()) != string(saved) {
		t.Errorf("it changes while it is held, %v", err)
	}
	if _, err := s.Hold(ctx); err == nil {
		t.Error("it is held twice")
	}
	release()
	release() // once more is of no matter
	add(t, s, 1)
	for text, want := range map[string]error{string(saved): nil, "{": errDocument, `{"format":1,"fabric":"other"}`: errFabric} {
		if err := s.Check([]byte(text)); !errors.Is(err, want) || count(s) != 1 {
			t.Errorf("%s: %v, want %v, and there are %d", text, err, want, count(s))
		}
	}
}
