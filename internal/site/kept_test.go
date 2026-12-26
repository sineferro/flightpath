// SPDX-License-Identifier: Apache-2.0

package site

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/flightpath/fabric"
)

func twoCables(t *testing.T, second string) *fabric.Cables {
	t.Helper()
	c, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}, {A: end("b/1"), B: end(second), Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// What was accepted, and what was not, is so in the next run too.
func TestDoubtsAreKept(t *testing.T) {
	try(t, func(l *lab) {
		file := filepath.Join(l.TempDir(), "kept")
		l.Keep = file
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		l.Accept(l.State().Seq)
		if err := l.Start("n"); err != nil {
			l.Fatal(err)
		}
		l.engine.end <- errors.New("broken again")
		synctest.Wait()
		k, err := Resume(file, twoCables(t, "s/2"))
		if err != nil || !slices.Equal(k.Doubts, []string{NetworkFailed}) || !slices.Equal(k.Before, []string{NetworkFailed}) {
			l.Fatalf("%+v, %v", k, err)
		}
		k.Doubts, k.Before = []string{HalfRestored}, []string{Dropped}
		l.resume(k)
		if s := l.State(); !slices.Contains(s.Why, HalfRestored) || !slices.Contains(s.WhyBefore, Dropped) {
			l.Errorf("it goes on with %v and %v", s.Why, s.WhyBefore)
		}
	})
}

// A kill right after an answer loses nothing of what that said.
func TestKeptBeforeTheAnswer(t *testing.T) {
	try(t, func(l *lab) {
		l.Keep = filepath.Join(l.TempDir(), "kept")
		has := func(after string, waiting int, up bool, doubts ...string) {
			l.Helper()
			c := twoCables(t, "s/2")
			k, err := Resume(l.Keep, c)
			if err != nil || len(k.Waiting) != waiting || c.Save().Links[0].Up != up || !slices.Equal(k.Doubts, doubts) {
				l.Errorf("after %s there is %+v, %v", after, k, err)
			}
		}
		file := filepath.Join(l.TempDir(), "s")
		if _, err := l.Snapshot(file); err != nil {
			l.Fatal(err)
		}
		id := l.in(time.Hour, out("b/1", true))
		has("an act that waits", 1, true)
		if err := l.Cancel(id); err != nil {
			l.Fatal(err)
		}
		has("a cancel", 0, true)
		l.in(time.Hour, out("b/1", true))
		l.Clear()
		has("a clear", 0, true)
		if _, _, err := l.Do(time.Time{}, out("a/1", true)); err != nil {
			l.Fatal(err)
		}
		has("an act", 0, false)
		if _, err := l.Restore(file); err != nil {
			l.Fatal(err)
		}
		has("a restore", 0, true)
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		has("a failure", 0, true, NetworkFailed)
		l.Accept(l.State().Seq)
		has("an accept", 0, true)
	})
}

// A run that cannot keep what it is says so, and tries until it can.
func TestItIsNotKept(t *testing.T) {
	try(t, func(l *lab) {
		dir := filepath.Join(l.TempDir(), "later")
		l.Keep = filepath.Join(dir, "kept")
		if _, _, err := l.Do(time.Time{}, out("a/1", true)); err != nil {
			l.Error("the act was not done:", err)
		}
		synctest.Wait()
		if s := l.State(); !slices.Equal(s.Why, []string{WhyUnkept}) {
			l.Error("without a directory it is", s.Why)
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			l.Fatal(err)
		}
		l.advance(keepAgain)
		if s := l.State(); len(s.Why) > 0 {
			l.Error("with one it is", s.Why)
		}
		c := twoCables(t, "s/2")
		if _, err := Resume(l.Keep, c); err != nil || c.Save().Links[0].Up {
			l.Errorf("the next run has %+v, %v", c.Save(), err)
		}
	})
}

// The cables of another file are taken for nothing, and may be so where none was changed and no act waits.
func TestKeptOfOtherCables(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(*lab)
		want error
	}{
		{"in order", func(*lab) {}, nil},
		{"a cable out", func(l *lab) { l.Do(time.Time{}, out("a/1", true)) }, ErrKeptOther},
		{"no power", func(l *lab) { l.Do(time.Time{}, Act{FactAct: FactAct{Feed: &FeedAct{"a", false}}}) }, ErrKeptOther},
		{"an act that waits", func(l *lab) { l.in(time.Hour, out("a/1", true)) }, ErrKeptOther},
	} {
		t.Run(c.name, func(t *testing.T) {
			try(t, func(l *lab) {
				l.Keep = filepath.Join(l.TempDir(), "kept")
				l.store(false)
				c.do(l)
				other := twoCables(t, "s/3")
				k, err := Resume(l.Keep, other)
				if !errors.Is(err, c.want) || (k != nil) != (c.want == nil) {
					t.Errorf("%+v, %v", k, err)
				}
				if has := other.Save(); !has.Links[0].Up || !has.Power["a"] {
					t.Errorf("the cables are %+v", has)
				}
			})
		})
	}
}
