// SPDX-License-Identifier: Apache-2.0

// Package fabrictest holds a server of the API of package fabricapi to what a program that drives it may rely on, as tests
// that run on any of them.
//
// What came of an act is waited for, in the status and the changes, and never taken from the answer or from the next read: a
// server may do it later. A clock's scale and a snapshot may be refused, and what needs one is skipped then.
//
// Questions in GraphQL are not asked here: a server need not answer them.
package fabrictest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock"

	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/held"
)

// Rig is a server just started: all cables in, power everywhere, no fault and no hold. It has two cables at least. Where it
// has several networks, an act on one is held to leave the others alone.
type Rig struct {
	Client *fabricapi.Client
	// Fault is one that a network of it takes. On is passed over.
	Fault fabricapi.FaultAct
	// Elsewhere is a free port of a switch, as 'enclosure/port', in another network than that of the first cable. It is "" for a
	// server with one network, which is not held to what is of two.
	Elsewhere string
	// Clock is that of the server's computer, where the server was given one that stands until it is advanced. It is nil for a
	// server by the real time, and what takes long is skipped then.
	Clock *clock.Driven
	// Restart has the server end in order and begin anew on the same files, and gives a client of the new one. What needs it is
	// skipped where it is nil.
	Restart func(t *testing.T) *fabricapi.Client
	// Device is the name of an enclosure that QEMU runs, which is the end 'b' of the first cable, "" where there is none.
	// A run with one goes by the real time and is in no snapshot, so what needs another is skipped.
	Device string
	// Guest has the guest of the device come to a state, in a life of its enclosure: 'ready' as it says that it is up,
	// 'booting' as it restarts itself, 'halted' as it shuts down and 'failed' as its QEMU ends. It is said to be ready once
	// in each life that it is given, and once more after each restart of its own.
	Guest func(t *testing.T, life int, state string)
}

// limit is how long anything may take, which only a broken server comes to.
const limit = 30 * time.Second

// Run runs every behaviour that applies to a free or a driven run, as its status says, each on a rig of its own. It gives what
// was skipped because the server refused it, or the Rig has not what it takes.
func Run(t *testing.T, start func(t *testing.T) Rig) (skipped []string) {
	t.Helper()
	for _, b := range []struct {
		name string
		when string // "free", "driven" or "" for both
		run  func(*rig)
	}{
		{"its events are numbered without gaps", "", eventsNumbered},
		{"a wait for changes ends with what happens", "", waitEnds},
		{"a cable that is pulled is out until it is put back", "", cableOut},
		{"a cable that is pulled and without power is out all the same", "", pulledDark},
		{"a plug in a port of another network has its link down until it is back", "", elsewhere},
		{"an enclosure without power takes its cables down from either end", "", powerOff},
		{"a fault is there until it is mended, on its network alone", "", faults},
		{"a fault of a network that is not there is refused", "", faultRefused},
		{"a hold has nothing move until its release", "", holds},
		{"a snapshot under a hold does not wait, and one that is not under it is refused", "", holdSnapshots},
		{"a restore waits for the end of a hold", "", holdRestores},
		{"a hold ends by itself", "", holdEnds},
		{"an act waits for its instant, and is not done if it is taken back", "", schedules},
		{"a run is accepted by its own number alone", "", accepts},
		{"a server that begins anew is another run, and its facts begin at 1", "", restarts},
		{"a parent that is silent is missed until it is heard", "driven", silences},
		{"a free run refuses what a parent sends", "free", freeRefuses},
		{"a driven run refuses acts on cables and power", "driven", drivenRefuses},
		{"the facts are numbered from 1, and the last again is no act", "driven", numbered},
		{"a line is taken where its number is higher, and the last again", "driven", lineNumbered},
		{"the time goes by the line", "driven", lineMoves},
		{"a line can have the time stand", "driven", lineStands},
		{"a snapshot has faults and cables, and its check changes nothing", "", snapshots},
		{"what is no snapshot is refused and changes nothing", "", notSnapshot},
		{"a device has a carrier at its cable while it is ready, and else says by what it has none", "", deviceCarrier},
		{"a device that failed stays in why until it is accepted", "", deviceFails},
		{"a run with a device refuses a snapshot and a restore", "", deviceSnapshots},
		{"a run with a device refuses a line by which the time goes otherwise", "driven", deviceLines},
	} {
		t.Run(b.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			r := &rig{T: t, Rig: start(t), ctx: ctx, skipped: &skipped, name: b.name}
			first := r.status()
			r.driven = first.Mode == "driven"
			if b.when != "" && b.when != first.Mode {
				return
			}
			r.first = first
			if r.Device != "" {
				r.first = r.boot()
			}
			b.run(r)
		})
	}
	return skipped
}

type rig struct {
	*testing.T
	Rig
	ctx     context.Context
	first   fabricapi.Status
	driven  bool
	number  uint64 // of the last facts
	name    string
	step    time.Duration // by which a clock that stands went on last
	skipped *[]string
}

func (r *rig) must(err error) {
	r.Helper()
	if err != nil {
		r.Fatal(err)
	}
}

// may skips the behaviour where the server refused a call that it may refuse.
func (r *rig) may(err error) {
	r.Helper()
	if no, is := errors.AsType[*fabricapi.Refused](err); is {
		*r.skipped = append(*r.skipped, r.name)
		r.Skip("refused: ", no.Reason)
	}
	r.must(err)
}

// need skips the behaviour where the Rig has not what it takes.
func (r *rig) need(has bool, what string) {
	r.Helper()
	if !has {
		*r.skipped = append(*r.skipped, r.name)
		r.Skip("the rig has no ", what)
	}
}

// now is the time of the server's computer.
func (r *rig) now() time.Time {
	if r.Clock != nil {
		return r.Clock.Now()
	}
	return clock.Real().Now()
}

// passes has a clock that stands go on, which it does again with each wait for what comes of that: a server may begin to count a
// moment later. The real one goes on by itself.
func (r *rig) passes(d time.Duration) {
	if r.Clock != nil {
		r.step = d
		r.Clock.Advance(d)
	}
}

// waits is for more to come after a number.
func (r *rig) waits(after uint64) eventlog.Changes[fabricapi.Event] {
	r.Helper()
	c := r.changes(after, time.Second)
	if len(c.Events) == 0 && r.step > 0 {
		r.Clock.Advance(r.step)
	}
	return c
}

// refused gives the number that the refusal says is expected.
func (r *rig) refused(what string, err error, reason string) (expected uint64) {
	r.Helper()
	no, is := errors.AsType[*fabricapi.Refused](err)
	if !is {
		r.Fatalf("%s: %v, want the refusal %q", what, err, reason)
	}
	if reason != "" && no.Reason != reason {
		r.Errorf("%s: refused as %q, want %q", what, no.Reason, reason)
	}
	return no.Expected
}

func (r *rig) status() fabricapi.Status {
	r.Helper()
	s, err := r.Client.Status(r.ctx)
	r.must(err)
	return s
}

func (r *rig) changes(after uint64, wait time.Duration) eventlog.Changes[fabricapi.Event] {
	r.Helper()
	c, err := r.Client.Changes(r.ctx, after, wait)
	r.must(err)
	return c
}

// until waits for the status to be as said.
func (r *rig) until(what string, is func(fabricapi.Status) bool) fabricapi.Status {
	r.Helper()
	for {
		s := r.status()
		if is(s) {
			return s
		}
		if r.ctx.Err() != nil {
			r.Fatal("never: ", what)
		}
		r.waits(s.Seq)
	}
}

// event waits for a change after a number with a key and a value.
func (r *rig) event(after uint64, key, value string) fabricapi.Event {
	r.Helper()
	for {
		c := r.waits(after)
		if !c.Whole {
			r.Fatalf("the changes after %d are not whole", after)
		}
		for _, e := range c.Events {
			if e.Key == key && e.Value == value {
				return e
			}
		}
		if r.ctx.Err() != nil {
			r.Fatalf("no change of %s to %s", key, value)
		}
		after = c.Next
	}
}

// facts is all of the run as a parent says it: as the status has it.
func (r *rig) facts(s fabricapi.Status) fabricapi.FactsState {
	state := fabricapi.FactsState{Enclosures: map[string]fabricapi.FactsEnclosure{}}
	for _, l := range s.Facts.Links {
		state.Links = append(state.Links, fabricapi.FactsLink{A: l.A, B: l.B, Out: s.Facts.Paths[l.A].Out, To: l.To,
			Loss: l.Loss, Delay: l.Delay})
	}
	for name, e := range s.Enclosures {
		state.Enclosures[name] = fabricapi.FactsEnclosure{Powered: e.Powered, Life: e.Life}
	}
	return state
}

func (r *rig) set(state fabricapi.FactsState) fabricapi.Set {
	r.Helper()
	r.number++
	answer, err := r.Client.SetFacts(r.ctx, fabricapi.SetFacts{Number: r.number, State: state})
	r.must(err)
	return answer
}

// pull has the first cable out or in, by what the run takes.
func (r *rig) pull(out bool) {
	r.Helper()
	name := r.first.Facts.Links[0].A
	if !r.driven {
		r.must(r.Client.PullCable(r.ctx, name, out))
		return
	}
	state := r.facts(r.first)
	state.Links[0].Out = out
	r.set(state)
}

// power switches an enclosure, by what the run takes. A device has its state by it, and its guest comes up again.
func (r *rig) power(enclosure string, on bool) {
	r.Helper()
	before := r.status().Seq
	r.switches(enclosure, on)
	switch {
	case enclosure != r.Device:
	case on:
		r.device(before, "booting")
		r.boot()
	default:
		r.device(before, "off")
	}
}

func (r *rig) switches(enclosure string, on bool) {
	r.Helper()
	if !r.driven {
		r.must(r.Client.SwitchPower(r.ctx, enclosure, on))
		return
	}
	state := r.facts(r.first)
	e := state.Enclosures[enclosure]
	e.Powered = on
	if on {
		e.Life++
	}
	state.Enclosures[enclosure] = e
	r.set(state)
}

func of(end string) string {
	for i := range end {
		if end[i] == '/' {
			return end[:i]
		}
	}
	return end
}

// cable is the name of the first cable.
func (r *rig) cable() string { return r.first.Facts.Links[0].A }

func up(s fabricapi.Status, i int) bool { return s.Facts.Links[i].Up }

func (r *rig) fault(on bool) {
	r.Helper()
	f := r.Fault
	f.On = on
	r.must(r.Client.Fault(r.ctx, f))
}

func (r *rig) hasFault(s fabricapi.Status) bool {
	return slices.Contains(s.Networks[r.Fault.Network].Faults, r.Fault.Fault)
}

func (r *rig) faultKey() string {
	key := r.Fault.Network + "/" + string(r.Fault.Kind)
	if r.Fault.Of != "" {
		key += "/" + r.Fault.Of
	}
	return key
}

// meanwhile does f beside the behaviour, which ends only once it is over.
func (r *rig) meanwhile(f func()) {
	group, _ := held.New(r.ctx)
	r.Cleanup(group.Wait)
	group.Go(f)
}

func eventsNumbered(r *rig) {
	r.pull(true)
	r.until("the cable is out", func(s fabricapi.Status) bool { return !up(s, 0) })
	r.fault(true)
	r.until("the fault is there", r.hasFault)
	r.pull(false)
	s := r.until("the cable is in", func(s fabricapi.Status) bool { return up(s, 0) })
	all := r.changes(0, 0)
	if !all.Whole || all.Run != s.Run || uint64(len(all.Events)) != all.Next || all.Next < s.Seq {
		r.Fatalf("the changes are whole %t, of run %q up to %d with %d events, and the status is of %q at %d",
			all.Whole, all.Run, all.Next, len(all.Events), s.Run, s.Seq)
	}
	for i, e := range all.Events {
		if e.Seq != uint64(i+1) {
			r.Errorf("event %d is numbered %d", i+1, e.Seq)
		}
	}
	if rest := r.changes(2, 0); len(rest.Events) == 0 || rest.Events[0].Seq != 3 {
		r.Errorf("after 2 comes %+v", rest.Events)
	}
	if none := r.changes(all.Next, 0); len(none.Events) != 0 || !none.Whole || none.Next != all.Next {
		r.Errorf("after the last is %+v", none)
	}
	if past := r.changes(all.Next+1, 0); past.Whole {
		r.Error("a number past the last is whole")
	}
}

func waitEnds(r *rig) {
	last := r.changes(0, 0).Next
	got := make(chan eventlog.Changes[fabricapi.Event], 1)
	failed := make(chan error, 1)
	r.meanwhile(func() {
		c, err := r.Client.Changes(r.ctx, last, time.Minute)
		failed <- err
		got <- c
	})
	r.pull(true)
	r.must(<-failed)
	if c := <-got; len(c.Events) == 0 {
		r.Error("the wait ended with nothing")
	}
}

func cableOut(r *rig) {
	name, b := r.cable(), r.first.Facts.Links[0].B
	r.pull(true)
	r.event(r.first.Seq, "path/"+name, "out")
	r.event(r.first.Seq, "link/"+name, "down")
	s := r.until("the cable is out", func(s fabricapi.Status) bool { return !up(s, 0) })
	if l := s.Facts.Links[0]; l.A != name || l.B != b || !s.Facts.Paths[name].Out {
		r.Errorf("pulled, it is %+v and %+v", l, s.Facts.Paths[name])
	}
	if !up(s, 1) {
		r.Error("another cable is down too")
	}
	r.pull(true) // a repeat
	r.pull(false)
	r.event(s.Seq, "link/"+name, "up")
	s2 := r.until("the cable is in", func(s fabricapi.Status) bool { return up(s, 0) })
	if s2.Facts.Paths[name].Out {
		r.Error("put back, its path is out")
	}
	var told []string
	for _, e := range r.changes(s.Seq, 0).Events {
		if e.Key == "path/"+name || e.Key == "link/"+name {
			told = append(told, e.Value)
		}
	}
	slices.Sort(told)
	if !slices.Equal(told, []string{"in", "up"}) {
		r.Errorf("a repeat and the way back are told as %q", told)
	}
}

func pulledDark(r *rig) {
	name, box := r.cable(), of(r.first.Facts.Links[0].B)
	r.pull(true)
	r.first = r.until("the cable is out", func(s fabricapi.Status) bool { return !up(s, 0) })
	r.power(box, false)
	r.first = r.until("it is dark", func(s fabricapi.Status) bool { return !s.Enclosures[box].Powered })
	why := r.first.Facts.Links[0].Why
	if !r.first.Facts.Paths[name].Out || !slices.Contains(why, fabricapi.Cause{Cause: "path-out"}) ||
		!slices.Contains(why, fabricapi.Cause{Enclosure: box, Cause: "no-power"}) {
		r.Errorf("pulled and dark, it is out %t, by %+v", r.first.Facts.Paths[name].Out, why)
	}
	r.power(box, true)
	s := r.until("it is lit", func(s fabricapi.Status) bool { return s.Enclosures[box].Powered })
	if up(s, 0) || !s.Facts.Paths[name].Out {
		r.Error("with power again the pulled cable is in")
	}
}

func elsewhere(r *rig) {
	if r.Elsewhere == "" {
		return
	}
	name, b := r.cable(), r.first.Facts.Links[0].B
	move := func(to string) {
		r.Helper()
		if !r.driven {
			r.must(r.Client.MovePlug(r.ctx, name, to))
			return
		}
		state := r.facts(r.first)
		state.Links[0].To = to
		r.set(state)
	}
	move(r.Elsewhere)
	r.event(r.first.Seq, "link/"+name, "down")
	s := r.until("the link is down", func(s fabricapi.Status) bool { return !up(s, 0) })
	if l := s.Facts.Links[0]; l.To != r.Elsewhere || len(l.Why) == 0 || s.Facts.Paths[name].Out {
		r.Errorf("with its plug elsewhere it is %+v", l)
	}
	move(b)
	r.event(s.Seq, "link/"+name, "up")
	r.until("the link is up", func(s fabricapi.Status) bool { return up(s, 0) })
}

func powerOff(r *rig) {
	l := r.first.Facts.Links[0]
	seq := r.first.Seq
	for _, box := range []string{of(l.A), of(l.B)} {
		r.power(box, false)
		r.event(seq, "link/"+l.A, "down")
		s := r.until("it is dark", func(s fabricapi.Status) bool { return !s.Enclosures[box].Powered && !up(s, 0) })
		why := s.Facts.Links[0].Why
		if !slices.Contains(why, fabricapi.Cause{Enclosure: box, Cause: "no-power"}) {
			r.Errorf("%s dark: the cable is down by %+v", box, why)
		}
		if s.Facts.Feeds[box].On {
			r.Errorf("%s dark: its feed is on", box)
		}
		life := s.Enclosures[box].Life
		r.power(box, true)
		s = r.until("it is lit", func(s fabricapi.Status) bool { return s.Enclosures[box].Powered && up(s, 0) })
		if s.Enclosures[box].Life != life+1 {
			r.Errorf("%s has its life %d after %d", box, s.Enclosures[box].Life, life)
		}
		seq = s.Seq
		r.first = s
	}
}

func faults(r *rig) {
	r.fault(true)
	r.event(r.first.Seq, r.faultKey(), "on")
	s := r.until("the fault is there", r.hasFault)
	for name, n := range s.Networks {
		if name != r.Fault.Network && len(n.Faults) > 0 {
			r.Errorf("%s has the faults %v, of an act on %s", name, n.Faults, r.Fault.Network)
		}
	}
	r.fault(true) // a repeat
	r.fault(false)
	r.event(s.Seq, r.faultKey(), "off")
	r.until("the fault is gone", func(s fabricapi.Status) bool { return !r.hasFault(s) })
	var told []string
	for _, e := range r.changes(s.Seq, 0).Events {
		if e.Key == r.faultKey() {
			told = append(told, e.Value)
		}
	}
	if !slices.Equal(told, []string{"off"}) {
		r.Errorf("a repeat and the mending are told as %q", told)
	}
}

func faultRefused(r *rig) {
	f := r.Fault
	f.Network, f.On = "no-such-network", true
	r.refused("a fault of no network", r.Client.Fault(r.ctx, f), "invalid")
}

func holds(r *rig) {
	r.refused("the release of no hold", r.Client.Release(r.ctx, "no-such-hold"), "not-held")
	hold := r.hold()
	_, err := r.Client.Hold(r.ctx)
	r.refused("a second hold", err, "held")
	done := make(chan error, 1)
	name := r.cable()
	r.meanwhile(func() {
		var err error
		if r.driven {
			state := r.facts(r.first)
			state.Links[0].Out = true
			_, err = r.Client.SetFacts(r.ctx, fabricapi.SetFacts{Number: 1, State: state})
		} else {
			err = r.Client.PullCable(r.ctx, name, true)
		}
		done <- err
	})
	r.stays("the cable is in under the hold", func(s fabricapi.Status) bool { return up(s, 0) })
	r.refused("the release of another hold", r.Client.Release(r.ctx, hold.ID+"0"), "not-held")
	r.must(r.Client.Release(r.ctx, hold.ID))
	r.must(<-done)
	r.until("the act is done", func(s fabricapi.Status) bool { return !up(s, 0) })
	r.refused("the release again", r.Client.Release(r.ctx, hold.ID), "not-held")
	if next := r.hold(); next.ID == hold.ID {
		r.Errorf("two holds have the id %q", next.ID)
	}
}

// stays looks as often as has a server that does not wait show what it did.
func (r *rig) stays(what string, is func(fabricapi.Status) bool) {
	r.Helper()
	for range 30 {
		if !is(r.status()) {
			r.Fatal("no longer: ", what)
		}
	}
}

func holdSnapshots(r *rig) {
	hold := r.hold()
	snap, err := r.Client.Snapshot(r.ctx, hold.ID)
	r.may(err)
	if len(snap.Snapshot) == 0 {
		r.Error("the snapshot is empty")
	}
	done := make(chan error, 1)
	r.meanwhile(func() { // an act that waits has the snapshot wait no more than it
		f := r.Fault
		f.On = true
		done <- r.Client.Fault(r.ctx, f)
	})
	_, err = r.Client.Snapshot(r.ctx, hold.ID)
	r.must(err)
	_, err = r.Client.Snapshot(r.ctx, hold.ID+"0")
	r.refused("a snapshot under another hold", err, "not-held")
	r.must(r.Client.Release(r.ctx, hold.ID))
	r.must(<-done)
	_, err = r.Client.Snapshot(r.ctx, hold.ID)
	r.refused("a snapshot after the release", err, "not-held")
}

func holdRestores(r *rig) {
	r.fault(true)
	r.until("the fault is there", r.hasFault)
	snap, err := r.Client.Snapshot(r.ctx, "")
	r.may(err)
	r.fault(false)
	none := func(s fabricapi.Status) bool { return !r.hasFault(s) }
	r.until("the fault is gone", none)
	hold := r.hold()
	done := make(chan error, 1)
	r.meanwhile(func() {
		_, err := r.Client.Restore(r.ctx, snap.Snapshot)
		done <- err
	})
	r.stays("there is no fault under the hold", none)
	r.must(r.Client.Release(r.ctx, hold.ID))
	r.must(<-done)
	r.until("the fault is back", r.hasFault)
}

func holdEnds(r *rig) {
	r.need(r.Clock != nil, "clock")
	hold := r.hold()
	done := make(chan error, 1)
	r.meanwhile(func() {
		f := r.Fault
		f.On = true
		done <- r.Client.Fault(r.ctx, f)
	})
	r.passes(hold.Lasts.Duration - time.Second)
	r.stays("nothing moves before the end", func(s fabricapi.Status) bool { return !r.hasFault(s) })
	r.passes(time.Second)
	r.must(<-done)
	r.until("the act is done", r.hasFault)
	r.refused("the release of a hold that is over", r.Client.Release(r.ctx, hold.ID), "not-held")
}

func schedules(r *rig) {
	const act = "networks-fault"
	on, off := r.Fault, r.Fault
	on.On, off.On = true, false
	id, err := r.Client.Later(r.ctx, act, on, time.Millisecond)
	r.must(err)
	r.passes(time.Second)
	if e := r.event(r.first.Seq, r.faultKey(), "on"); e.ActID != id {
		r.Errorf("the event has the act %d, want %d", e.ActID, id)
	}
	r.until("the fault is there", r.hasFault)
	next, err := r.Client.Later(r.ctx, act, off, time.Hour)
	r.must(err)
	s, err := r.Client.Schedule(r.ctx)
	r.must(err)
	if len(s.Entries) != 1 || s.Entries[0].ID != next || next == id || s.Entries[0].Act != act ||
		s.Entries[0].Due.Sub(s.Now) > time.Hour || s.Entries[0].Due.Sub(s.Now) < time.Hour-limit {
		r.Errorf("an act in an hour is %d, in the schedule %+v", next, s)
	}
	r.must(r.Client.TakeBack(r.ctx, next))
	if s, err = r.Client.Schedule(r.ctx); err != nil || len(s.Entries) > 0 {
		r.Errorf("taken back, the schedule is %+v, %v", s, err)
	}
	r.refused("to take it back again", r.Client.TakeBack(r.ctx, next), "")
	r.passes(2 * time.Hour)
	r.stays("the fault is there", r.hasFault)
	_, err = r.Client.Later(r.ctx, "no-such-act", on, time.Hour)
	r.refused("an act that there is not", err, "no-act")
	if r.driven {
		_, err = r.Client.Later(r.ctx, "facts-feed", struct {
			Feed string `json:"feed"`
			On   bool   `json:"on"`
		}{of(r.cable()), false}, time.Hour)
		r.refused("a later act on the power", err, "driven")
	}
}

func accepts(r *rig) {
	_, err := r.Client.Accept(r.ctx, r.first.Run+"0", r.first.Seq)
	r.refused("the number of another run", err, "other-run")
	v, err := r.Client.Accept(r.ctx, r.first.Run, r.first.Seq)
	r.must(err)
	if s := r.status(); v.Valid != s.Valid || !slices.Equal(v.Why, s.Why) {
		r.Errorf("accepted it is %+v, and the status has %t by %q", v, s.Valid, s.Why)
	}
}

func restarts(r *rig) {
	r.need(r.Restart != nil, "restart")
	if r.driven {
		r.set(r.facts(r.first))
	}
	r.Client = r.Restart(r.T)
	s := r.status()
	if s.Run == r.first.Run || r.changes(0, 0).Run != s.Run {
		r.Errorf("the run is %q, before it %q", s.Run, r.first.Run)
	}
	if r.driven {
		state := fabricapi.SetFacts{Number: 2, State: r.facts(r.first)}
		_, err := r.Client.SetFacts(r.ctx, state)
		if is := r.refused("the next facts of the last run", err, "out-of-step"); is != 1 {
			r.Errorf("%d is expected of a new run, want 1", is)
		}
		r.number = 0
		r.set(state.State)
	}
}

func silences(r *rig) {
	r.need(r.Clock != nil, "clock")
	const word = "no-parent"
	r.set(r.facts(r.first))
	s := r.status()
	r.passes(time.Hour)
	r.event(s.Seq, "", "on")
	s = r.until("the parent is missed", func(s fabricapi.Status) bool { return slices.Contains(s.Why, word) })
	if s.Valid {
		r.Error("a run without its parent is valid")
	}
	r.step = 0
	r.set(r.facts(r.first))
	r.event(s.Seq, "", "off")
	r.until("the parent is heard", func(s fabricapi.Status) bool { return !slices.Contains(s.Why, word) })
}

func (r *rig) hold() fabricapi.Hold {
	r.Helper()
	before := r.status().Now
	h, err := r.Client.Hold(r.ctx)
	r.must(err)
	if h.ID == "" || h.Lasts.Duration <= 0 || h.Until.Before(before) {
		r.Errorf("the hold is %+v", h)
	}
	return h
}

func freeRefuses(r *rig) {
	_, err := r.Client.SetFacts(r.ctx, fabricapi.SetFacts{Number: 1, State: r.facts(r.first)})
	r.refused("facts/set", err, "free")
	_, err = r.Client.SetLine(r.ctx, fabricapi.Line{Number: 1, Epoch: r.first.Now, Site: r.first.Now, Scale: 1})
	r.refused("clock/line", err, "free")
}

func drivenRefuses(r *rig) {
	r.refused("facts/path", r.Client.PullCable(r.ctx, r.cable(), true), "driven")
	r.refused("facts/feed", r.Client.SwitchPower(r.ctx, of(r.cable()), false), "driven")
	if s := r.status(); !up(s, 0) {
		r.Error("a refused act was done")
	}
}

func numbered(r *rig) {
	state := r.facts(r.first)
	out := r.facts(r.first)
	out.Links[0].Out = true
	send := func(number uint64, state fabricapi.FactsState) (fabricapi.Set, error) {
		return r.Client.SetFacts(r.ctx, fabricapi.SetFacts{Number: number, State: state})
	}
	step := func(what string, number uint64, state fabricapi.FactsState, expected uint64) {
		r.Helper()
		_, err := send(number, state)
		if is := r.refused(what, err, "out-of-step"); is != expected {
			r.Errorf("%s: %d is expected, want %d", what, is, expected)
		}
	}
	step("a first that is not 1", 2, out, 1)
	step("a first of 0", 0, out, 1)
	first := r.set(state)
	if first.Number != 1 || len(first.Settled) != len(r.first.Networks) {
		r.Errorf("the first is answered %+v", first)
	}
	again, err := send(1, state)
	r.must(err)
	if !reflect.DeepEqual(again, first) {
		r.Errorf("the repeat is answered %+v, the first %+v", again, first)
	}
	step("the last number with another body", 1, out, 2)
	step("a gap", 3, out, 2)
	bad := r.facts(r.first)
	bad.Links = bad.Links[1:]
	_, err = send(2, bad)
	r.refused("a state without a cable", err, "other-site")
	if s := r.status(); !up(s, 0) {
		r.Error("a refused state was set")
	}
	if next := r.set(out); next.Number != 2 {
		r.Errorf("the second is answered %+v", next)
	}
	r.until("the cable is out", func(s fabricapi.Status) bool { return !up(s, 0) })
	step("a number that has passed", 1, state, 3)
}

// guest has the guest of the device do what takes it to a state.
func (r *rig) guest(state string) {
	r.Helper()
	r.Guest(r.T, r.status().Enclosures[r.Device].Life, state)
}

// boot has the guest of a device that boots say that it is up, and waits for its cable.
func (r *rig) boot() fabricapi.Status {
	r.Helper()
	before := r.until("the device boots", func(s fabricapi.Status) bool { return state(s, r.Device) == "booting" }).Seq
	r.guest("ready")
	return r.device(before, "ready")
}

func state(s fabricapi.Status, enclosure string) string {
	if d := s.Enclosures[enclosure].Device; d != nil {
		return d.State
	}
	return ""
}

// device waits for the device to be in a state and for its first cable to show it, and holds the events to it.
func (r *rig) device(after uint64, to string) fabricapi.Status {
	r.Helper()
	if e := r.event(after, r.Device, to); e.Kind != "device" {
		r.Errorf("the event of the device is a %q", e.Kind)
	}
	want := fabricapi.Cause{Cause: "no-carrier", Value: to}
	dark := fabricapi.Cause{Enclosure: r.Device, Cause: "no-power"}
	return r.until("the cable shows a device that is "+to, func(s fabricapi.Status) bool {
		why := s.Facts.Links[0].Why
		switch {
		case state(s, r.Device) != to:
			return false
		case to == "off":
			return !up(s, 0) && slices.Contains(why, dark)
		case s.Facts.Paths[r.cable()].Out: // a cable that was pulled stays out, and has no end to have a carrier
			return true
		case to == "ready":
			return up(s, 0)
		}
		return !up(s, 0) && slices.Contains(why, want)
	})
}

// carries waits for the event of the first cable which says by what it has no carrier, "" for that it is up.
func (r *rig) carries(after uint64, why string) {
	r.Helper()
	value := "down"
	if why == "" {
		value = "up"
	}
	if e := r.event(after, "link/"+r.cable(), value); e.Carrier != why {
		r.Errorf("the cable is %s by %q, want %q", value, e.Carrier, why)
	}
}

func deviceCarrier(r *rig) {
	if r.Device == "" {
		return
	}
	if e := of(r.first.Facts.Links[0].B); e != r.Device {
		r.Fatalf("the rig's first cable ends at %s, not at its device %s", e, r.Device)
	}
	s := r.first
	for _, to := range []string{"booting", "halted"} {
		r.guest(to)
		next := r.device(s.Seq, to)
		r.carries(s.Seq, to)
		if to == "booting" {
			r.guest("ready")
			s = r.device(next.Seq, "ready")
			r.carries(next.Seq, "")
			continue
		}
		s = next
	}
	life := s.Enclosures[r.Device].Life
	r.power(r.Device, false)
	r.power(r.Device, true)
	if now := r.status(); now.Enclosures[r.Device].Life != life+1 || !up(now, 0) {
		r.Errorf("after a halt and its power the device is %+v", now.Enclosures[r.Device])
	}
}

func deviceFails(r *rig) {
	if r.Device == "" {
		return
	}
	const word = "device-failed"
	r.guest("failed")
	r.device(r.first.Seq, "failed")
	r.carries(r.first.Seq, "failed")
	e := r.event(r.first.Seq, r.Device, "")
	if e.Kind != word || e.Error == "" {
		r.Errorf("its failure is told as %+v", e)
	}
	s := r.status()
	if s.Valid || !slices.Contains(s.Why, word) {
		r.Errorf("with a device that failed the run is valid %t, by %q", s.Valid, s.Why)
	}
	r.power(r.Device, false)
	r.power(r.Device, true)
	s = r.status()
	if !slices.Contains(s.Why, word) {
		r.Errorf("with power again %q", s.Why)
	}
	v, err := r.Client.Accept(r.ctx, s.Run, s.Seq)
	r.must(err)
	if slices.Contains(v.Why, word) || slices.Contains(r.status().Why, word) {
		r.Errorf("accepted, the run has %q", v.Why)
	}
}

func deviceSnapshots(r *rig) {
	if r.Device == "" {
		return
	}
	const word = "devices"
	_, err := r.Client.Snapshot(r.ctx, "")
	r.refused("a snapshot", err, word)
	_, err = r.Client.Restore(r.ctx, []byte("a snapshot"))
	r.refused("a restore", err, word)
	r.refused("its check", r.Client.CheckRestore(r.ctx, []byte("a snapshot")), word)
	if s := r.status(); s.Seq != r.first.Seq {
		r.Error("a refused call changed the run")
	}
}

func deviceLines(r *rig) {
	if r.Device == "" {
		return
	}
	for _, scale := range []float64{0, 2} {
		r.refused(fmt.Sprintf("a line of scale %v", scale), r.line(1, year2040, scale), "devices")
	}
	r.must(r.line(1, year2040, 1))
	r.until("the time is that of the line", func(s fabricapi.Status) bool { return !s.Now.Before(year2040) && s.Scale == 1 })
}

// line sends a line of a number by which the time is at at now.
func (r *rig) line(number uint64, at time.Time, scale float64) error {
	_, err := r.Client.SetLine(r.ctx, fabricapi.Line{Number: number, Epoch: r.now(), Site: at, Scale: scale})
	return err
}

var year2040 = time.Date(2040, 1, 1, 0, 0, 0, 0, time.UTC)

func lineNumbered(r *rig) {
	r.must(r.line(3, year2040, 1))
	for _, number := range []uint64{3, 2} {
		is := r.refused(fmt.Sprintf("line %d after 3", number), r.line(number, year2040.Add(time.Second), 1), "out-of-step")
		if is != 4 {
			r.Errorf("%d is expected after line 3, want 4", is)
		}
	}
	again := fabricapi.Line{Number: 9, Epoch: r.now(), Site: year2040, Scale: 1}
	for range 2 { // the last line again, as after an answer that was lost
		_, err := r.Client.SetLine(r.ctx, again)
		r.must(err)
	}
}

func lineMoves(r *rig) {
	r.must(r.line(1, year2040, 1))
	s := r.until("the time is that of the line", func(s fabricapi.Status) bool { return !s.Now.Before(year2040) })
	if s.Now.After(year2040.Add(time.Hour)) {
		r.Error("the time is", s.Now)
	}
	r.pull(true)
	if e := r.event(r.first.Seq, "link/"+r.cable(), "down"); e.At.Before(year2040) {
		r.Error("an event is dated", e.At)
	}
}

func lineStands(r *rig) {
	r.may(r.line(1, year2040, 0))
	r.until("the time stands", func(s fabricapi.Status) bool { return s.Now.Equal(year2040) && s.Scale == 0 })
	if s := r.status(); !s.Now.Equal(year2040) {
		r.Error("a time that stands is", s.Now)
	}
}

func snapshots(r *rig) {
	r.pull(true)
	r.fault(true)
	r.until("the cable is out and the fault there", func(s fabricapi.Status) bool { return !up(s, 0) && r.hasFault(s) })
	snap, err := r.Client.Snapshot(r.ctx, "")
	r.may(err)
	r.pull(false)
	r.fault(false)
	s := r.until("all is as at first", func(s fabricapi.Status) bool { return up(s, 0) && !r.hasFault(s) })
	r.must(r.Client.CheckRestore(r.ctx, snap.Snapshot))
	if now := r.status(); !up(now, 0) || r.hasFault(now) || now.Seq != s.Seq {
		r.Error("the check changed the run")
	}
	_, err = r.Client.Restore(r.ctx, snap.Snapshot)
	r.must(err)
	// A driven run keeps the cables that its parent set.
	s = r.until("the fault is back", func(now fabricapi.Status) bool { return r.hasFault(now) && up(now, 0) == r.driven })
	all := r.changes(0, 0)
	if uint64(len(all.Events)) != all.Next || all.Next < s.Seq {
		r.Errorf("after the restore %d events go up to %d", len(all.Events), all.Next)
	}
}

func notSnapshot(r *rig) {
	// May a server take no snapshot at all, it has no check of one either.
	_, err := r.Client.Snapshot(r.ctx, "")
	r.may(err)
	for _, b := range [][]byte{[]byte("no snapshot"), {0}} {
		r.refused("the check", r.Client.CheckRestore(r.ctx, b), "not-snapshot")
		_, err := r.Client.Restore(r.ctx, b)
		r.refused("the restore", err, "not-snapshot")
	}
	if s := r.status(); s.Seq != r.first.Seq || !up(s, 0) {
		r.Error("a refused restore changed the run")
	}
}
