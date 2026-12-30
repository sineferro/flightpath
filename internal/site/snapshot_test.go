// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
)

// An act becomes due while a snapshot waits for the end of another, and has no time left in it.
func TestASnapshotWithAnActThatIsDue(t *testing.T) {
	try(t, func(l *lab) {
		let := make(chan struct{})
		l.settle = func() { <-let }
		go l.Do(time.Time{}, out("b/1", true))
		synctest.Wait()
		l.in(time.Second, out("a/1", true))
		file := filepath.Join(l.TempDir(), "s")
		wrote := make(chan error, 1)
		var taken Taken
		go func() { var err error; taken, err = l.Snapshot(file); wrote <- err }()
		synctest.Wait()
		l.advance(2 * time.Second)
		close(let)
		if err := <-wrote; err != nil {
			l.Fatal(err)
		}
		if !taken.At.Equal(l.Now()) || taken.Seq != 2 { // the two events of b/1
			l.Errorf("it is of %v and the event %d, and not of the end of the act before it", taken.At, taken.Seq)
		}
		synctest.Wait()
		seq := l.State().Seq
		if _, err := l.Restore(file); err != nil {
			l.Fatal("it is refused:", err)
		}
		synctest.Wait()
		if told := l.told(seq); !slices.Contains(told, "1 fact path/a/1 out") {
			l.Errorf("the act is not done after the restore: %q", told)
		}
	})
}

// letGo is a network that has what comes next happen as soon as nobody holds what it owns.
type letGo struct {
	keeper
	then func()
}

func (n *letGo) Hold(ctx context.Context) (func(), error) {
	release, err := n.keeper.Hold(ctx)
	return func() { release(); n.then() }, err
}

// What happens while the file is written is not in it, and the answer says so.
func TestASnapshotIsOfTheInstantOfItsState(t *testing.T) {
	c, n := &standing{now: time.Unix(1e9, 0)}, &letGo{keeper: keeper{T: t}}
	cables := twoCables(t, "s/2")
	net, _ := network.New(network.Site{Source: cables}, &engine{}, n)
	t.Cleanup(func() { net.Close(context.Background()) })
	s := New(t.Context(), Config{Cables: cables, Clock: c,
		Networks: []Member{{Name: "n", Network: net, At: func() At { return At{} }}}})
	happens := func() {
		c.advance(time.Minute)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.tell(Event{Kind: Accepted})
	}
	happens()
	n.then = happens
	at := s.Now()
	taken, err := s.Snapshot(filepath.Join(t.TempDir(), "s"))
	if err != nil || !taken.At.Equal(at) || taken.Seq != 1 || s.State().Seq != 2 {
		t.Errorf("it is of %v and the event %d, %v; want %v and 1", taken.At, taken.Seq, err, at)
	}
}

// A restore would do it twice.
func TestASnapshotAfterAnActThatWasUnderWay(t *testing.T) {
	try(t, func(l *lab) {
		let := make(chan struct{})
		l.settle = func() { <-let }
		l.in(time.Second, out("a/1", true))
		waits := l.in(time.Hour, out("b/1", true))
		l.advance(time.Second)
		file, wrote := filepath.Join(l.TempDir(), "s"), make(chan error, 1)
		go func() { _, err := l.Snapshot(file); wrote <- err }()
		synctest.Wait()
		if k := l.keeps(false); len(k.Waiting) != 1 || k.Waiting[0].ID != waits {
			l.Errorf("for the next run there wait %+v", k.Waiting)
		}
		close(let)
		if err := <-wrote; err != nil {
			l.Fatal(err)
		}
		if snap, err := read(file); err != nil || len(snap.Waiting) != 1 || snap.Waiting[0].ID != waits {
			l.Errorf("in the snapshot there wait %+v, %v", snap, err)
		}
	})
}

// Whatever is wrong in a file is found before anything becomes as it says.
func TestASnapshotThatIsWrongInOnePlace(t *testing.T) {
	try(t, func(l *lab) {
		if _, _, err := l.Do(time.Time{}, Act{Fault: &FaultAct{"n", fabric.Fault{Kind: fabric.APIDown}, true}}); err != nil {
			l.Fatal(err)
		}
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		if err := l.Start("n"); err != nil {
			l.Fatal(err)
		}
		if _, _, err := l.Do(time.Time{}, Act{Fault: &FaultAct{"n", fabric.Fault{Kind: fabric.APIDown}, true}}); err != nil {
			l.Fatal(err)
		}
		l.in(time.Hour, out("a/1", true))
		l.in(time.Hour, out("b/1", true))
		file := filepath.Join(l.TempDir(), "s")
		if _, err := l.Snapshot(file); err != nil {
			l.Fatal(err)
		}
		good, err := snapshotForm.Read(file)
		if err != nil {
			l.Fatal(err)
		}
		seq := l.State().Seq
		for _, c := range []struct{ name, old, new string }{
			{"a kind of fault", `"kind":"api-down"`, `"kind":"api-gone"`},
			{"a doubt", `"doubts":["network-failed"]`, `"doubts":["a word"]`},
			{"a doubt that passes by itself", `"doubts":["network-failed"]`, `"doubts":["network-down"]`},
			{"a number twice", `"id":2`, `"id":1`},
			{"a number after which there is none", `"id":2`, `"id":9223372036854775807`},
			{"a time that has passed", `"in":"1h`, `"in":"-1h`},
		} {
			bad := strings.Replace(string(good), c.old, c.new, 1)
			if bad == string(good) {
				l.Fatalf("%s: there is no %s in\n%s", c.name, c.old, good)
			}
			if err := snapshotForm.Replace(file, func() ([]byte, error) { return []byte(bad), nil }); err != nil {
				l.Fatal(err)
			}
			if _, err := l.Restore(file); err != ErrSnapshot {
				l.Errorf("%s: %v", c.name, err)
			}
			l.want(l.told(seq))
			seq = l.State().Seq
		}
		if err := snapshotForm.Replace(file, func() ([]byte, error) { return good, nil }); err != nil {
			l.Fatal(err)
		}
		if _, err := l.Restore(file); err != nil {
			l.Error("the one that is right:", err)
		}
	})
}

// owner has what a network owns restored by a function.
type owner struct {
	keeper
	restore func(context.Context) error
}

func (o *owner) Restore(ctx context.Context, _ []byte) error { return o.restore(ctx) }

// The next run is told that the cables are the snapshot's and the rest is not.
func TestAnEndInARestore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		o := &owner{keeper{T: t}, func(ctx context.Context) error { cancel(); return ctx.Err() }}
		cables, e := twoCables(t, "s/2"), &engine{}
		n, report := network.New(network.Site{Source: cables}, e, o)
		e.Report = report
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		kept, file := filepath.Join(t.TempDir(), "kept"), filepath.Join(t.TempDir(), "s")
		s := New(ctx, Config{Cables: cables, Keep: kept,
			Networks: []Member{{Name: "n", Kind: Ethernet, Network: n, At: func() At { return At{} }}}})
		if _, err := s.Snapshot(file); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Restore(file); err != context.Canceled {
			t.Error("the driver is told", err)
		}
		if err := errors.Join(s.Wait(), n.Close(context.Background())); err != nil {
			t.Error(err)
		}
		if k, err := Resume(kept, twoCables(t, "s/2")); err != nil || !slices.Equal(k.Doubts, []string{HalfRestored}) {
			t.Errorf("the next run has %+v, %v", k, err)
		}
	})
}

// Nobody has to write to a pipe for it to be refused, and a device without end is not read.
func TestWhatIsNoFile(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{pipe, "/dev/zero", t.TempDir()} {
		said := make(chan error, 1)
		go func() { _, err := read(file); said <- err }()
		if err := await.Within(t, said, "an answer for "+file); err != ErrNoFile {
			t.Errorf("%s: %v", file, err)
		}
	}
}

// What is there is left as it is, and what could not be written leaves nothing.
func TestASnapshotIsANewFile(t *testing.T) {
	try(t, func(l *lab) {
		dir := l.TempDir()
		there, link := filepath.Join(dir, "there"), filepath.Join(dir, "link")
		if err := errors.Join(os.WriteFile(there, []byte("mine"), 0o600),
			os.Symlink(filepath.Join(dir, "none"), link)); err != nil {
			l.Fatal(err)
		}
		for file, want := range map[string]error{there: ErrExists, link: ErrExists,
			filepath.Join(dir, "none", "s"): ErrNoFile, filepath.Join(there, "s"): ErrNoFile,
			filepath.Join(dir, strings.Repeat("s", 300)): ErrNoFile} {
			if _, err := l.Snapshot(file); err != want {
				l.Errorf("%s: %v", file, err)
			}
		}
		file := filepath.Join(dir, "s")
		if _, err := l.Snapshot(file); err != nil {
			l.Fatal(err)
		}
		if is, err := os.Stat(file); err != nil || is.Mode() != 0o600 {
			l.Errorf("it is %v, %v", is, err)
		}
		all, err := os.ReadDir(dir)
		if b, _ := os.ReadFile(there); err != nil || len(all) != 3 || string(b) != "mine" {
			l.Errorf("there are %v, %v, and the old file has %q", all, err, b)
		}
	})
}

// Until it is whole there is nothing of its name, so a kill leaves no part of one. Who takes the name meanwhile keeps it.
func TestASnapshotIsThereAsAWhole(t *testing.T) {
	try(t, func(l *lab) {
		file := filepath.Join(l.TempDir(), "s")
		let := make(chan struct{})
		l.settle = func() { <-let }
		go l.Do(time.Time{}, out("a/1", true))
		synctest.Wait()
		wrote := make(chan error, 1)
		go func() { _, err := l.Snapshot(file); wrote <- err }()
		synctest.Wait()
		if _, err := os.Lstat(file); !errors.Is(err, fs.ErrNotExist) {
			l.Error("it is there before it is written:", err)
		}
		if err := os.WriteFile(file, []byte("mine"), 0o600); err != nil {
			l.Fatal(err)
		}
		close(let)
		if err := <-wrote; err != ErrExists {
			l.Error(err)
		}
		all, err := os.ReadDir(filepath.Dir(file))
		if b, _ := os.ReadFile(file); err != nil || len(all) != 1 || string(b) != "mine" {
			l.Errorf("there are %v, %v, and the other's file has %q", all, err, b)
		}
	})
}
