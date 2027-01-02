// SPDX-License-Identifier: Apache-2.0

// Package site is a site that has networks and nothing else: it holds the cables and the power, does what a driver asks for, now
// or later, numbers what changes, and saves all of it at one instant. It is for where no other program holds these.
package site

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/api/validity"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/internal/held"
	"github.com/sineferro/flightpath/network"
)

// Member is one network of a site.
type Member struct {
	Name, Kind string
	*network.Network
	// Settle waits until the network has the cables and the power as they are now. It is nil where there is nothing to wait for.
	Settle func(context.Context) error
	// Period ends one and begins the next. It is nil for a network whose cables can have no limit.
	Period func(context.Context) (fabric.Period, error)
	At     func() At
	// Devices are the enclosures that the network runs in QEMU. A site with any goes by the real time, and is in no snapshot.
	Devices []string
}

// Config is what a site is made of. The networks have the cables as their Source, and nobody else changes these.
type Config struct {
	Cables   *fabric.Cables
	HasPort  func(cable, to fabric.End) bool // whether the plug of the cable from there can go to a port
	Networks []Member
	Clock    fabric.Clock // nil for the real one
	Keep     string       // the file for the next run to go on from, "" for none
	From     *Kept        // what Resume gave, nil for a site that begins anew
	Log      *slog.Logger // nil for none
	Parent   *Parent      // nil for a site that is free
	Base     clock.Clock  // of this computer, by which a hold ends and a store is tried again. nil for the real one
}

// Site is safe for concurrent use.
type Site struct {
	Config
	ctx   context.Context
	group *held.Group
	begun time.Time
	turn  chan struct{} // full for one act, snapshot or restore at a time

	mu      sync.Mutex // held after turn, and never for long
	seen    view
	log     *eventlog.Log[Event]
	doing   int // the number of the act that is being done, 0 for one that did not wait
	waiting []Waiting
	current *Waiting      // of those that waited, the one that is being done
	given   int           // the last number of an act
	stirred chan struct{} // has one where waiting is another
	doubts  validity.Reasons
	unkept  bool // the last store failed

	holds *driven.Holds

	storing sync.Mutex // held before mu
	stored  []byte
}

// New is a site that follows its networks until ctx ends. What they are like now is no event, but for one that failed before.
func New(ctx context.Context, c Config) *Site {
	if c.Clock == nil {
		c.Clock = fabric.Real{}
	}
	if c.Base == nil {
		c.Base = clock.Real()
	}
	if c.Log == nil {
		c.Log = slog.New(slog.DiscardHandler)
	}
	s := &Site{Config: c, begun: c.Clock.Now(), turn: make(chan struct{}, 1),
		log:     eventlog.New(kept, func(e *Event, seq uint64) { e.Seq = seq }),
		stirred: make(chan struct{}, 1)}
	s.holds = driven.NewHolds(s.log.Run(), c.Base, s, holdLimit)
	s.group, s.ctx = held.New(ctx)
	if c.Parent != nil {
		c.Parent.heard.Hear() // the networks took their time to begin
	}
	s.seen = s.see()
	if c.From != nil {
		s.resume(c.From)
	}
	s.begins()
	s.store(false)
	s.group.Go(s.keep)
	if c.Parent != nil {
		s.group.Go(func() { c.Parent.heard.Follow(s.ctx, func(bool) { s.glance() }) })
	}
	for _, n := range c.Networks {
		s.group.Go(func() {
			for {
				_, changed := n.Status()
				s.glance()
				select {
				case <-changed:
				case <-s.ctx.Done():
					return
				}
			}
		})
	}
	return s
}

// begins tells of the networks that failed while others were still starting.
func (s *Site) begins() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, n := range s.Networks {
		if is, failed := s.seen.told[n.Name].After(network.Status{}); failed {
			s.tell(failure(n.Name, is))
		}
		for _, name := range n.Devices {
			if d := s.seen.told[n.Name].Devices[name]; d.State == deviceFailed {
				s.tell(Event{Kind: DeviceFailed, Key: name, Error: d.Why})
			}
		}
	}
}

func (s *Site) hasDevices() bool {
	return slices.ContainsFunc(s.Networks, func(n Member) bool { return len(n.Devices) > 0 })
}

// Done is closed once the site has ended, with its context or by a panic, which Wait gives.
func (s *Site) Done() <-chan struct{} { return s.ctx.Done() }

// Wait is until all that the site runs has ended, and keeps it as ended in order. The networks are not its own to end.
func (s *Site) Wait() error {
	s.group.Wait()
	s.holds.End()
	err := s.group.Err()
	if err == nil {
		s.store(true)
	}
	return err
}

func (s *Site) glance() {
	defer s.store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
}

// now never goes back but by a parent's first line, as the clock of a computer may when somebody sets it.
func (s *Site) now() time.Time { return s.begun.Add(s.Clock.Now().Sub(s.begun)).Round(0).UTC() }

// Now is the time of the site.
func (s *Site) Now() time.Time { return s.now() }

func (s *Site) begin() error {
	select {
	case s.turn <- struct{}{}:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func (s *Site) end() { <-s.turn }

// Why an act is refused, beside the errors of fabric and network. Nothing was changed then.
var (
	ErrUnknown = errors.New("site: there is nothing of this name")
	ErrNoEntry = errors.New("site: no act was given this number")
	ErrOver    = errors.New("site: the act is under way, or was done, refused or taken back")
	ErrNoFault = errors.New("site: there is no fault of this kind")
	ErrAct     = errors.New("site: an act changes one thing")
	ErrDevices = errors.New("site: a device in QEMU goes by the real time, and is in no snapshot")
	// ErrNoAnswer is a network that did not say in time that it has an act in force. The act may have been done.
	ErrNoAnswer = errors.New("site: the network did not answer")
)

const (
	maxDelay    = time.Hour // of a cable
	answerLimit = 10 * time.Second
)

// Act is one of these. It says what shall be so, and a repeat changes nothing.
type Act struct {
	FactAct `json:"act,omitzero" doc:"The act on a cable or the power, one member of these."`
	Fault   *FaultAct `json:"network,omitempty" doc:"The act on a network."`
}

// FactAct is an act on what the networks run over.
type FactAct struct {
	Path *PathAct `json:"path,omitempty" doc:"A cable is pulled or put back."`
	Link *LinkAct `json:"link,omitempty" doc:"Something about a cable changes."`
	Feed *FeedAct `json:"feed,omitempty" doc:"The power of an enclosure is switched."`
}

// PathAct has a cable be out, or in.
type PathAct struct {
	Path string `json:"path" doc:"The path, which is the name of the cable's link."`
	Out  bool   `json:"out" doc:"Whether the cable is to be pulled."`
}

// LinkAct changes one thing about a cable.
type LinkAct struct {
	Link  string             `json:"link" doc:"The link, by its name, which is its 'a' end."`
	To    *string            `json:"to,omitempty" doc:"The port for the plug of the 'b' end, as 'enclosure/port'."`
	Loss  *float64           `json:"loss,omitempty" doc:"The part of the frames to lose, each way." minimum:"0" maximum:"1"`
	Delay *duration.Duration `json:"delay,omitempty" doc:"How long a frame takes, each way: '1h' at most."`
}

// FeedAct switches the power of an enclosure.
type FeedAct struct {
	Feed string `json:"feed" doc:"The feed, which is the name of the enclosure."`
	On   bool   `json:"on" doc:"Whether it is to give power."`
}

// key is what the act is for, as an event has it.
func (a Act) key() string {
	switch {
	case a.Path != nil:
		return "path/" + a.Path.Path
	case a.Link != nil:
		return "link/" + a.Link.Link
	case a.Feed != nil:
		return "feed/" + a.Feed.Feed
	}
	return faultKey(a.Fault.Network, a.Fault.Fault)
}

// Waiting is an act that is for later.
type Waiting struct {
	ID int       `json:"id"`
	At time.Time `json:"at"`
	Act
}

// entry has the act's name in the operator API, and the body that it takes there.
func (w Waiting) entry() Entry {
	e := Entry{ID: w.ID, Due: w.At}
	switch {
	case w.Path != nil:
		e.Act, e.Body = "facts-path", w.Path
	case w.Link != nil:
		e.Act, e.Body = "facts-link", w.Link
	case w.Feed != nil:
		e.Act, e.Body = "facts-feed", w.Feed
	default:
		e.Act, e.Body = "networks-fault", w.Fault
	}
	return e
}

// Schedule is the act that is under way, if it had to wait, and those that wait, in the order in which they are done, and the
// time. Once an act is gone all events of it are there.
func (s *Site) Schedule() (now time.Time, all []Entry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all = []Entry{}
	if s.current != nil {
		all = append(all, s.current.entry())
	}
	for _, w := range s.waiting {
		all = append(all, w.entry())
	}
	return s.now(), all
}

// Do does an act at an instant, zero for now, and as soon as may be for one that has passed, and gives the number of one that
// waits and the instant. What can be told to be wrong already is refused at once. An act is done once every network that is up
// has it in force, and ErrNoAnswer where one does not say so in time.
func (s *Site) Do(at time.Time, a Act) (id int, done time.Time, err error) {
	if err := s.known(a); err != nil {
		return 0, at, err
	}
	if at.IsZero() {
		if err := s.begin(); err != nil {
			return 0, at, err
		}
		defer s.end()
		return 0, s.now(), s.do(0, a)
	}
	defer s.store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.given++
	s.wait(Waiting{s.given, at.UTC(), a})
	return s.given, at.UTC(), nil
}

// wait requires s.mu. Two of one instant are done in the order in which they were given.
func (s *Site) wait(w Waiting) {
	s.waiting = append(slices.Clone(s.waiting), w)
	slices.SortFunc(s.waiting, func(a, b Waiting) int { return cmp.Or(a.At.Compare(b.At), a.ID-b.ID) })
	s.stir()
}

// stir has keep look anew at what it waits for.
func (s *Site) stir() {
	select {
	case s.stirred <- struct{}{}:
	default:
	}
}

// Clear takes back every act that waits.
func (s *Site) Clear() {
	defer s.store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.waiting = nil
}

// Cancel takes back an act that waits. One that has begun is ErrOver, and one that never was ErrNoEntry.
func (s *Site) Cancel(id int) error {
	defer s.store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.waiting, func(w Waiting) bool { return w.ID == id })
	switch {
	case i >= 0:
		s.waiting = slices.Delete(slices.Clone(s.waiting), i, i+1)
		return nil
	case id > 0 && id <= s.given:
		return ErrOver
	}
	return ErrNoEntry
}

// keep does what waits when it is due, and stores again what could not be.
func (s *Site) keep() {
	for {
		select {
		case <-s.due():
			if s.next() != nil {
				return
			}
		case <-s.retry():
			s.store(false)
		case <-s.stirred:
		case <-s.ctx.Done():
			return
		}
	}
}

// due is for the first act that waits, and nil without one.
func (s *Site) due() <-chan time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiting) == 0 {
		return nil
	}
	return s.Clock.After(s.waiting[0].At.Sub(s.now()))
}

// next does the first act that waits, if it is due. Its error is the end of the site.
func (s *Site) next() error {
	if err := s.begin(); err != nil {
		return err
	}
	defer s.end()
	w, is := s.take()
	if !is {
		return nil
	}
	err := s.do(w.ID, w.Act)
	if err != nil && s.ctx.Err() != nil {
		return nil // nobody knows what came of it, so it stays in the schedule
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.doing = w.ID
		kind := Refused
		if w.Fault != nil {
			kind = NetworkRefused
		}
		s.tell(Event{Kind: kind, Key: w.key(), Value: Reason(err)})
		s.doing = 0
	}
	s.current = nil
	return nil
}

func (s *Site) take() (w Waiting, is bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.waiting) == 0 || s.waiting[0].At.After(s.now()) {
		return w, false
	}
	w, s.waiting = s.waiting[0], s.waiting[1:]
	s.current = &w
	return w, true
}

// known refuses an act for what does not depend on when it is done.
func (s *Site) known(a Act) error {
	if l := a.Link; count(a.Path != nil, l != nil, a.Feed != nil, a.Fault != nil) != 1 ||
		l != nil && count(l.To != nil, l.Loss != nil, l.Delay != nil) != 1 {
		return ErrAct
	}
	if s.Parent != nil && a.Fault == nil {
		return ErrDriven
	}
	has := s.Cables.Save()
	link := func(name string) bool {
		return slices.ContainsFunc(has.Links, func(l fabric.Link) bool { return text(l.A) == name })
	}
	switch {
	case a.Path != nil && !link(a.Path.Path), a.Link != nil && !link(a.Link.Link):
		return ErrUnknown
	case a.Link != nil && a.Link.To != nil && !s.HasPort(end(a.Link.Link), end(*a.Link.To)):
		return ErrUnknown
	case a.Link != nil && (a.Link.Loss != nil && !(*a.Link.Loss >= 0 && *a.Link.Loss <= 1) ||
		a.Link.Delay != nil && (a.Link.Delay.Duration < 0 || a.Link.Delay.Duration > maxDelay)):
		return fabric.ErrQuality
	case a.Feed != nil:
		if _, there := has.Power[a.Feed.Feed]; !there {
			return ErrUnknown
		}
	case a.Fault != nil:
		if _, err := s.member(a.Fault.Network); err != nil {
			return err
		}
		if !slices.Contains(fabric.Kinds, a.Fault.Kind) {
			return ErrNoFault
		}
	}
	return nil
}

func count(all ...bool) (n int) {
	for _, is := range all {
		if is {
			n++
		}
	}
	return n
}

func (s *Site) member(name string) (Member, error) {
	i := slices.IndexFunc(s.Networks, func(n Member) bool { return n.Name == name })
	if i < 0 {
		return Member{}, ErrUnknown
	}
	return s.Networks[i], nil
}

// do requires s.turn. All that changes while it goes on is told as the act's.
func (s *Site) do(id int, a Act) error {
	defer s.store(false)
	err := s.open(id, a)
	if a.Fault != nil {
		n, _ := s.member(a.Fault.Network) //nolint:errcheck // known has seen it
		to := n.Mend
		if a.Fault.On {
			to = n.Fail
		}
		err = s.fault(to, a.Fault.Fault)
	}
	err = cmp.Or(err, s.settle())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	s.doing = 0
	return err
}

// fault has a network do an act on a fault, and waits for it only so long.
func (s *Site) fault(do func(context.Context, fabric.Fault) error, f fabric.Fault) error {
	limited, cancel := context.WithTimeout(s.ctx, answerLimit)
	defer cancel()
	err := do(limited, f)
	if err != nil && word(err) == "" && s.ctx.Err() == nil {
		return ErrNoAnswer
	}
	return err
}

// open begins an act, and does one on the cables or the power.
func (s *Site) open(id int, a Act) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	s.doing = id
	if a.Fault != nil {
		return nil
	}
	defer s.look()
	return s.cable(a)
}

func (s *Site) cable(a Act) error {
	switch {
	case a.Feed != nil:
		return s.Cables.Power(a.Feed.Feed, a.Feed.On)
	case a.Path != nil:
		return s.Cables.Plug(s.link(a.Path.Path).A, !a.Path.Out)
	}
	l := s.link(a.Link.Link)
	switch {
	case a.Link.To != nil:
		return s.Cables.Move(l.A, end(*a.Link.To))
	case a.Link.Loss != nil:
		return s.Cables.Impair(l.A, *a.Link.Loss, l.Delay)
	}
	return s.Cables.Impair(l.A, l.Loss, a.Link.Delay.Duration)
}

func (s *Site) link(name string) fabric.Link {
	all := s.Cables.Save().Links
	return all[slices.IndexFunc(all, func(l fabric.Link) bool { return text(l.A) == name })]
}

// settle waits for the networks that are up, and for all of them only so long. One that fails meanwhile is told of by its phase.
func (s *Site) settle() (err error) {
	for name, late := range s.settled(func(limited context.Context, n Member) bool {
		n.Settle(limited) //nolint:errcheck // as said
		return limited.Err() != nil && s.ctx.Err() == nil
	}) {
		if late {
			s.Log.Warn("a network does not say that it has the cables and the power as they are", "network", name)
			err = ErrNoAnswer
		}
	}
	return err
}

// settled asks each network that has something to wait for, side by side and under one limit.
func (s *Site) settled(ask func(context.Context, Member) bool) map[string]bool {
	limited, cancel := context.WithTimeout(s.ctx, answerLimit)
	defer cancel()
	group, limited := held.New(limited)
	defer group.End()
	var mu sync.Mutex
	all := map[string]bool{}
	for _, n := range s.Networks {
		if n.Settle == nil {
			continue
		}
		group.Go(func() {
			is := ask(limited, n)
			mu.Lock()
			defer mu.Unlock()
			all[n.Name] = is
		})
	}
	group.Wait()
	return all
}

// Start has a network that failed run again, and is over once it is up. It does nothing for one that is up.
func (s *Site) Start(name string) error {
	n, err := s.member(name)
	if err != nil {
		return err
	}
	defer s.glance()
	return n.StartAndWait(s.ctx)
}

// Period ends the period of a network whose cables have a limit, and begins the next.
func (s *Site) Period(name string) (p Period, err error) {
	n, err := s.member(name)
	if err != nil {
		return p, err
	}
	if n.Period == nil {
		return p, fabric.ErrNoLimit
	}
	of, err := n.Period(s.ctx)
	if err != nil {
		return p, err
	}
	p = Period{Seconds: of.Seconds, Verdict: of.Verdict, Spoiled: of.Spoiled, Because: of.Because, Cables: []Carried{}}
	for _, e := range of.CannotWait {
		p.CannotWait = append(p.CannotWait, text(e))
	}
	for _, c := range of.Cables {
		p.Cables = append(p.Cables, Carried{From: text(c.From), To: text(c.To), Limit: c.Limit, Bytes: c.Bytes,
			Packets: c.Packets, Share: c.Share, Waited: c.Waited, Lost: c.Lost})
	}
	return p, nil
}

// reasons is the fixed word for each error, as a refusal and an event have it.
var reasons = map[error]string{
	ErrUnknown: "invalid", ErrNoEntry: "no-entry", ErrOver: "not-pending", ErrNoAnswer: "no-answer",
	fabric.ErrTaken: "conflict", fabric.ErrQuality: "bad-body", ErrNoFault: "bad-body", ErrAct: "bad-body",
	fabric.ErrKind: "no-fault", fabric.ErrNoLimit: "no-limit",
	fabric.ErrNoManager: "no-manager", fabric.ErrNoPartition: "no-partition", fabric.ErrNoSwitch: "no-switch",
	fabric.ErrNoAPI: "no-api", network.ErrDown: "network-down", network.ErrEnding: "not-ended",
	network.ErrFailed: "not-started",
	ErrDevices:        "devices",
	ErrDriven:         "driven", ErrFree: "free", driven.ErrLine: "bad-body",
	driven.ErrHeld: driven.Held, driven.ErrNotHeld: driven.NotHeld,
	ErrExists: "exists", ErrNotWritten: "not-written", ErrNoFile: "no-file", ErrSnapshot: "not-snapshot",
	ErrVersion: "other-version", ErrOtherSite: "other-site", ErrHalf: HalfRestored,
}

// Reason is the word for an error, "stopping" for one that only the end of the site can have made.
func Reason(err error) string { return cmp.Or(word(err), "stopping") }

func word(err error) string {
	for of, word := range reasons {
		if errors.Is(err, of) {
			return word
		}
	}
	return ""
}

// Words is every word that Reason gives.
func Words() []string {
	return slices.Compact(slices.Sorted(maps.Values(reasons)))
}
