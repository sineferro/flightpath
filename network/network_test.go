// SPDX-License-Identifier: Apache-2.0

package network

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sineferro/libhootl/testing/await"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/internal/standin"
)

// fake is an Engine that does as the test says.
type fake struct {
	Report
	runs chan context.Context // each run, once it began
	ends chan error           // has the run end by itself
	left chan struct{}        // nil, or closed when a run may return after its context has ended
	did  chan fabric.Fault
	says error // to an act, unless its context ends first with nothing on did
}

// Run gives the error of its context, as most code does that a context ends.
func (f *fake) Run(ctx context.Context) error {
	f.runs <- ctx
	select {
	case err := <-f.ends:
		return err
	case <-ctx.Done():
		if f.left != nil {
			<-f.left
		}
		return ctx.Err()
	}
}

func (f *fake) Fail(ctx context.Context, fault fabric.Fault) error {
	select {
	case f.did <- fault:
		return f.says
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *fake) Mend(ctx context.Context, fault fabric.Fault) error { return f.Fail(ctx, fault) }

// clock is one that the test has go on.
type clock struct {
	asked chan time.Duration
	due   chan time.Time
}

func (c clock) Now() time.Time { return time.Time{} }
func (c clock) After(d time.Duration) <-chan time.Time {
	c.asked <- d
	return c.due
}

func made(t *testing.T, site Site) (*Network, *fake) {
	f := &fake{runs: make(chan context.Context, 1), ends: make(chan error, 1), did: make(chan fabric.Fault, 1)}
	n, report := New(site, f, nil)
	f.Report = report
	t.Cleanup(func() {
		if err := n.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return n, f
}

func until(t *testing.T, n *Network, want Phase) Status {
	t.Helper()
	for {
		s, changed := n.Status()
		if s.Phase == want {
			return s
		}
		await.Within(t, changed, "it is "+string(want))
	}
}

func up(t *testing.T, n *Network, f *fake) context.Context {
	t.Helper()
	ctx := await.Within(t, f.runs, "a run")
	f.Up()
	until(t, n, Up)
	return ctx
}

func TestLife(t *testing.T) {
	n, f := made(t, Site{})
	if s, _ := n.Status(); !reflect.DeepEqual(s, Status{Phase: Down}) {
		t.Errorf("it begins as %+v", s)
	}
	for range 2 {
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		if s, _ := n.Status(); s.Phase != Starting {
			t.Error("a start is at once, and it is", s.Phase)
		}
		up(t, n, f)
		if err := n.Start(); err != nil || len(f.runs) > 0 {
			t.Error("a second start is no news:", err)
		}
		if err := n.Stop(standin.Context(t)); err != nil {
			t.Fatal(err)
		}
		if s, _ := n.Status(); !reflect.DeepEqual(s, Status{Phase: Down}) {
			t.Errorf("it ends as %+v", s)
		}
	}
	if err := n.Close(standin.Context(t)); err != nil {
		t.Fatal(err)
	}
	if err := n.Start(); err != ErrClosed {
		t.Error("it is closed, and starts with", err)
	}
}

// Whoever is told of a network has each phase, however fast they follow on each other.
func TestToldOfEachStatus(t *testing.T) {
	var all []Phase
	n, f := made(t, Site{Told: func(s Status) {
		if len(all) == 0 || all[len(all)-1] != s.Phase {
			all = append(all, s.Phase)
		}
	}})
	for range 2 {
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		up(t, n, f)
		if err := n.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if want := []Phase{Starting, Up, Down, Starting, Up, Down}; !slices.Equal(all, want) {
		t.Errorf("told of %v, want %v", all, want)
	}
}

// A panic of who is told of the end holds up neither Stop nor who waits for another status, and it can start again.
func TestAPanicOfWhoIsToldEndsAStopToo(t *testing.T) {
	var n *Network
	var f *fake
	var changed chan struct{}
	n, f = made(t, Site{Told: func(s Status) {
		if s.Phase == Down {
			changed = n.changed
			panic("told")
		}
	}})
	for range 2 {
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		up(t, n, f)
		if err := n.Stop(standin.Context(t)); err != nil {
			t.Fatal(err)
		}
		await.Within(t, changed, "another status")
		until(t, n, Down)
	}
}

// It is a failure like another: it holds up nobody, and the pause before the next start is as long.
func TestAPanicOfWhoIsToldOfARun(t *testing.T) {
	for _, at := range []Phase{Starting, Failed} {
		t.Run(string(at), func(t *testing.T) {
			c := clock{make(chan time.Duration, 1), make(chan time.Time)}
			f := &fake{runs: make(chan context.Context, 1), ends: make(chan error, 1)}
			first := true
			n, report := New(Site{Clock: c, RestartAfter: time.Second, Told: func(s Status) {
				if s.Phase == at && s.Failures > 0 && first {
					first = false
					panic("told")
				}
			}}, f, nil)
			f.Report = report
			if err := n.Start(); err != nil {
				t.Fatal(err)
			}
			up(t, n, f)
			f.ends <- io.EOF
			await.Within(t, c.asked, "a pause")
			failures := 1
			if at == Starting {
				c.due <- time.Time{}
				await.Within(t, c.asked, "a pause after the panic")
				failures = 2
			}
			if s, _ := n.Status(); s.Phase != Failed || s.Failures != failures || errors.Is(s.Err, ErrPanic) != (at == Starting) {
				t.Errorf("%+v", s)
			}
			c.due <- time.Time{}
			up(t, n, f)
			if err := n.Close(standin.Context(t)); err != nil {
				t.Error(err)
			}
		})
	}
}

// What a panic leaves behind has ended before there is another run, also where who is told of it panics.
func TestAPanicOfWhoIsToldOfAPanic(t *testing.T) {
	c := clock{make(chan time.Duration, 1), make(chan time.Time)}
	f := &fake{runs: make(chan context.Context, 1), left: make(chan struct{})}
	n, report := New(Site{Clock: c, RestartAfter: time.Second, Told: func(s Status) {
		if s.Phase == Failed {
			panic("told")
		}
	}}, f, nil)
	f.Report = report
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	group, _ := held.New(up(t, n, f))
	group.Do(func() { panic("in a run") })
	until(t, n, Failed)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := n.Stop(gone); err != context.Canceled {
		t.Error("it has stopped, and its run has not ended:", err)
	}
	close(f.left)
	if err := n.Close(standin.Context(t)); err != nil {
		t.Error(err)
	}
}

// Both have it start, and the word of one is not left for the next pause.
func TestAStartAtTheEndOfThePause(t *testing.T) {
	n, _ := New(Site{}, &fake{}, nil)
	l := &loop{wake: make(chan struct{}, 1), waits: true}
	n.loop, n.status.Phase = l, Failed
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	n.again(l)
	if s, _ := n.Status(); s.Phase != Starting || l.waits || len(l.wake) > 0 {
		t.Errorf("it is %s, waits: %v, and %d starts are left", s.Phase, l.waits, len(l.wake))
	}
}

func TestAFailureIsToldAndAStartIsAllowed(t *testing.T) {
	n, f := made(t, Site{})
	for i, end := range []error{io.ErrUnexpectedEOF, nil} {
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		up(t, n, f)
		f.Trouble(io.EOF)
		f.Faults("a part", []fabric.Fault{{Kind: "z"}})
		if s, _ := n.Status(); s.Trouble != io.EOF || len(s.Faults) != 1 {
			t.Errorf("it has %+v", s)
		}
		f.ends <- end
		want := Status{Phase: Failed, Reason: Ended, Err: end, Failures: i + 1}
		if end == nil {
			want.Err = ErrEnded
		}
		if s := until(t, n, Failed); !reflect.DeepEqual(s, want) {
			t.Errorf("it is %+v, want %+v", s, want)
		}
		f.Trouble(io.EOF)
		f.Faults("a part", []fabric.Fault{{Kind: "z"}})
		if s, _ := n.Status(); !reflect.DeepEqual(s, want) {
			t.Errorf("a late word made it %+v", s)
		}
		for again := n.Start(); again != nil; again = n.Start() { // it is told a moment before it can start
			if again != ErrEnding {
				t.Fatal(again)
			}
		}
		up(t, n, f)
		if err := n.Stop(standin.Context(t)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestStartAndWait(t *testing.T) {
	n, f := made(t, Site{})
	restart := func() <-chan error {
		over := make(chan error, 1)
		go func() { over <- n.StartAndWait(standin.Context(t)) }()
		return over
	}
	over := restart()
	await.Within(t, f.runs, "a run")
	f.ends <- io.EOF
	if err := await.Within(t, over, "the answer"); err != ErrFailed {
		t.Error("it failed again, and says", err)
	}
	if s, _ := n.Status(); s.Reason != NotStarted || s.Err != io.EOF {
		t.Errorf("before it was up it failed as %+v", s)
	}
	for over = restart(); ; over = restart() { // it is told a moment before it can start
		select {
		case <-f.runs:
		case err := <-over:
			if err != ErrEnding {
				t.Fatal(err)
			}
			continue
		}
		break
	}
	if len(over) > 0 {
		t.Error("it is over before the network is up")
	}
	f.Up()
	for range 2 {
		if err := await.Within(t, over, "the answer"); err != nil {
			t.Error(err)
		}
		over = restart() // one that is up
	}
	if err := await.Within(t, over, "the answer"); err != nil || len(f.runs) > 0 {
		t.Error("one that is up is started again:", err)
	}
}

func TestWhatIsToldOfAFailure(t *testing.T) {
	is := func(p Phase, r Reason, failures int) Status { return Status{Phase: p, Reason: r, Failures: failures} }
	for name, c := range map[string]struct {
		was, now Status
		shown    Phase
		failed   bool
	}{
		"a first start":               {is(Down, "", 0), is(Starting, "", 0), Starting, false},
		"a failure":                   {is(Up, "", 0), is(Failed, Ended, 1), Failed, true},
		"a start after it":            {is(Failed, Ended, 1), is(Starting, Ended, 1), Failed, false},
		"the same once more":          {is(Failed, NotStarted, 1), is(Failed, NotStarted, 2), Failed, false},
		"another":                     {is(Failed, Ended, 1), is(Failed, NotStarted, 2), Failed, true},
		"up again":                    {is(Failed, Ended, 1), is(Up, Ended, 1), Up, false},
		"the same after it was up":    {is(Up, Ended, 1), is(Failed, Ended, 2), Failed, true},
		"up, and nobody saw it fail":  {is(Up, "", 0), is(Up, Ended, 1), Up, true},
		"a start that nobody saw why": {is(Up, "", 0), is(Starting, Ended, 1), Failed, true},
		"an end":                      {is(Failed, Ended, 1), is(Down, Ended, 1), Down, false},
	} {
		want := c.now
		want.Phase = c.shown
		if got, failed := c.now.After(c.was); !reflect.DeepEqual(got, want) || failed != c.failed {
			t.Errorf("%s: %+v, told of: %v", name, got, failed)
		}
	}
}

func TestAStartWhileItEnds(t *testing.T) {
	n, f := made(t, Site{})
	f.left = make(chan struct{})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	up(t, n, f)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := n.Stop(ctx); err != context.Canceled {
		t.Error(err)
	}
	if err := n.Start(); err != ErrEnding {
		t.Error(err)
	}
	close(f.left)
	until(t, n, Down)
	if err := n.Start(); err != nil {
		t.Error(err)
	}
	up(t, n, f)
}

func TestAPauseBeforeItStartsAgain(t *testing.T) {
	c := clock{make(chan time.Duration, 1), make(chan time.Time)}
	n, f := made(t, Site{Clock: c, RestartAfter: 7 * time.Second})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	for _, end := range []func(context.Context){
		func(context.Context) { f.ends <- io.EOF },
		func(ctx context.Context) { g, _ := held.New(ctx); g.Do(func() { panic("in a run") }) },
	} {
		end(up(t, n, f))
		if d := await.Within(t, c.asked, "a pause"); d != 7*time.Second {
			t.Error("it waits for", d)
		}
		until(t, n, Failed)
		if len(f.runs) > 0 {
			t.Error("it does not wait")
		}
		c.due <- time.Time{}
	}
	up(t, n, f)
	f.ends <- io.EOF
	await.Within(t, c.asked, "a pause")
	if err := n.Stop(standin.Context(t)); err != nil { // in the pause
		t.Fatal(err)
	}
}

// A panic in any goroutine is told although the rest does not end, and that one alone is refused a start until it has.
func TestAPanicEndsOneNetwork(t *testing.T) {
	n, f := made(t, Site{})
	other, o := made(t, Site{})
	f.left = make(chan struct{})
	for _, x := range []*Network{n, other} {
		if err := x.Start(); err != nil {
			t.Fatal(err)
		}
	}
	group, _ := held.New(up(t, n, f))
	ctx := up(t, other, o)
	group.Go(func() { panic("in a goroutine") })
	if s := until(t, n, Failed); !errors.Is(s.Err, ErrPanic) || s.Reason != Panicked || s.Failures != 1 {
		t.Errorf("%+v", s)
	}
	if err := n.Start(); err != ErrEnding {
		t.Error(err)
	}
	if s, _ := other.Status(); s.Phase != Up || ctx.Err() != nil {
		t.Error("the other one is", s.Phase)
	}
	close(f.left)
	for again := n.Start(); again != nil; again = n.Start() {
		if again != ErrEnding {
			t.Fatal(again)
		}
	}
	up(t, n, f)
	if s, _ := n.Status(); s.Failures != 1 || !errors.Is(s.Err, ErrPanic) {
		t.Errorf("%+v", s)
	}
}

// A log is the caller's, and its panic ends no program either.
type badLog struct{ slog.Handler }

func (badLog) Enabled(context.Context, slog.Level) bool  { return true }
func (badLog) Handle(context.Context, slog.Record) error { panic("a log") }

func TestAPanicOfTheLogIsHeldToo(t *testing.T) {
	c := clock{make(chan time.Duration, 1), make(chan time.Time)}
	n, f := made(t, Site{Log: slog.New(badLog{slog.DiscardHandler}), Clock: c, RestartAfter: time.Second})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	up(t, n, f)
	f.ends <- io.EOF
	if s := until(t, n, Failed); s.Err != io.EOF {
		t.Error(s.Err)
	}
	await.Within(t, c.asked, "a pause")
	c.due <- time.Time{}
	up(t, n, f)
}

func TestActs(t *testing.T) {
	n, f := made(t, Site{})
	fault := fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf"}
	if err := n.Fail(t.Context(), fault); err != ErrDown {
		t.Error("it is down, and says", err)
	}
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	await.Within(t, f.runs, "a run")
	if err := n.Fail(t.Context(), fault); err != ErrDown {
		t.Error("it is not up yet, and says", err)
	}
	f.Up()
	f.says = fabric.ErrNoSwitch
	for _, do := range []func(context.Context, fabric.Fault) error{n.Fail, n.Mend} {
		if err := do(t.Context(), fault); err != fabric.ErrNoSwitch || <-f.did != fault {
			t.Error(err)
		}
	}
	// One that waits as the network ends is told so.
	f.did <- fault
	said := make(chan error, 1)
	go func() { said <- n.Fail(standin.Context(t), fault) }()
	f.ends <- io.EOF
	if err := await.Within(t, said, "the answer"); err != ErrDown {
		t.Error(err)
	}
	if err := f.Do(t.Context(), nil); err != ErrDown {
		t.Error(err)
	}
}

func TestAnActThatTheEndOfTheRunCutsShort(t *testing.T) {
	n, f := made(t, Site{})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	up(t, n, f)
	began, said := make(chan struct{}), make(chan error, 1)
	go func() {
		said <- f.Do(standin.Context(t), func(ctx context.Context) error { close(began); <-ctx.Done(); return ctx.Err() })
	}()
	await.Within(t, began, "the act")
	f.ends <- io.EOF
	if err := await.Within(t, said, "the answer"); err != ErrDown {
		t.Error(err)
	}
}

func TestFaultsEndWithTheRun(t *testing.T) {
	c := clock{make(chan time.Duration, 1), make(chan time.Time)}
	n, f := made(t, Site{Clock: c, RestartAfter: time.Second})
	if err := n.Start(); err != nil {
		t.Fatal(err)
	}
	up(t, n, f)
	stop, down := fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf"}, fabric.Fault{Kind: fabric.APIDown}
	f.Faults("switches", []fabric.Fault{stop})
	f.ends <- io.EOF
	await.Within(t, c.asked, "a pause")
	if s, _ := n.Status(); s.Faults != nil {
		t.Error("a network that failed has", s.Faults)
	}
	c.due <- time.Time{}
	up(t, n, f)
	f.Faults("api", []fabric.Fault{down})
	if s, _ := n.Status(); !reflect.DeepEqual(s.Faults, []fabric.Fault{down}) {
		t.Error("the next run has", s.Faults)
	}
}

func TestNothingIsKept(t *testing.T) {
	n, _ := made(t, Site{})
	if saved := n.Save(); saved != nil || n.Restore(t.Context(), saved) != nil {
		t.Error("nothing cannot be restored")
	}
	if err := n.Restore(t.Context(), []byte("{}")); err != ErrKept {
		t.Error(err)
	}
}

// plain is a Keeper that is no Holder, as one from outside may be.
type plain struct{ Keeper }

func (plain) Close() error { return nil }

func TestHoldAndCheckOfWhatKeeps(t *testing.T) {
	none, _ := made(t, Site{})
	if release, err := none.Hold(t.Context()); err != nil {
		t.Error(err)
	} else {
		release()
	}
	if none.Check(nil) != nil || none.Check([]byte("x")) != ErrKept {
		t.Error("a network that owns nothing does not check as it restores")
	}
	other, _ := New(Site{}, &fake{}, plain{})
	t.Cleanup(func() { other.Close(context.Background()) })
	if _, err := other.Hold(t.Context()); err != errors.ErrUnsupported {
		t.Error(err)
	}
	if err := other.Check(nil); err != errors.ErrUnsupported {
		t.Error(err)
	}
}
