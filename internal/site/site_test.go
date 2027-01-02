// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/network"
)

// standing is a clock that stands until the test has it go on.
type standing struct {
	mu     sync.Mutex
	now    time.Time
	timers []timer
}

type timer struct {
	at  time.Time
	due chan time.Time
}

func (c *standing) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *standing) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	t := timer{c.now.Add(d), make(chan time.Time, 1)}
	c.timers = append(c.timers, t)
	c.mu.Unlock()
	c.advance(0)
	return t.due
}

func (c *standing) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	c.timers = slices.DeleteFunc(c.timers, func(t timer) bool {
		if t.at.After(c.now) {
			return false
		}
		t.due <- c.now
		return true
	})
}

// engine is a network that has every fault, unless broken says otherwise.
type engine struct {
	network.Report
	faults []fabric.Fault
	end    chan error
	broken error
	early  error // before it is up
	silent bool  // to every act
}

func (e *engine) Run(ctx context.Context) error {
	e.faults = nil
	if e.early != nil {
		return e.early
	}
	e.Up()
	select {
	case err := <-e.end:
		return err
	case <-ctx.Done():
		return nil
	}
}

func (e *engine) Fail(ctx context.Context, f fabric.Fault) error {
	if e.silent {
		<-ctx.Done()
		return ctx.Err()
	}
	return e.change(append(e.faults, f))
}
func (e *engine) Mend(_ context.Context, f fabric.Fault) error {
	return e.change(slices.DeleteFunc(slices.Clone(e.faults), func(g fabric.Fault) bool { return f == g }))
}

func (e *engine) change(all []fabric.Fault) error {
	if e.broken != nil {
		return e.broken
	}
	e.faults = all
	e.Faults("", all)
	return nil
}

type lab struct {
	*testing.T
	*Site
	clock  *standing
	engine *engine
	settle func()
	stuck  bool // never settles
}

// try has a site of two cables and one network, in a bubble.
func try(t *testing.T, test func(*lab)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true},
			{A: end("b/1"), B: end("s/2"), Up: true}})
		if err != nil {
			t.Fatal(err)
		}
		l := &lab{T: t, clock: &standing{now: time.Unix(1e9, 0)}, engine: &engine{end: make(chan error)}, settle: func() {}}
		n, report := network.New(network.Site{Source: cables}, l.engine, nil)
		l.engine.Report = report
		if err := n.Start(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		l.Site = New(ctx, Config{Cables: cables, Clock: l.clock,
			HasPort: func(_, e fabric.End) bool { return e.Enclosure == "s" },
			Networks: []Member{{Name: "n", Kind: Ethernet, Network: n, At: func() At { return At{} },
				Settle: func(ctx context.Context) error {
					if l.stuck {
						<-ctx.Done()
					}
					l.settle()
					return ctx.Err()
				}}}})
		synctest.Wait()
		test(l)
		cancel()
		if err := errors.Join(l.Wait(), n.Close(context.Background())); err != nil {
			t.Error(err)
		}
	})
}

func out(path string, is bool) Act { return Act{Path: &PathAct{path, is}} }

func (l *lab) in(d time.Duration, a Act) int {
	l.Helper()
	id, _, err := l.Do(l.clock.Now().Add(d), a)
	if err != nil {
		l.Fatal(err)
	}
	return id
}

// advance has the site wait for its instant first, or it would count its wait from the new one.
func (l *lab) advance(d time.Duration) { synctest.Wait(); l.clock.advance(d); synctest.Wait() }

// told is each event after a number as "ACT KIND KEY VALUE".
func (l *lab) told(seq uint64) (all []string) {
	events := l.After(seq, kept).Events
	for _, e := range events {
		all = append(all, fmt.Sprint(e.ActID, " ", e.Kind, " ", e.Key, " ", e.Value))
	}
	return all
}

func (l *lab) want(got []string, want ...string) {
	l.Helper()
	if !slices.Equal(got, want) {
		l.Errorf("told\n%q, want\n%q", got, want)
	}
}

func TestActsThatWait(t *testing.T) {
	try(t, func(l *lab) {
		third := l.in(3*time.Second, out("a/1", false))
		first := l.in(time.Second, out("a/1", true))
		second := l.in(time.Second, out("b/1", true)) // of the same instant, and given later
		none := l.in(2*time.Second, out("a/1", true)) // which it is by then
		l.advance(999 * time.Millisecond)
		l.want(l.told(0))
		// The clock goes past two of the instants at once, and then past the last.
		l.advance(1500 * time.Millisecond)
		l.advance(time.Second)
		l.want(l.told(0),
			fmt.Sprint(first, " fact path/a/1 out"), fmt.Sprint(first, " fact link/a/1 down"),
			fmt.Sprint(second, " fact path/b/1 out"), fmt.Sprint(second, " fact link/b/1 down"),
			fmt.Sprint(third, " fact path/a/1 in"), fmt.Sprint(third, " fact link/a/1 up"))
		if err := l.Cancel(none); err != ErrOver {
			l.Error("an act that changed nothing is no act that was done:", err)
		}
		if _, w := l.Schedule(); len(w) > 0 {
			l.Error("something waits still")
		}
	})
}

// An act of a driver's is over only when the networks have it, and a second one is after it.
func TestAnActWaitsForTheNetworks(t *testing.T) {
	try(t, func(l *lab) {
		let := make(chan struct{})
		l.settle = func() { <-let }
		var ends []string
		for _, path := range []string{"a/1", "b/1"} {
			go func() {
				if _, _, err := l.Do(time.Time{}, out(path, true)); err != nil {
					l.Error(err)
				}
				ends = append(ends, path)
			}()
			synctest.Wait()
		}
		l.want(l.told(0), "0 fact path/a/1 out", "0 fact link/a/1 down")
		if len(ends) > 0 {
			l.Error("it is over before the network has it")
		}
		let <- struct{}{}
		synctest.Wait()
		if !slices.Equal(ends, []string{"a/1"}) || len(l.told(2)) != 2 {
			l.Error("over are", ends, "and told is", l.told(2))
		}
		let <- struct{}{}
		synctest.Wait()
	})
}

// Whoever finds it gone from the schedule finds in the events what came of it. Until then it cannot be taken back.
func TestAnActIsInTheScheduleUntilItIsOver(t *testing.T) {
	try(t, func(l *lab) {
		let := make(chan struct{})
		l.settle = func() { <-let }
		has := func(want ...int) {
			l.Helper()
			ids := []int{}
			_, all := l.Schedule()
			for _, e := range all {
				ids = append(ids, e.ID)
			}
			if !slices.Equal(ids, append([]int{}, want...)) {
				l.Errorf("the schedule has %v, want %v", ids, want)
			}
		}
		first := l.in(time.Second, out("a/1", true))
		second := l.in(time.Second, out("b/1", true)) // which is due, and has not begun
		third := l.in(time.Hour, out("a/1", false))
		l.advance(time.Second)
		l.want(l.told(0), fmt.Sprint(first, " fact path/a/1 out"), fmt.Sprint(first, " fact link/a/1 down"))
		has(first, second, third)
		if err := l.Cancel(first); err != ErrOver {
			l.Error("one that is under way is taken back:", err)
		}
		if err := l.Cancel(second); err != nil {
			l.Error("one that is due:", err)
		}
		has(first, third)
		l.Clear()
		has(first)
		let <- struct{}{}
		synctest.Wait()
		has()
	})
}

// Nobody hears then what came of it, and it may have been done.
func TestAnActThatTheEndCutsShortStaysInTheSchedule(t *testing.T) {
	try(t, func(l *lab) {
		l.engine.silent = true
		id := l.in(time.Second, faultOf(fabric.APIDown, true))
		l.advance(time.Second)
		l.group.End()
		synctest.Wait()
		if _, all := l.Schedule(); len(all) != 1 || all[0].ID != id || len(l.told(0)) > 0 {
			l.Error("the schedule has", all, "and told is", l.told(0))
		}
	})
}

// What waits is told as it was given, and an instant that has passed is that of now.
func TestSchedule(t *testing.T) {
	try(t, func(l *lab) {
		loss, now := 0.5, l.Now()
		link, feed := LinkAct{Link: "a/1", Loss: &loss}, FeedAct{Feed: "a"}
		fault := FaultAct{Network: "n", Fault: fabric.Fault{Kind: fabric.ManagerCrash}, On: true}
		acts := []Act{out("a/1", true), {FactAct: FactAct{Link: &link}}, {FactAct: FactAct{Feed: &feed}}, {Fault: &fault}}
		for i, a := range acts {
			if id := l.in(time.Duration(i+1)*time.Hour, a); id != i+1 {
				l.Fatal(id)
			}
		}
		want := []Entry{{ID: 1, Act: "facts-path", Body: &PathAct{"a/1", true}, Due: now.Add(time.Hour)},
			{ID: 2, Act: "facts-link", Body: &link, Due: now.Add(2 * time.Hour)},
			{ID: 3, Act: "facts-feed", Body: &feed, Due: now.Add(3 * time.Hour)},
			{ID: 4, Act: "networks-fault", Body: &fault, Due: now.Add(4 * time.Hour)}}
		if at, got := l.Schedule(); !at.Equal(now) || !reflect.DeepEqual(got, want) {
			l.Errorf("at %v there wait %+v, want %+v", at, got, want)
		}
		l.Clear()
		if _, got := l.Schedule(); got == nil || len(got) > 0 {
			l.Errorf("after all were taken back there wait %+v", got)
		}
		if err := l.Cancel(1); err != ErrOver {
			l.Error("one of them:", err)
		}
		id, _, err := l.Do(now.Add(-time.Hour), out("a/1", true))
		if synctest.Wait(); err != nil || id != 5 {
			l.Error(id, err)
		}
		l.want(l.told(0), "5 fact path/a/1 out", "5 fact link/a/1 down")
	})
}

// The first act is taken back when it is due and an act of a driver's is still under way. The next one is not done in its place.
func TestAnActThatIsTakenBackAtItsInstant(t *testing.T) {
	try(t, func(l *lab) {
		first := l.in(time.Second, out("a/1", true))
		second := l.in(time.Minute, out("a/1", true))
		let := make(chan struct{})
		l.settle = func() { <-let }
		go l.Do(time.Time{}, out("b/1", true))
		synctest.Wait()
		l.advance(time.Second)
		if err := l.Cancel(first); err != nil {
			l.Fatal(err)
		}
		close(let)
		synctest.Wait()
		if _, w := l.Schedule(); len(w) != 1 || w[0].ID != second || !l.State().Facts.Links[0].Up {
			l.Errorf("%+v", l.State())
		}
	})
}

// A loss leaves the delay as it is, and a delay the loss.
func TestLossAndDelay(t *testing.T) {
	try(t, func(l *lab) {
		half, second, less := 0.5, duration.Of(time.Second), duration.Of(time.Millisecond)
		for _, a := range []LinkAct{{Link: "a/1", Delay: &second}, {Link: "a/1", Loss: &half}, {Link: "a/1", Delay: &less}} {
			if _, _, err := l.Do(time.Time{}, Act{Link: &a}); err != nil {
				l.Fatal(err)
			}
		}
		all := l.After(0, kept).Events
		var got []string
		for _, e := range all {
			got = append(got, fmt.Sprint(e.Loss, " ", e.Delay))
		}
		if want := []string{"0 1s", "0.5 1s", "0.5 1ms"}; !slices.Equal(got, want) {
			l.Errorf("loss and delay are %v, want %v", got, want)
		}
	})
}

// keeper is what a network owns, which may change when nobody holds it.
type keeper struct {
	*testing.T
	held bool
}

func (k *keeper) Save() []byte {
	if !k.held {
		k.Error("it is saved while it may change")
	}
	return nil
}
func (k *keeper) Restore(context.Context, []byte) error { return nil }
func (k *keeper) Close() error                          { return nil }
func (k *keeper) Check([]byte) error                    { return nil }
func (k *keeper) Hold(context.Context) (func(), error) {
	k.held = true
	return func() { k.held = false }, nil
}

func TestASnapshotHoldsWhatNetworksOwn(t *testing.T) {
	cables, err := fabric.NewCables([]fabric.Link{{A: end("a/1"), B: end("s/1"), Up: true}})
	if err != nil {
		t.Fatal(err)
	}
	k := &keeper{T: t}
	n, _ := network.New(network.Site{Source: cables}, &engine{}, k)
	t.Cleanup(func() { n.Close(context.Background()) })
	s := New(t.Context(), Config{Cables: cables, Networks: []Member{{Name: "n", Network: n, At: func() At { return At{} }}}})
	if _, err := s.Snapshot(filepath.Join(t.TempDir(), "s"), ""); err != nil || k.held {
		t.Error("it is held still, or", err)
	}
}

func TestWhyALinkIsDown(t *testing.T) {
	try(t, func(l *lab) {
		to := "s/3"
		for _, a := range []Act{out("a/1", true), {Feed: &FeedAct{"s", false}}, {Feed: &FeedAct{"b", false}},
			{Link: &LinkAct{Link: "a/1", To: &to}}} {
			if _, _, err := l.Do(time.Time{}, a); err != nil {
				l.Fatal(err)
			}
		}
		is := l.State().Facts
		want := []Link{{A: "a/1", B: "s/1", Path: "a/1", To: "s/3", Why: []Cause{{Cause: PathOut},
			{Enclosure: "s", Cause: NoPower}}},
			{A: "b/1", B: "s/2", Path: "b/1", Why: []Cause{{Enclosure: "b", Cause: NoPower}, {Enclosure: "s", Cause: NoPower}}}}
		if !reflect.DeepEqual(is.Links, want) || !is.Paths["a/1"].Out || is.Paths["b/1"].Out || is.Feeds["b"].On ||
			!is.Feeds["a"].On {
			l.Errorf("%+v", is)
		}
	})
}

// One that fails at each start is told of once, and is failed for as long.
func TestAFailureIsToldOnce(t *testing.T) {
	try(t, func(l *lab) {
		seq := uint64(0)
		tells := func(phase network.Phase, failures int, want ...string) {
			l.Helper()
			l.want(l.told(seq), want...)
			s := l.State()
			seq = s.Seq
			if n := s.Networks["n"]; n.Phase != phase || n.Failures != failures || (n.Reason != "") != (phase == network.Failed) {
				l.Errorf("it is %+v, want %s after %d failures", n, phase, failures)
			}
		}
		l.engine.early = errors.New("no tap")
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		tells(network.Failed, 1, "0 network-failed n ended")
		for i, want := range [][]string{{"0 network-failed n not-started"}, nil, nil} {
			if err := l.Start("n"); err != network.ErrFailed {
				l.Error(err)
			}
			synctest.Wait()
			tells(network.Failed, i+2, want...)
		}
		l.engine.early = nil
		if err := l.Start("n"); err != nil {
			l.Error(err)
		}
		tells(network.Up, 4, "0 network n up")
	})
}

// What failed while others were still starting is told, also of a network that is up again.
func TestAFailureBeforeTheSiteBegins(t *testing.T) {
	try(t, func(l *lab) {
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		n := l.Networks[0]
		begins := func() {
			l.Helper()
			ctx, cancel := context.WithCancel(l.Context())
			s := New(ctx, Config{Cables: l.Cables, Networks: l.Networks})
			if all := s.After(0, kept).Events; len(all) != 1 || all[0].Kind != NetworkFailed || all[0].Key != "n" ||
				all[0].Value != string(network.Ended) || all[0].Error != "broken" {
				l.Errorf("told of %+v", all)
			}
			if why := s.State().Why; !slices.Contains(why, NetworkFailed) {
				l.Error("why is", why)
			}
			cancel()
			if err := s.Wait(); err != nil {
				l.Error(err)
			}
		}
		begins()
		if err := n.StartAndWait(l.Context()); err != nil {
			l.Fatal(err)
		}
		begins()
	})
}

// What goes wrong by itself counts against the run for as long as it does.
func TestTrouble(t *testing.T) {
	try(t, func(l *lab) {
		l.engine.Trouble(errors.New("it ended"))
		synctest.Wait()
		l.want(l.told(0), "0 network-trouble n on")
		if s := l.State(); !slices.Equal(s.Why, []string{WhyTrouble}) || s.Networks["n"].Trouble != "it ended" {
			l.Errorf("%+v", s)
		}
		l.engine.Trouble(nil)
		synctest.Wait()
		l.want(l.told(1), "0 network-trouble n off")
		if s := l.State(); !s.Valid {
			l.Error("it is over, and why is", s.Why)
		}
	})
}

func TestANetworkThatDoesNotAnswer(t *testing.T) {
	try(t, func(l *lab) {
		l.engine.silent = true
		a := Act{Fault: &FaultAct{Network: "n", Fault: fabric.Fault{Kind: fabric.SwitchStop, Of: "s"}, On: true}}
		if _, _, err := l.Do(time.Time{}, a); err != ErrNoAnswer {
			l.Error(err)
		}
		id := l.in(time.Second, a)
		l.advance(time.Second)
		if _, all := l.Schedule(); len(all) != 1 || all[0].ID != id || len(l.told(0)) > 0 {
			l.Error("while the network does not answer the schedule has", all, "and told is", l.told(0))
		}
		time.Sleep(answerLimit)
		synctest.Wait()
		l.want(l.told(0), fmt.Sprint(id, " network-refused n/switch-stop/s no-answer"))
		if _, all := l.Schedule(); len(all) > 0 {
			l.Error("after that it has", all)
		}
	})
}

func TestANetworkThatDoesNotSettle(t *testing.T) {
	try(t, func(l *lab) {
		l.stuck = true
		began := time.Now()
		if _, _, err := l.Do(time.Time{}, out("a/1", true)); err != ErrNoAnswer {
			l.Error(err)
		}
		if took := time.Since(began); took != answerLimit {
			l.Error("the act took", took)
		}
		file := filepath.Join(l.TempDir(), "snap")
		if _, err := l.Snapshot(file, ""); err != nil {
			l.Error("a snapshot after it:", err)
		}
		if _, err := l.Restore(file); err != ErrHalf {
			l.Error("a restore:", err)
		}
		seq := l.State().Seq
		id := l.in(time.Second, out("a/1", false))
		l.advance(time.Second)
		time.Sleep(answerLimit)
		synctest.Wait()
		l.want(l.told(seq), fmt.Sprint(id, " fact path/a/1 in"), fmt.Sprint(id, " fact link/a/1 up"),
			fmt.Sprint(id, " refused path/a/1 no-answer"))
	})
}

// So many that a sort which is not stable has them in another order.
func TestActsOfOneInstantAreInTheirOrder(t *testing.T) {
	try(t, func(l *lab) {
		var want []string
		for i := range 40 {
			l.in(time.Second-time.Duration(i%7+1), out("b/1", false)) // is so already, and comes before the others
			id := l.in(time.Second, out("a/1", i%2 == 0))
			fact, link := "out", "down"
			if i%2 == 1 {
				fact, link = "in", "up"
			}
			want = append(want, fmt.Sprint(id, " fact path/a/1 ", fact), fmt.Sprint(id, " fact link/a/1 ", link))
		}
		l.advance(time.Second)
		l.want(l.told(0), want...)
	})
}

func TestAnActIsOneThing(t *testing.T) {
	try(t, func(l *lab) {
		half := 0.5
		pull, feed := &PathAct{"a/1", true}, &FeedAct{"a", false}
		for _, a := range []Act{
			{},
			{FactAct: FactAct{Path: pull, Feed: feed}},
			{FactAct: FactAct{Link: &LinkAct{Link: "a/1"}}},
			{FactAct: FactAct{Link: &LinkAct{Link: "a/1", Loss: &half, Delay: new(duration.Duration)}}},
		} {
			if _, _, err := l.Do(time.Time{}, a); err != ErrAct {
				l.Errorf("%+v: %v", a, err)
			}
		}
		l.want(l.told(0))
	})
}

func TestNumbersGoOnAfterARestore(t *testing.T) {
	file := filepath.Join(t.TempDir(), "snap")
	try(t, func(l *lab) {
		for range 3 {
			l.in(time.Hour, out("a/1", true))
		}
		if _, err := l.Snapshot(file, ""); err != nil {
			l.Error(err)
		}
	})
	try(t, func(l *lab) {
		if _, err := l.Restore(file); err != nil {
			l.Fatal(err)
		}
		if id := l.in(time.Hour, out("b/1", true)); id != 4 {
			l.Error("the act after those of the snapshot has the number", id)
		}
	})
}

func TestOldEventsAreDropped(t *testing.T) {
	try(t, func(l *lab) {
		l.mu.Lock()
		for range 2*kept + 1 {
			l.tell(Event{Kind: Accepted})
		}
		l.mu.Unlock()
		if is := l.After(0, 3*kept); len(is.Events) != kept || is.Next != 2*kept+1 || is.Whole || is.Events[0].Seq != kept+2 {
			l.Error(len(is.Events), is.Next, is.Whole)
		}
	})
}

func TestARestoreThatIsHalfDone(t *testing.T) {
	try(t, func(l *lab) {
		if _, _, err := l.Do(time.Time{}, faultOf(fabric.APIDown, true)); err != nil {
			l.Fatal(err)
		}
		file := filepath.Join(l.TempDir(), "s")
		if _, err := l.Snapshot(file, ""); err != nil {
			l.Fatal(err)
		}
		if _, _, err := l.Do(time.Time{}, faultOf(fabric.APIDown, false)); err != nil {
			l.Fatal(err)
		}
		before := l.State().Seq
		l.engine.broken = fabric.ErrNoAPI
		if _, err := l.Restore(file); err != ErrHalf {
			l.Error(err)
		}
		l.want(l.told(before), "0 restored  ", "0 half-restored  ")
		if s := l.State(); !slices.Equal(s.Why, []string{HalfRestored}) {
			l.Error("why is", s.Why)
		}
		l.engine.broken = nil
		if doubts, err := l.Restore(file); err != nil || len(doubts) > 0 {
			l.Error(doubts, err)
		}
		if s := l.State(); !s.Valid || !slices.Equal(s.WhyBefore, []string{HalfRestored}) || len(s.Networks["n"].Faults) != 1 {
			l.Errorf("after a whole restore it is %+v", s)
		}
	})
}

// The doubts of a snapshot are those of who becomes it.
func TestDoubtsAreSaved(t *testing.T) {
	try(t, func(l *lab) {
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		if s := l.State(); !slices.Equal(s.Why, []string{WhyDown, NetworkFailed}) || s.Networks["n"].Error != "broken" {
			l.Errorf("%+v", s)
		}
		if err := l.Start("n"); err != nil {
			l.Fatal(err)
		}
		file := filepath.Join(l.TempDir(), "s")
		if taken, err := l.Snapshot(file, ""); err != nil || !slices.Equal(taken.Doubts, []string{NetworkFailed}) {
			l.Error(taken, err)
		}
		if why := l.Accept(l.State().Seq); len(why) > 0 {
			l.Error(why)
		}
		if doubts, err := l.Restore(file); err != nil || !slices.Equal(doubts, []string{NetworkFailed}) {
			l.Error(doubts, err)
		}
		if s := l.State(); !slices.Equal(s.Why, []string{NetworkFailed}) {
			l.Error(s.Why)
		}
	})
}

// A cable whose other end another program has is in here, and has no carrier if that says so. Each reason is told.
func TestALinkWithoutACarrier(t *testing.T) {
	try(t, func(l *lab) {
		at := l.State()
		a := at.Facts.Links[0].A
		for _, c := range []struct {
			cut map[fabric.End]string
			why []Cause
		}{
			{map[fabric.End]string{end(a): "no link"}, []Cause{{Cause: NoCarrier, Value: "no link"}}},
			{map[fabric.End]string{end(a): "silent"}, []Cause{{Cause: NoCarrier, Value: "silent"}}},
			{nil, nil},
		} {
			l.engine.Cut(c.cut)
			synctest.Wait()
			changes, err := l.Changes(t.Context(), eventlog.Query{After: at.Seq, Max: 10})
			if err != nil || len(changes.Events) != 1 {
				t.Fatalf("%v: %+v, %v", c.cut, changes.Events, err)
			}
			at = l.State()
			is, e := at.Facts.Links[0], changes.Events[0]
			if is.Up != (c.cut == nil) || !slices.Equal(is.Why, c.why) || at.Facts.Paths[a].Out {
				t.Errorf("%v: %+v", c.cut, is)
			}
			if e.Key != "link/"+a || (e.Value == "up") != is.Up || e.Carrier != c.cut[end(a)] {
				t.Errorf("%v: %+v", c.cut, e)
			}
		}
		l.engine.Cut(map[fabric.End]string{end(a): "silent"})
		l.engine.end <- errors.New("broken")
		synctest.Wait()
		if is := l.State().Facts.Links[0]; len(is.Why) != 0 {
			t.Errorf("of a network that failed: %+v", is)
		}
	})
}

func TestKindsHaveTexts(t *testing.T) {
	want := []string{Accepted, CutShort, DeviceState, DeviceFailed, Dropped, NewRun, Resumed, Fact, HalfRestored, NetworkFailed,
		NetworkFault,
		NetworkRefused, NetworkTrouble, NoParent, Phase, Refused, Restored}
	slices.Sort(want)
	if got := slices.Sorted(maps.Keys(Kinds)); !slices.Equal(got, want) {
		t.Error(got)
	}
}

func TestPeriod(t *testing.T) {
	try(t, func(l *lab) {
		if _, err := l.Period("m"); err != ErrUnknown {
			t.Error("of no network it is", err)
		}
		if _, err := l.Period("n"); err != fabric.ErrNoLimit {
			t.Error("of one without limits it is", err)
		}
		of, down := fabric.Period{Seconds: 2, Spoiled: .3, Verdict: fabric.NotKept, Because: []string{"late"},
			CannotWait: []fabric.End{end("a/1")},
			Cables: []fabric.Carried{{From: end("a/1"), To: end("s/1"), Limit: 1, Bytes: 2, Packets: 3, Share: .4, Waited: .5,
				Lost: 6}}}, false
		l.Networks[0].Period = func(context.Context) (fabric.Period, error) {
			if down {
				return of, network.ErrDown
			}
			return of, nil
		}
		want := Period{Seconds: 2, Verdict: fabric.NotKept, Spoiled: .3, Because: []string{"late"}, CannotWait: []string{"a/1"},
			Cables: []Carried{{From: "a/1", To: "s/1", Limit: 1, Bytes: 2, Packets: 3, Share: .4, Waited: .5, Lost: 6}}}
		if got, err := l.Period("n"); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("it is %+v, %v", got, err)
		}
		down = true
		if got, err := l.Period("n"); err != network.ErrDown || got.Seconds != 0 {
			t.Errorf("of one that is down it is %+v, %v", got, err)
		}
	})
}

func faultOf(kind fabric.Kind, on bool) Act {
	return Act{Fault: &FaultAct{Network: "n", Fault: fabric.Fault{Kind: kind}, On: on}}
}
