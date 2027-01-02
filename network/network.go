// SPDX-License-Identifier: Apache-2.0

// Package network runs the networks of a site inside another program, each for itself: one that fails is down, and says why, and
// neither the others nor the program end with it. The packages under this one have a network each: ether, ib and nvlink.
package network

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
)

// Site is what the networks of a site are given.
type Site struct {
	Source fabric.Source // the cables and the power
	Log    *slog.Logger  // nil for none
	Clock  fabric.Clock  // the site's, nil for the real one
	// RestartAfter is how long after a failure a network is started again, by Clock. 0 leaves that to Start.
	RestartAfter time.Duration
	// Told is given each Status that a network has, in order and none left out, where Status is only that of now. nil for nobody.
	// It is called while the network waits, so it returns at once and asks nothing of the network.
	Told func(Status)
}

// Phase is where a network is in its life.
type Phase string

// A network begins Down. Starting is until its cables are as the site's, and what it runs has them.
const (
	Down     Phase = "down"
	Starting Phase = "starting"
	Up       Phase = "up"
	Failed   Phase = "failed"
)

// Reason is a fixed word for a failure.
type Reason string

// The words of a Reason.
const (
	NotStarted Reason = "not-started" // before it was up
	Ended      Reason = "ended"       // while it was up
	Panicked   Reason = "panic"
)

// Reasons is every Reason.
var Reasons = []Reason{Ended, NotStarted, Panicked}

// Status is a network at one instant.
type Status struct {
	Phase Phase
	// Reason and Err are why it failed last, also once it is up again. Err is for people, and ErrPanic for a panic.
	Reason Reason
	Err    error
	// Failures is how often it did, since it was opened.
	Failures int
	// Trouble is what went wrong by itself in a network that is up, and nil once it is over. It is tried again, but for a
	// tap that somebody removed: its cable has to be pulled and put back.
	Trouble error
	// Faults are those that were made and not mended.
	Faults []fabric.Fault
	// Cut is why cables have no carrier that are in and powered as the site has it, by an end of each. Something that is not of
	// the site has the other end.
	Cut map[fabric.End]string
	// Devices are the enclosures that a network which is up runs in programs of their own, by their names.
	Devices map[string]Device
}

// Device is what is known of one of them.
type Device struct {
	State                string // off, booting, ready, halted or failed
	Why                  string // of a failed one, for people
	Accelerator, Console string // what its QEMU says runs it, as kvm, hvf or tcg, and the socket of its console
	// Management is where its forwarded ports are reached, by their names. It is not to be changed.
	Management map[string]fabric.Forward
}

// After is the status as somebody has it who tells of a network by its changes and had was before, and whether a failure is to be
// told of. One that fails at each start for one reason is told of once, and is Failed until it is up.
func (s Status) After(was Status) (now Status, failed bool) {
	failed = s.Failures != was.Failures && (was.Phase != Failed || s.Reason != was.Reason)
	if s.Phase == Starting && (failed || was.Phase == Failed) {
		s.Phase = Failed
	}
	return s, failed
}

// Why a call is refused, and nothing was changed.
var (
	ErrDown   = errors.New("network: it is not up")
	ErrEnding = errors.New("network: it failed, and what it ran has not ended yet")
	ErrClosed = errors.New("network: it is closed")
	ErrFailed = errors.New("network: it failed again")
	ErrKept   = errors.New("network: it keeps nothing, and is given something to keep")
)

var (
	// ErrPanic is a failure that nobody foresaw. The log has where it was.
	ErrPanic = held.ErrPanic
	// ErrEnded is a network that ended without a reason.
	ErrEnded = errors.New("network: it ended by itself")
)

// Engine is a kind of network. Run serves until ctx ends, and may be called again after that. What it returns once ctx has ended
// is passed over, so that may be the error of ctx. Fail and Mend are called while it is up, and wait for it no longer than their
// context.
type Engine interface {
	Run(ctx context.Context) error
	Fail(ctx context.Context, f fabric.Fault) error
	Mend(ctx context.Context, f fabric.Fault) error
}

// Keeper has what a network owns, also while it is down.
type Keeper interface {
	Save() []byte
	Restore(ctx context.Context, saved []byte) error
	Close() error
}

// Holder is a Keeper of a network that can be saved with others at one instant.
type Holder interface {
	// Hold has no change begin until release is called. Save goes on meanwhile.
	Hold(ctx context.Context) (release func(), err error)
	// Check gives the error by which Restore would refuse what was saved, and changes nothing.
	Check(saved []byte) error
}

// Report is how an Engine tells of itself, and all else that only the packages that make a network need. It calls nothing of the
// engine's.
type Report struct{ n *Network }

// Site is what New was given, with what may be left out in it.
func (r Report) Site() Site { return r.n.site }

// Up is once in each run.
func (r Report) Up() {
	r.n.set(func(s *Status) {
		if s.Phase == Starting {
			s.Phase = Up
		}
	})
}

// Trouble is what is wrong and tried again, or nil.
func (r Report) Trouble(err error) {
	r.n.set(func(s *Status) {
		if s.Phase != Failed {
			s.Trouble = err
		}
	})
}

// Cut is all cables without a carrier, as Status has them.
func (r Report) Cut(all map[fabric.End]string) {
	r.n.set(func(s *Status) {
		if s.Phase != Failed {
			s.Cut = all
		}
	})
}

// Devices are all that a network runs, as they are now.
func (r Report) Devices(all map[string]Device) {
	r.n.set(func(s *Status) {
		if s.Phase != Failed {
			s.Devices = all
		}
	})
}

// Faults are all that a part of the network has now.
func (r Report) Faults(part string, all []fabric.Fault) {
	r.n.set(func(s *Status) {
		if s.Phase == Failed {
			return
		}
		r.n.faults[part] = all
		s.Faults = nil
		for _, of := range r.n.faults {
			s.Faults = append(s.Faults, of...)
		}
		slices.SortFunc(s.Faults, func(a, b fabric.Fault) int {
			return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Of, b.Of))
		})
	})
}

// Network is one that is started, and may fail alone. It is safe for concurrent use.
type Network struct {
	site   Site
	engine Engine
	keeper Keeper // nil for nothing

	mu      sync.Mutex
	status  Status
	changed chan struct{}
	faults  map[string][]fabric.Fault
	run     context.Context // of the engine, nil while it does not run
	loop    *loop           // nil where it is down
	closed  bool
}

// loop is from a Start to a Stop.
type loop struct {
	stop context.CancelFunc
	over chan struct{}
	wake chan struct{}
	// Network.mu is held.
	waits, ends bool // for wake, and by stop
}

// New is for the packages that make a network, and so is the Report. The keeper may be nil.
func New(site Site, e Engine, k Keeper) (*Network, Report) {
	n := &Network{site: site.whole(), engine: e, keeper: k, status: Status{Phase: Down}, changed: make(chan struct{}),
		faults: map[string][]fabric.Fault{}}
	return n, Report{n}
}

func (s Site) whole() Site {
	if s.Log == nil {
		s.Log = slog.New(slog.DiscardHandler)
	}
	if s.Clock == nil {
		s.Clock = fabric.Real{}
	}
	return s
}

// Status is that of now, and a channel that is closed once there is another.
func (n *Network) Status() (Status, <-chan struct{}) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.status, n.changed
}

func (n *Network) set(change func(*Status)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.become(change)
}

// become requires n.mu.
func (n *Network) become(change func(*Status)) {
	defer func() { // Told is the caller's, and may panic
		close(n.changed)
		n.changed = make(chan struct{})
	}()
	change(&n.status)
	if n.site.Told != nil {
		n.site.Told(n.status)
	}
}

// Start has it run until Stop, and returns at once: Status says what comes of it. One that runs is left alone, and one that
// failed is started again. It may be refused with ErrEnding or ErrClosed.
func (n *Network) Start() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	switch l := n.loop; {
	case n.closed:
		return ErrClosed
	case l == nil:
		// A panic of a run is not to end what starts the next one, so ctx is not the group's.
		group, _ := held.New(context.Background())
		ctx, cancel := context.WithCancel(context.Background())
		l = &loop{stop: cancel, over: make(chan struct{}), wake: make(chan struct{}, 1)}
		n.loop = l
		group.Go(func() {
			defer n.leave(l)
			if err := held.Call(func() error { n.repeat(ctx, l); return nil }); err != nil {
				n.fail(err)
				<-ctx.Done()
			}
		})
	case l.ends || n.status.Phase == Failed && !l.waits:
		return ErrEnding
	case n.status.Phase != Failed:
		return nil
	default:
		l.waits = false
		l.wake <- struct{}{}
	}
	n.become(func(s *Status) { s.Phase = Starting })
	return nil
}

// StartAndWait is Start, and is over once the network is up. It is ErrFailed where the network failed, and does nothing to one
// that is up.
func (n *Network) StartAndWait(ctx context.Context) error {
	before, _ := n.Status()
	if err := n.Start(); err != nil {
		return err
	}
	for {
		s, changed := n.Status()
		switch {
		case s.Phase == Up:
			return nil
		case s.Failures > before.Failures:
			return ErrFailed
		case s.Phase == Down:
			return ErrClosed
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (n *Network) leave(l *loop) {
	n.mu.Lock()
	defer n.mu.Unlock()
	defer close(l.over)
	n.loop = nil
	n.become(func(s *Status) { s.Phase = Down })
}

func (n *Network) repeat(ctx context.Context, l *loop) {
	for err := n.once(ctx); ctx.Err() == nil; {
		n.log("a network failed", "error", err)
		var again <-chan time.Time
		if n.site.RestartAfter > 0 {
			again = n.site.Clock.After(n.site.RestartAfter)
		}
		n.mu.Lock()
		l.waits = true
		n.mu.Unlock()
		select {
		case <-l.wake:
		case <-again:
			if err = held.Call(func() error { n.again(l); return nil }); err != nil {
				n.panicked(err)
				n.fail(err)
				continue
			}
		case <-ctx.Done():
			return
		}
		err = n.once(ctx)
	}
}

// again ends the pause of a network that starts by itself.
func (n *Network) again(l *loop) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if !l.waits { // it was woken too
		<-l.wake
	}
	l.waits = false
	n.become(func(s *Status) { s.Phase = Starting })
}

// once is one run, in the phase Starting. A panic is told at once, whatever the rest takes to end.
func (n *Network) once(ctx context.Context) error {
	group, run := held.New(ctx)
	defer group.End()
	n.mu.Lock()
	n.run = run
	n.mu.Unlock()
	over := make(chan error, 1)
	group.Go(func() { over <- held.Call(func() error { return n.engine.Run(run) }) })
	var err error
	select {
	case err = <-over:
	case <-run.Done():
		if p := group.Err(); p != nil {
			n.fail(p)
		}
		err = <-over
	}
	switch err = cmp.Or(group.Err(), err); {
	case ctx.Err() == nil:
		err = cmp.Or(err, ErrEnded)
	case !errors.Is(err, ErrPanic):
		err = nil
	}
	n.panicked(err)
	n.fail(err)
	return err
}

// panicked logs where a panic was, and nothing of another error.
func (n *Network) panicked(err error) {
	if p, ok := errors.AsType[*held.Panic](err); ok {
		n.log("a panic ended a network", "error", err, "stack", string(p.Stack))
	}
}

// log holds a panic of the log, as the network is to start again after it.
func (n *Network) log(text string, args ...any) {
	held.Call(func() error { n.site.Log.Error(text, args...); return nil }) //nolint:errcheck // there is nobody to tell
}

// fail is for the end of a run, with nil where it was to end. A panic of Told is held, as the run may still have to end.
func (n *Network) fail(err error) {
	n.panicked(held.Call(func() error { n.failed(err); return nil }))
}

func (n *Network) failed(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.run = nil
	clear(n.faults)
	n.become(func(s *Status) {
		s.Trouble, s.Faults, s.Cut, s.Devices = nil, nil, nil, nil
		if err != nil && s.Phase != Failed {
			s.Reason = Ended
			if errors.Is(err, ErrPanic) {
				s.Reason = Panicked
			} else if s.Phase == Starting {
				s.Reason = NotStarted
			}
			s.Phase, s.Err = Failed, err
			s.Failures++
		}
	})
}

// Stop has it down, and waits until all that it ran has ended, or until ctx has. In the latter case it still ends.
func (n *Network) Stop(ctx context.Context) error {
	n.mu.Lock()
	l := n.loop
	if l != nil {
		l.ends = true
	}
	n.mu.Unlock()
	if l == nil {
		return nil
	}
	l.stop()
	select {
	case <-l.over:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close is Stop for good, and lets go of what it keeps, so that another may have its directory.
func (n *Network) Close(ctx context.Context) error {
	n.mu.Lock()
	n.closed = true
	n.mu.Unlock()
	if err := n.Stop(ctx); err != nil {
		return err
	}
	if n.keeper == nil {
		return nil
	}
	return n.keeper.Close()
}

// Fail makes a fault now. A repeat changes nothing. It is refused with ErrDown where the network is not up, and with the errors
// of package fabric where it lacks what is to fail. Faults end with the run: a network that starts again has none.
func (n *Network) Fail(ctx context.Context, f fabric.Fault) error {
	return n.act(ctx, f, n.engine.Fail)
}

// Mend undoes one. It does nothing where there is none.
func (n *Network) Mend(ctx context.Context, f fabric.Fault) error {
	return n.act(ctx, f, n.engine.Mend)
}

func (n *Network) act(ctx context.Context, f fabric.Fault, do func(context.Context, fabric.Fault) error) error {
	return Report{n}.Do(ctx, func(ctx context.Context) error { return do(ctx, f) })
}

// Do asks something of a network that is up, for as long as that runs, and else gives ErrDown.
func (r Report) Do(ctx context.Context, do func(context.Context) error) error {
	n := r.n
	n.mu.Lock()
	run, phase := n.run, n.status.Phase
	n.mu.Unlock()
	if run == nil || phase != Up {
		return ErrDown
	}
	group, within := held.New(ctx)
	defer group.End()
	defer group.After(run, group.End)()
	err := held.Call(func() error { return do(within) })
	if err != nil && run.Err() != nil {
		return ErrDown
	}
	return err
}

// Save is what the network owns, at one instant, for Restore. It may be asked at any time before Close, and is nil where the
// network keeps nothing. What it leaves out is what is found or worked out anew, and what is made to fail.
func (n *Network) Save() []byte {
	if n.keeper == nil {
		return nil
	}
	return n.keeper.Save()
}

// Restore has it own what Save gave, in this program or in another. After an error nothing changed. It may be called at any time
// before Close.
func (n *Network) Restore(ctx context.Context, saved []byte) error {
	if n.keeper != nil {
		return held.Call(func() error { return n.keeper.Restore(ctx, saved) })
	}
	if len(saved) > 0 {
		return ErrKept
	}
	return nil
}

// Hold has nothing that the network owns change until release is called, so that Save of several networks is of one instant.
// Whoever changes it meanwhile waits, and Restore does too. It is errors.ErrUnsupported where the Keeper is no Holder.
func (n *Network) Hold(ctx context.Context) (release func(), err error) {
	if n.keeper == nil {
		return func() {}, nil
	}
	h, ok := n.keeper.(Holder)
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return h.Hold(ctx)
}

// Check gives the error by which Restore would refuse what was saved, and changes nothing.
func (n *Network) Check(saved []byte) error {
	if n.keeper == nil {
		if len(saved) > 0 {
			return ErrKept
		}
		return nil
	}
	h, ok := n.keeper.(Holder)
	if !ok {
		return errors.ErrUnsupported
	}
	return held.Call(func() error { return h.Check(saved) })
}
