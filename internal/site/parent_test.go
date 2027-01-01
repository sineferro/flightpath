// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/network"
)

// Between a hold and its release nothing moves, and a snapshot can be taken.
func TestAHold(t *testing.T) {
	try(t, func(l *lab) {
		acted := make(chan struct{}, 1)
		act := func(isOut bool) {
			go func() {
				if _, _, err := l.Do(time.Time{}, out("a/1", isOut)); err != nil {
					l.Error(err)
				}
				acted <- struct{}{}
			}()
			synctest.Wait()
		}
		done := func() bool {
			synctest.Wait()
			select {
			case <-acted:
				return true
			default:
				return false
			}
		}
		hold, err := l.Hold()
		if err != nil {
			l.Fatal(err)
		}
		if _, err := l.Hold(); err != driven.ErrHeld || !hold.Until.Equal(l.Now().Add(holdLimit)) {
			l.Errorf("a second hold is %v, and the first %+v", err, hold)
		}
		act(true)
		for _, id := range []string{"", hold.ID} {
			if _, _, err := l.SnapshotBytes(id); err != nil || done() {
				l.Errorf("no snapshot under the hold %q, or the act was done: %v", id, err)
			}
		}
		if _, _, err := l.SnapshotBytes("another"); err != driven.ErrNotHeld {
			l.Error("a snapshot under the hold of another:", err)
		}
		if _, err := l.Snapshot(filepath.Join(l.TempDir(), "s"), ""); err != nil {
			l.Error(err)
		}
		if err := l.Release("another"); err != driven.ErrNotHeld || done() {
			l.Error("another released it:", err)
		}
		if err := l.Release(hold.ID); err != nil || !done() {
			l.Error("an act waits after the release", err)
		}
		if hold, err = l.Hold(); err != nil {
			l.Fatal(err)
		}
		act(false)
		time.Sleep(holdLimit - time.Nanosecond)
		if done() {
			l.Error("the hold ended early")
		}
		time.Sleep(time.Nanosecond)
		if !done() {
			l.Error("a hold does not end by itself")
		}
		if _, _, err := l.SnapshotBytes(hold.ID); err != driven.ErrNotHeld {
			l.Error("a snapshot under a hold that is over:", err)
		}
	})
}

// parented is a driven site of one cable, whose parent lives by the clock that is given.
func parented(t *testing.T) (*Site, *clock.Driven) {
	t.Helper()
	cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	base := clock.NewDriven(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	parent := NewParent(base, time.Minute)
	n := started(t, cables)
	ctx, cancel := context.WithCancel(t.Context())
	s := New(ctx, Config{Cables: cables, Clock: parent.Time, HasPort: func(_, _ fabric.End) bool { return true },
		Parent:   parent,
		Networks: []Member{{Name: "n", Network: n, At: func() At { return At{} }}}})
	t.Cleanup(func() { cancel(); s.Wait(); n.Close(context.Background()) })
	return s, base
}

// started is a network that is up.
func started(t *testing.T, cables *fabric.Cables) *network.Network {
	t.Helper()
	e := &engine{}
	n, report := network.New(network.Site{Source: cables}, e, nil)
	e.Report = report
	if err := n.StartAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	return n
}

func factsOf(number uint64, user string) fabricapi.SetFacts {
	return fabricapi.SetFacts{Number: number, State: fabricapi.FactsState{
		Links:      []fabricapi.FactsLink{{A: "a/1", B: "s/1"}},
		Enclosures: map[string]fabricapi.FactsEnclosure{"a": {Powered: true}, "s": {Powered: true}},
		NVLink:     &fabricapi.FactsNVLink{BMCs: map[string]fabricapi.BMC{"a": {User: user}}}}}
}

// Where a plug can go depends on its cable, which the facts of a parent and an act say.
func TestAPlugCanGoByItsCable(t *testing.T) {
	s, _ := parented(t)
	var asked [][2]string
	s.HasPort = func(cable, to fabric.End) bool {
		asked = append(asked, [2]string{text(cable), text(to)})
		return false
	}
	f := factsOf(1, "u")
	f.State.Links[0].To = "s/2"
	if _, err := s.SetFacts(f); err != ErrUnknown || !slices.Equal(asked, [][2]string{{"a/1", "s/2"}}) {
		t.Error(err, asked)
	}
}

// Facts with a right number, and every other call of a parent, say that it is there.
func TestAParentIsHeardByItsCalls(t *testing.T) {
	s, base := parented(t)
	file := filepath.Join(t.TempDir(), "s")
	var hold driven.Hold
	refused := factsOf(2, "u")
	refused.State.Links = nil
	set := func(f fabricapi.SetFacts) func() error { return func() error { _, err := s.SetFacts(f); return err } }
	for _, c := range []struct {
		what  string
		call  func() error
		fails bool
		heard bool
	}{
		{"facts", set(factsOf(1, "u")), false, true},
		{"a repeat", set(factsOf(1, "u")), false, true},
		{"facts that are refused", set(refused), true, true},
		{"facts out of step", set(factsOf(7, "u")), true, false},
		{"a line", func() error {
			return s.SetLine(fabricapi.Line{Number: 1, Epoch: base.Now(), Site: base.Now()})
		}, false, true},
		{"a line out of step", func() error { return s.SetLine(fabricapi.Line{Number: 1}) }, true, false},
		{"a hold", func() (err error) { hold, err = s.Hold(); return err }, false, true},
		{"a snapshot", func() error { _, err := s.Snapshot(file, hold.ID); return err }, false, true},
		{"a release", func() error { return s.Release(hold.ID) }, false, true},
		{"a release of no hold", func() error { return s.Release(hold.ID) }, true, false},
		{"a restore", func() error { _, err := s.Restore(file); return err }, false, true},
	} {
		base.Advance(time.Minute)
		if !s.Parent.heard.Silent() {
			t.Fatal("it is not silent after a minute, before", c.what)
		}
		if err := c.call(); (err != nil) != c.fails {
			t.Fatalf("%s: %v", c.what, err)
		}
		if s.Parent.heard.Silent() == c.heard {
			t.Errorf("after %s it is heard: %t", c.what, !c.heard)
		}
	}
}

// Its own hold has the facts wait, and it waits for their answer.
func TestAParentThatWaitsIsNotMissed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, base := parented(t)
		hold, err := s.Hold()
		if err != nil {
			t.Fatal(err)
		}
		set := make(chan error, 1)
		go func() { _, err := s.SetFacts(factsOf(1, "u")); set <- err }()
		synctest.Wait()
		base.Advance(time.Hour)
		if st := s.State(); !st.Valid {
			t.Error("it is missed while its call waits:", st.Why)
		}
		if err := errors.Join(s.Release(hold.ID), <-set); err != nil {
			t.Error(err)
		}
	})
}

// That the run has no parent is an event, and so is that it has one again: a client that waits for changes learns of both.
func TestTheSilenceOfAParentIsAnEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, base := parented(t)
		first := s.State()
		if !first.Valid {
			t.Fatal(first.Why)
		}
		next := func(after uint64, value string, valid bool) uint64 {
			t.Helper()
			wait := duration.Of(time.Minute)
			c, err := s.Changes(t.Context(), eventlog.Query{After: after, Max: 10, Wait: wait})
			if err != nil || len(c.Events) != 1 || c.Events[0].Kind != NoParent || c.Events[0].Value != value {
				t.Fatalf("after %d comes %+v, %v; want %s", after, c.Events, err, value)
			}
			if is := s.State(); is.Valid != valid || slices.Contains(is.Why, WhyNoParent) == valid || is.Seq != c.Next {
				t.Errorf("at %s it is valid %t by %v, at %d after %d", value, is.Valid, is.Why, is.Seq, c.Next)
			}
			return c.Next
		}
		go func() { time.Sleep(time.Second); base.Advance(time.Minute) }()
		seq := next(first.Seq, "on", false)
		go func() {
			time.Sleep(time.Second)
			s.SetLine(fabricapi.Line{Number: 1, Epoch: base.Now(), Site: base.Now()})
		}()
		next(seq, "off", true)
	})
}

// However many networks there are, they have one length of time to take the facts.
func TestNetworksSettleSideBySide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}})
		if err != nil {
			t.Fatal(err)
		}
		parent := NewParent(clock.Real(), time.Minute)
		var all []Member
		for _, name := range []string{"n1", "n2", "n3"} {
			n := started(t, cables)
			defer n.Close(context.Background())
			at := func() At { return At{} }
			all = append(all, Member{Name: name, Network: n, At: at, Settle: func(ctx context.Context) error {
				if name != "n2" {
					<-ctx.Done()
				}
				return ctx.Err()
			}})
		}
		ctx, cancel := context.WithCancel(t.Context())
		s := New(ctx, Config{Cables: cables, Clock: parent.Time, Parent: parent, Networks: all})
		began := time.Now()
		set, err := s.SetFacts(factsOf(1, "u"))
		if want := map[string]bool{"n1": false, "n2": true, "n3": false}; err != nil || !maps.Equal(set.Settled, want) {
			t.Errorf("%+v, %v", set, err)
		}
		if took := time.Since(began); took != answerLimit {
			t.Errorf("it took %v, want %v", took, answerLimit)
		}
		cancel()
		if err := s.Wait(); err != nil {
			t.Error(err)
		}
	})
}

// The logins of a state that is refused are not taken.
func TestARefusedStateHasNoBMCs(t *testing.T) {
	s, _ := parented(t)
	if _, err := s.SetFacts(factsOf(1, "kept")); err != nil {
		t.Fatal(err)
	}
	other := factsOf(2, "refused")
	other.State.Links = nil
	if _, err := s.SetFacts(other); err == nil {
		t.Fatal("another site is taken")
	}
	if b, _ := s.Parent.BMC("a"); b.User != "kept" {
		t.Error("the login is of", b.User)
	}
}

// A line that jumps past an act that waits has it done.
func TestALineThatJumpsDoesWhatWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, base := parented(t)
		id, _, err := s.Do(s.Now().Add(time.Hour), Act{Fault: &FaultAct{Network: "n", Fault: fabric.Fault{Kind: fabric.APIDown}}})
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		for n, ahead := range []time.Duration{0, 2 * time.Hour} {
			l := fabricapi.Line{Number: uint64(n + 1), Epoch: base.Now(), Site: s.Now().Add(ahead), Scale: 1}
			if err := s.SetLine(l); err != nil {
				t.Fatal(err)
			}
		}
		synctest.Wait()
		if _, all := s.Schedule(); len(all) != 0 {
			t.Error("the act waits still:", id)
		}
	})
}

// The first line says where the time begins, and no time passes by it.
func TestWhatWaitsMovesWithTheFirstLine(t *testing.T) {
	for _, years := range []int{-30, 10} {
		synctest.Test(t, func(t *testing.T) {
			s, base := parented(t)
			id, _, err := s.Do(s.Now().Add(10*time.Second), Act{Fault: &FaultAct{Network: "n",
				Fault: fabric.Fault{Kind: fabric.APIDown}, On: true}})
			if err != nil {
				t.Fatal(err)
			}
			base.Advance(3 * time.Second)
			at := base.Now().AddDate(years, 0, 0)
			if err := s.SetLine(fabricapi.Line{Number: 1, Epoch: base.Now(), Site: at, Scale: 2}); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
			if _, all := s.Schedule(); len(all) != 1 || all[0].ID != id || !all[0].Due.Equal(at.Add(7*time.Second)) {
				t.Errorf("%d years off, 7 s before its time at %v: %+v", years, at, all)
			}
			base.Advance(3500 * time.Millisecond)
			synctest.Wait()
			if _, all := s.Schedule(); len(all) != 0 {
				t.Errorf("%d years off, it waits still: %+v", years, all)
			}
		})
	}
}

// An act that waits for a hold is let go where the site ends, and nothing is held after that.
func TestAHoldEndsWithTheSite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}})
		if err != nil {
			t.Fatal(err)
		}
		k := &keeper{T: t}
		n, _ := network.New(network.Site{Source: cables}, &engine{}, k)
		defer n.Close(context.Background())
		ctx, cancel := context.WithCancel(t.Context())
		s := New(ctx, Config{Cables: cables, Networks: []Member{{Name: "n", Network: n, At: func() At { return At{} }}}})
		if _, err := s.Hold(); err != nil {
			t.Fatal(err)
		}
		acted := make(chan error, 1)
		go func() { _, _, err := s.Do(time.Time{}, out("a/1", true)); acted <- err }()
		synctest.Wait()
		cancel()
		if err := <-acted; err == nil {
			t.Error("the act was done under the hold")
		}
		if err := s.Wait(); err != nil || k.held {
			t.Error("it is held after the end, or", err)
		}
	})
}

// What a network owns does not change while the site is held.
func TestAHoldHoldsWhatNetworksOwn(t *testing.T) {
	cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	k := &keeper{T: t}
	n, _ := network.New(network.Site{Source: cables}, &engine{}, k)
	t.Cleanup(func() { n.Close(context.Background()) })
	s := New(t.Context(), Config{Cables: cables, Networks: []Member{{Name: "n", Network: n, At: func() At { return At{} }}}})
	hold, err := s.Hold()
	if err != nil || !k.held {
		t.Fatal("it is not held, or", err)
	}
	if err := s.Release(hold.ID); err != nil || k.held {
		t.Error("it is held after the release")
	}
}
