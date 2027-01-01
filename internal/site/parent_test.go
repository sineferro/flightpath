// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/clock"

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
		for range 2 { // a repeat of a hold is none
			if err := l.Hold(); err != nil {
				l.Fatal(err)
			}
		}
		act(true)
		if _, _, err := l.SnapshotBytes(); err != nil || done() {
			l.Error("no snapshot while it is held, or the act was done", err)
		}
		if _, err := l.Snapshot(filepath.Join(l.TempDir(), "s")); err != nil {
			l.Error(err)
		}
		l.Release()
		l.Release()
		if !done() {
			l.Error("an act waits after the release")
		}
		if err := l.Hold(); err != nil {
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
	line := NewLine(base)
	n, report := network.New(network.Site{Source: cables}, &engine{}, nil)
	report.Up()
	ctx, cancel := context.WithCancel(t.Context())
	s := New(ctx, Config{Cables: cables, Clock: line, HasPort: func(fabric.End) bool { return true },
		Parent:   &Parent{Silence: time.Minute, Base: base, Time: line},
		Networks: []Member{{Name: "n", Network: n, At: func() At { return At{} }}}})
	t.Cleanup(func() { cancel(); s.Wait() })
	return s, base
}

func factsOf(number uint64, user string) fabricapi.SetFacts {
	return fabricapi.SetFacts{Number: number, State: fabricapi.FactsState{
		Links:      []fabricapi.FactsLink{{A: "a/1", B: "s/1", Up: true}},
		Enclosures: map[string]fabricapi.FactsEnclosure{"a": {Powered: true}, "s": {Powered: true}},
		BMCs:       map[string]fabricapi.BMC{"a": {User: user}}}}
}

// Facts that are taken, and their repeat, say that the parent is there.
func TestAParentIsHeardByItsFacts(t *testing.T) {
	s, base := parented(t)
	for _, what := range []string{"facts", "a repeat"} {
		base.Advance(time.Minute)
		if !s.Parent.silent() {
			t.Fatal("it is not silent after a minute")
		}
		if _, err := s.SetFacts(factsOf(1, "u")); err != nil {
			t.Fatal(err)
		}
		if s.Parent.silent() {
			t.Error("silent after", what)
		}
	}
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
		ahead := fabricapi.Line{Number: 1, Epoch: base.Now(), Site: s.Now().Add(2 * time.Hour), Scale: 1}
		if err := s.SetLine(ahead); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if _, all := s.Schedule(); len(all) != 0 {
			t.Error("the act waits still:", id)
		}
	})
}

// A hold of a site that is held is the same one, which gets no more time.
func TestAHoldGetsNoMoreTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := parented(t)
		if err := s.Hold(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(holdLimit - time.Second)
		if err := s.Hold(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if s.isHeld() {
			t.Error("it is held still")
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
	if err := s.Hold(); err != nil || !k.held {
		t.Fatal("it is not held, or", err)
	}
	s.Release()
	if k.held {
		t.Error("it is held after the release")
	}
}
