// SPDX-License-Identifier: Apache-2.0

// Package fake is a second server of the API of package fabricapi, trivial on purpose: it keeps cables and power and carries
// nothing over them. Of a device it keeps the state, which Guest changes. It is for the tests of a program that drives a run,
// and passes package fabrictest.
//
// It takes no token, serves no document of itself, and answers no questions in GraphQL.
package fake

import (
	"context"
	jsonv1 "encoding/json" // which takes a time.Duration
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"io"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sineferro/libhootl/api/driven"
	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/fabric"
	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/held"
)

// Network is the name of the one network, which takes the fault fabric.APIDown.
const Network = "cables"

// Config is what a Server is made of.
type Config struct {
	Cables [][2]string // the two ends of each, as 'enclosure/port'
	Driven bool        // a parent sets the facts
	Part   string      // that it is of networks that are split
	// Devices are the enclosures that QEMU would run. Each boots at the start and whenever it gets power.
	Devices []string
	// Strange has it be what a client must take all the same: what comes of an act is there only after a further read, no
	// network is settled, answers have a member, an event and words that nobody knows, and a scale and a snapshot are refused.
	Strange bool
	// Base is the clock of the computer, nil for the real one: a hold ends by it, a parent is missed by it, and the time of the
	// run is made of it.
	Base clock.Clock
}

// silence is how long a parent may say nothing.
const silence = 10 * time.Second

// Server is an http.Handler, safe for concurrent use. Close it after use.
type Server struct {
	Config
	mux *http.ServeMux
	log *eventlog.Log[event]
	// It is never called with s.mu, which it takes itself when a hold ends.
	holds  *driven.Holds
	parent *driven.Parent
	group  *held.Group

	mu      sync.Mutex
	cables  *fabric.Cables
	faults  []fabric.Fault
	time    *driven.Clock
	steps   driven.Steps[fabricapi.Set]
	held    chan struct{} // closed at the release, nil where there is no hold
	lined   bool          // a line came
	silent  bool          // the parent is missed
	given   int           // the newest number of an act that had to wait
	waiting []*later
	pending []func()      // of a Strange one: what has not come to be yet
	stirred chan struct{} // closed where that may have become more that can come
	devices map[string]string
	failed  uint64 // the number of the newest failure of a device that was not accepted
}

// later is an act that waits for its instant, and then for the end of a hold.
type later struct {
	fabricapi.Entry
	ripe   bool
	change func()
}

type event struct {
	fabricapi.Event
	Odd string `json:"shoeSize,omitempty"`
}

type refusal struct {
	status   int
	Reason   string `json:"reason"`
	Expected uint64 `json:"expected,omitzero"`
}

func (r *refusal) Error() string { return r.Reason }

func no(reason string) error { return &refusal{status: http.StatusConflict, Reason: reason} }

var errBody = &refusal{status: http.StatusBadRequest, Reason: "bad-body"}

// New is a server with all cables in and power everywhere.
func New(c Config) (*Server, error) {
	var links []fabric.Link
	for _, of := range c.Cables {
		links = append(links, fabric.Link{A: end(of[0]), B: end(of[1]), Up: true})
	}
	cables, err := fabric.NewCables(links)
	if err != nil {
		return nil, err
	}
	s := &Server{Config: c, mux: http.NewServeMux(), cables: cables, stirred: make(chan struct{}),
		time: driven.NewClock(c.Base), devices: map[string]string{},
		log: eventlog.New(10000, func(e *event, seq uint64) { e.Seq = seq })}
	for _, name := range c.Devices {
		s.devices[name] = deviceBooting
	}
	s.holds = driven.NewHolds(s.log.Run(), c.Base, s.time, 30*time.Second)
	base := c.Base
	if base == nil {
		base = clock.Real()
	}
	s.parent = driven.NewParent(base, silence)
	group, ctx := held.New(context.Background())
	if s.group = group; c.Driven {
		group.Go(func() { s.parent.Follow(ctx, s.missed) })
	}
	s.mux.HandleFunc("GET /v0/status", s.status)
	s.mux.HandleFunc("GET /v0/changes", s.changes)
	call(s, "facts/set", s.setFacts)
	call(s, "facts/path", s.path)
	call(s, "facts/feed", s.feed)
	serve(s, "clock/line", s.setLine) // what waits may become due by it
	call(s, "accept", s.accept)
	s.mux.HandleFunc("GET /v0/schedule", s.schedule)
	call(s, "schedule/add", s.add)
	call(s, "schedule/clear", s.clear)
	call(s, "networks/fault", s.fault)
	serve(s, "networks/hold", s.hold)
	serve(s, "networks/release", s.release)
	serve(s, "snapshot", s.snapshot)
	call(s, "restore", s.restore)
	call(s, "restore/check", s.check)
	return s, nil
}

// Close ends what goes on without a call.
func (s *Server) Close() {
	s.group.End()
	s.group.Wait()
}

func (s *Server) missed(silent bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.silent = silent
	s.log.Append(s.event("no-parent", "", onOff[silent]))
}

var onOff = map[bool]string{true: "on", false: "off"}

const (
	deviceOff     = "off"
	deviceBooting = "booting"
	deviceReady   = "ready"
	deviceFailed  = "failed"
)

// Guest has the guest of a device with power come to a state: 'ready' from 'booting', and 'booting', 'halted' or 'failed' from
// any.
func (s *Server) Guest(enclosure, state string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	was, is := s.devices[enclosure]
	if !is || was == deviceOff || state == deviceReady && was != deviceBooting {
		return
	}
	s.tell(0, func() { s.devices[enclosure] = state })
}

// powered has each device be as its power says. It requires s.mu.
func (s *Server) powered(before map[string]fabric.Enclosure) {
	has, _ := s.cables.State()
	for name := range s.devices {
		e := has.Enclosures[name]
		switch {
		case !e.Powered:
			s.devices[name] = deviceOff
		case !before[name].Powered || before[name].Run.Life != e.Run.Life:
			s.devices[name] = deviceBooting
		}
	}
}

// ServeHTTP is an http.Handler's.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// call has an act answer at a path. Each is under s.mu.
func call[In any](s *Server, path string, do func(context.Context, In) (any, error)) {
	serve(s, path, func(ctx context.Context, in In) (any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return do(ctx, in)
	})
}

func serve[In any](s *Server, path string, do func(context.Context, In) (any, error)) {
	s.mux.HandleFunc("POST /v0/"+path, func(w http.ResponseWriter, r *http.Request) {
		var in In
		if b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20)); err != nil {
			s.answer(w, nil, errBody)
			return
		} else if len(b) > 0 && json.Unmarshal(b, &in) != nil {
			s.answer(w, nil, errBody)
			return
		}
		out, err := do(r.Context(), in)
		s.answer(w, out, err)
	})
}

func (s *Server) answer(w http.ResponseWriter, out any, err error) {
	status := http.StatusOK
	if of, is := errors.AsType[*refusal](err); is {
		status, out = of.status, of
	} else if err != nil {
		status, out = http.StatusConflict, refusal{Reason: "invalid"}
	} else if out == nil || reflect.ValueOf(out).IsZero() {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	b, err := json.Marshal(out, json.Deterministic(true))
	if err != nil {
		panic(err) // a type of this package or of fabricapi
	}
	if s.Strange {
		b = append([]byte(`{"shoeSize":7,`), b[1:]...)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(jsontext.Value(b)) //nolint:errcheck // the client may have gone
}

// wait is until there is no hold. It requires s.mu, and has it again when it returns.
func (s *Server) wait(ctx context.Context) error {
	for s.held != nil && !s.Strange {
		over := s.held
		s.mu.Unlock()
		select {
		case <-over:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

// do has what an act changes come to be: now, or for a Strange one after the next read. The number is 0 of one that had not to
// wait. It requires s.mu.
func (s *Server) do(id int, change func()) {
	if s.Strange {
		s.pending = append(s.pending, func() { s.tell(id, change) })
		s.stir()
		return
	}
	s.tell(id, change)
}

// stir has those that wait for changes let what is pending come. It requires s.mu.
func (s *Server) stir() {
	close(s.stirred)
	s.stirred = make(chan struct{})
}

// come requires s.mu.
func (s *Server) come() {
	if s.held != nil {
		return
	}
	for _, change := range s.pending {
		change()
		s.log.Append(s.event("weather", "sky", "cloudy"))
	}
	s.pending = nil
}

func (s *Server) event(kind, key, value string) event {
	e := event{Event: fabricapi.Event{At: s.now(), Kind: kind, Key: key, Value: value}}
	if s.Strange {
		e.Odd = "44"
	}
	return e
}

// tell makes a change, and appends what is another after it. It requires s.mu.
func (s *Server) tell(id int, change func()) {
	was, faults, devices := s.facts(), slices.Clone(s.faults), maps.Clone(s.devices)
	has, _ := s.cables.State()
	change()
	s.powered(has.Enclosures)
	is := s.facts()
	var all []event
	add := func(kind, key, value string) {
		e := s.event(kind, key, value)
		e.ActID = id
		all = append(all, e)
	}
	for _, name := range slices.Sorted(maps.Keys(is.Feeds)) {
		if on := is.Feeds[name].On; on != was.Feeds[name].On {
			add("fact", "feed/"+name, onOff[on])
		}
	}
	for i, l := range is.Links {
		if out := is.Paths[l.A].Out; out != was.Paths[l.A].Out {
			add("fact", "path/"+l.A, map[bool]string{true: "out", false: "in"}[out])
		}
		old := was.Links[i]
		if l.Up != old.Up || l.To != old.To || l.Loss != old.Loss || l.Delay != old.Delay || carrier(l) != carrier(old) {
			add("fact", "link/"+l.A, map[bool]string{true: "up", false: "down"}[l.Up])
			all[len(all)-1].Carrier = carrier(l)
		}
	}
	failed := false
	for _, name := range slices.Sorted(maps.Keys(s.devices)) {
		if now := s.devices[name]; now != devices[name] {
			add("device", name, now)
			if now == deviceFailed {
				const why = "its guest was made to fail"
				all[len(all)-1].Error, failed = why, true
				add("device-failed", name, "")
				all[len(all)-1].Error = why
			}
		}
	}
	for _, f := range []struct {
		in, not []fabric.Fault
		value   string
	}{{faults, s.faults, "off"}, {s.faults, faults, "on"}} {
		for _, one := range f.in {
			if !slices.Contains(f.not, one) {
				add("network-fault", Network+"/"+string(one.Kind), f.value)
			}
		}
	}
	s.log.Append(all...)
	if failed {
		s.failed = s.log.Last()
	}
}

// carrier is why a link has none.
func carrier(l fabricapi.Link) string {
	if i := slices.IndexFunc(l.Why, func(c fabricapi.Cause) bool { return c.Cause == "no-carrier" }); i >= 0 {
		return l.Why[i].Value
	}
	return ""
}

func (s *Server) now() time.Time { return s.time.Now().UTC() }

func (s *Server) scale() float64 { return s.time.Scale() }

// facts requires s.mu.
func (s *Server) facts() fabricapi.Facts {
	has, _ := s.cables.State()
	in := s.cables.Save().Links
	f := fabricapi.Facts{Paths: map[string]fabricapi.Path{}, Feeds: map[string]fabricapi.Feed{}}
	for name, e := range has.Enclosures {
		f.Feeds[name] = fabricapi.Feed{On: e.Powered}
	}
	for i, l := range has.Links {
		is := fabricapi.Link{A: text(l.A), B: text(l.B), Path: text(l.A), Up: l.Up, Loss: l.Loss}
		is.Delay.Duration = l.Delay
		at := l.B
		if l.Moved() {
			is.To, at = text(l.To), l.To
		}
		if !in[i].Up {
			is.Why = append(is.Why, fabricapi.Cause{Cause: "path-out"})
		}
		for _, name := range slices.Compact([]string{l.A.Enclosure, at.Enclosure}) {
			if !has.Enclosures[name].Powered {
				is.Why = append(is.Why, fabricapi.Cause{Enclosure: name, Cause: "no-power"})
			}
		}
		for _, name := range []string{l.A.Enclosure, at.Enclosure} {
			if state := s.devices[name]; is.Up && state != "" && state != deviceReady {
				is.Up, is.Why = false, append(is.Why, fabricapi.Cause{Cause: "no-carrier", Value: state})
			}
		}
		f.Links, f.Paths[is.A] = append(f.Links, is), fabricapi.Path{Out: !in[i].Up}
	}
	return f
}

func (s *Server) status(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	has, _ := s.cables.State()
	mode := "free"
	if s.Driven {
		mode = "driven"
	}
	network := fabricapi.Network{Kind: "fake", Phase: "up", Faults: append([]fabric.Fault{}, s.faults...)}
	out := fabricapi.Status{Site: Network, Run: s.log.Run(), Scale: s.scale(), Mode: mode, Part: s.Part,
		StandIns: map[string][]string{}, State: fabricapi.State{Now: s.now(), Seq: s.log.Last(), Valid: true, Why: []string{},
			Facts: s.facts(), Enclosures: map[string]fabricapi.Enclosure{}, Networks: map[string]fabricapi.Network{}}}
	for name, e := range has.Enclosures {
		box := fabricapi.Enclosure{Powered: e.Powered, Life: e.Run.Life}
		if state, is := s.devices[name]; is {
			box.Device = &fabricapi.Device{State: state}
		}
		out.Enclosures[name] = box
	}
	v := s.validity()
	out.Valid, out.Why = v.Valid, v.Why
	if s.Strange {
		network.Phase, network.Reason = "dreaming", "moonlight"
	}
	out.Networks[Network] = network
	s.come() // which this answer has not yet
	s.mu.Unlock()
	s.answer(w, out, nil)
}

// validity requires s.mu.
func (s *Server) validity() fabricapi.Validity {
	why := []string{}
	if s.silent {
		why = append(why, "no-parent")
	}
	if s.failed > 0 {
		why = append(why, "device-failed")
	}
	if s.Strange {
		why = append(why, "sunspots")
	}
	return fabricapi.Validity{Valid: len(why) == 0, Why: why}
}

type acceptOf struct {
	Run string `json:"run"`
	Seq uint64 `json:"seq"`
}

// accept ends the one word that stays, which is of a device that failed.
func (s *Server) accept(_ context.Context, of acceptOf) (any, error) {
	if of.Run != s.log.Run() {
		return nil, no("other-run")
	}
	if of.Seq >= s.failed {
		s.failed = 0
	}
	return s.validity(), nil
}

func (s *Server) schedule(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	out := fabricapi.Schedule{Now: s.now(), Entries: []fabricapi.Entry{}}
	for _, l := range s.waiting {
		out.Entries = append(out.Entries, l.Entry)
	}
	s.mu.Unlock()
	s.answer(w, out, nil)
}

type addOf struct {
	Act   string            `json:"act"`
	Body  jsontext.Value    `json:"body"`
	After duration.Duration `json:"after"`
}

func (s *Server) add(_ context.Context, of addOf) (any, error) {
	var change func()
	var err error
	switch of.Act {
	case "facts-path":
		change, err = decoded(of.Body, s.pathChange)
	case "facts-feed":
		change, err = decoded(of.Body, s.feedChange)
	case "networks-fault":
		change, err = decoded(of.Body, s.faultChange)
	default:
		err = no("no-act")
	}
	if err != nil {
		return nil, err
	}
	s.given++
	l := &later{change: change,
		Entry: fabricapi.Entry{ID: s.given, Act: of.Act, Body: of.Body, Due: s.now().Add(of.After.Duration)}}
	s.waiting = append(s.waiting, l)
	slices.SortStableFunc(s.waiting, func(a, b *later) int { return a.Due.Compare(b.Due) })
	s.time.AfterFunc(of.After.Duration, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		l.ripe = true
		s.reap()
	})
	return struct {
		ID int `json:"id"`
	}{l.ID}, nil
}

func decoded[In any](b []byte, change func(In) (func(), error)) (func(), error) {
	var in In
	if json.Unmarshal(b, &in) != nil {
		return nil, errBody
	}
	return change(in)
}

// reap does what is due, unless there is a hold. It requires s.mu.
func (s *Server) reap() {
	if s.held != nil && !s.Strange {
		return
	}
	s.waiting = slices.DeleteFunc(s.waiting, func(l *later) bool {
		if l.ripe {
			s.do(l.ID, l.change)
		}
		return l.ripe
	})
}

func (s *Server) clear(_ context.Context, of struct {
	ID int `json:"id"`
}) (any, error) {
	i := slices.IndexFunc(s.waiting, func(l *later) bool { return l.ID == of.ID })
	switch {
	case i >= 0:
		s.waiting = slices.Delete(s.waiting, i, i+1)
		return nil, nil
	case of.ID > 0 && of.ID <= s.given:
		return nil, no("not-pending")
	}
	return nil, no("no-entry")
}

func (s *Server) changes(w http.ResponseWriter, r *http.Request) {
	after, err := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
	wait, err2 := time.ParseDuration(r.URL.Query().Get("wait"))
	if err != nil || err2 != nil || wait < 0 || wait > time.Minute {
		s.answer(w, nil, errBody)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	for {
		s.mu.Lock()
		s.come()
		stirred := s.stirred
		s.mu.Unlock()
		one, stop := context.WithCancel(ctx)
		group, _ := held.New(one)
		group.Go(func() {
			select {
			case <-stirred:
				stop()
			case <-one.Done():
			}
		})
		c := s.log.Follow(one, after, 1000)
		stop()
		group.Wait()
		if len(c.Events) > 0 || !c.Whole || ctx.Err() != nil {
			s.answer(w, c, nil)
			return
		}
	}
}

func (s *Server) setFacts(ctx context.Context, f fabricapi.SetFacts) (any, error) {
	if !s.Driven {
		return nil, no(driven.Free)
	}
	if s.steps.Fits(f.Number) {
		defer s.parent.Call()()
	}
	if err := s.wait(ctx); err != nil {
		return nil, err
	}
	set, err := s.steps.Do(f.Number, f, func() (fabricapi.Set, error) { return s.takeFacts(f) })
	return set, refused(err)
}

// refused gives the error of a rule of package driven as a refusal.
func refused(err error) error {
	if of, is := errors.AsType[driven.WrongNumber](err); is {
		return &refusal{status: http.StatusConflict, Reason: driven.OutOfStep, Expected: of.Expected}
	}
	switch {
	case errors.Is(err, driven.ErrLine):
		return errBody
	case errors.Is(err, driven.ErrHeld):
		return no(driven.Held)
	case errors.Is(err, driven.ErrNotHeld):
		return no(driven.NotHeld)
	}
	return err
}

// takeFacts requires s.mu.
func (s *Server) takeFacts(f fabricapi.SetFacts) (none fabricapi.Set, _ error) {
	var links []fabric.Link
	enclosures := map[string]fabric.Enclosure{}
	for _, l := range f.State.Links {
		is := fabric.Link{A: end(l.A), B: end(l.B), Up: !l.Out, Loss: l.Loss, Delay: l.Delay.Duration}
		if l.To != "" {
			is.To = end(l.To)
		}
		links = append(links, is)
	}
	for name, e := range f.State.Enclosures {
		enclosures[name] = fabric.Enclosure{Powered: e.Powered,
			Run: fabric.Run{Incarnation: e.Incarnation, Life: e.Life, Hardware: e.Hardware}}
	}
	trial, err := s.trial()
	if err == nil {
		err = trial.Set(links, enclosures)
	}
	if err != nil {
		return none, no("other-site")
	}
	s.do(0, func() { s.cables.Set(links, enclosures) }) //nolint:errcheck // the trial took it
	return fabricapi.Set{Number: f.Number, Settled: map[string]bool{Network: !s.Strange}}, nil
}

// trial is another Cables of the same cables, to learn whether something is taken.
func (s *Server) trial() (*fabric.Cables, error) {
	links := s.cables.Save().Links
	for i := range links {
		links[i] = fabric.Link{A: links[i].A, B: links[i].B}
	}
	return fabric.NewCables(links)
}

type pathAct struct {
	Path string `json:"path"`
	Out  bool   `json:"out"`
}

func (s *Server) path(ctx context.Context, a pathAct) (any, error) {
	return act(ctx, s, a, s.pathChange)
}

func (s *Server) pathChange(a pathAct) (func(), error) {
	return s.change(func(c *fabric.Cables) error { return c.Plug(end(a.Path), !a.Out) })
}

type feedAct struct {
	Feed string `json:"feed"`
	On   bool   `json:"on"`
}

func (s *Server) feed(ctx context.Context, a feedAct) (any, error) {
	return act(ctx, s, a, s.feedChange)
}

func (s *Server) feedChange(a feedAct) (func(), error) {
	return s.change(func(c *fabric.Cables) error { return c.Power(a.Feed, a.On) })
}

// act is done once there is no hold.
func act[In any](ctx context.Context, s *Server, in In, of func(In) (func(), error)) (any, error) {
	if _, err := of(in); err != nil {
		return nil, err
	}
	if err := s.wait(ctx); err != nil {
		return nil, err
	}
	change, err := of(in)
	if err == nil {
		s.do(0, change)
	}
	return nil, err
}

// change is one on the cables of a free run.
func (s *Server) change(do func(*fabric.Cables) error) (func(), error) {
	if s.Driven {
		return nil, no(driven.Driven)
	}
	trial, err := s.trial()
	if err == nil {
		err = do(trial)
	}
	if err != nil {
		return nil, no("invalid")
	}
	return func() { do(s.cables) }, nil //nolint:errcheck // the trial took it
}

func (s *Server) setLine(_ context.Context, l fabricapi.Line) (any, error) {
	switch {
	case !s.Driven:
		return nil, no(driven.Free)
	case len(s.Devices) > 0 && l.Scale != 1:
		return nil, no("devices")
	case s.Strange && l.Scale != 1:
		return nil, no("real-time")
	}
	was := s.now()
	if err := s.time.Set(l); err != nil {
		return nil, refused(err)
	}
	s.parent.Hear()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.lined { // what waits has as long left as it had
		s.lined = true
		for _, w := range s.waiting {
			w.Due = w.Due.Add(s.now().Sub(was))
		}
	}
	return fabricapi.Clock{Now: s.now(), Scale: s.scale()}, nil
}

func (s *Server) fault(ctx context.Context, a fabricapi.FaultAct) (any, error) {
	return act(ctx, s, a, s.faultChange)
}

func (s *Server) faultChange(a fabricapi.FaultAct) (func(), error) {
	switch {
	case a.Network != Network:
		return nil, no("invalid")
	case a.Kind != fabric.APIDown || a.Of != "":
		return nil, no("no-fault")
	}
	return func() {
		s.faults = slices.DeleteFunc(slices.Clone(s.faults), func(f fabric.Fault) bool { return f == a.Fault })
		if a.On {
			s.faults = append(s.faults, a.Fault)
		}
	}, nil
}

// calls is for a call that the parent makes, if the run has one. It is not missed until over is called.
func (s *Server) calls() (over func()) {
	if !s.Driven {
		return func() {}
	}
	return s.parent.Call()
}

func (s *Server) hold(context.Context, struct{}) (any, error) {
	defer s.calls()()
	h, err := s.holds.Take(func() (func(), error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.held = make(chan struct{})
		return func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			close(s.held)
			s.held = nil
			s.reap()
			s.stir()
		}, nil
	})
	return h, refused(err)
}

type releaseOf struct {
	ID string `json:"id"`
}

func (s *Server) release(_ context.Context, of releaseOf) (any, error) {
	err := s.holds.Release(of.ID)
	if err == nil {
		s.calls()()
	}
	return nil, refused(err)
}

type kept struct {
	Cables fabric.Saved
	Faults []fabric.Fault
}

type from struct {
	Snapshot []byte `json:"snapshot"`
}

type snapshotOf struct {
	Hold string `json:"hold"`
}

func (s *Server) snapshot(_ context.Context, of snapshotOf) (out any, err error) {
	defer s.calls()()
	if len(s.Devices) > 0 {
		return nil, no("devices")
	}
	take := func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.Strange {
			return no("no-memory")
		}
		b, err := jsonv1.Marshal(kept{s.cables.Save(), s.faults})
		out = fabricapi.Snapshot{Clock: fabricapi.Clock{Now: s.now(), Scale: s.scale()},
			Taken: fabricapi.Taken{At: s.now(), Seq: s.log.Last(), Doubts: []string{}}, Snapshot: b}
		return err
	}
	if of.Hold == "" {
		err = take()
	} else {
		err = s.holds.While(of.Hold, take)
	}
	return out, refused(err)
}

// read refuses what restore would.
func (s *Server) read(b []byte) (k kept, err error) {
	if len(s.Devices) > 0 {
		return k, no("devices")
	}
	if s.Strange {
		return k, no("no-memory")
	}
	if jsonv1.Unmarshal(b, &k) != nil {
		return k, no("not-snapshot")
	}
	trial, err := s.trial()
	if err == nil {
		err = trial.Restore(k.Cables)
	}
	if err != nil {
		return k, no("other-site")
	}
	return k, nil
}

func (s *Server) check(_ context.Context, f from) (any, error) {
	if _, err := s.read(f.Snapshot); err != nil {
		return nil, err
	}
	return s.doubted(), nil
}

func (s *Server) restore(ctx context.Context, f from) (any, error) {
	defer s.calls()()
	if len(s.Devices) == 0 {
		if err := s.wait(ctx); err != nil {
			return nil, err
		}
	}
	k, err := s.read(f.Snapshot)
	if err != nil {
		return nil, err
	}
	s.tell(0, func() {
		if !s.Driven {
			s.cables.Restore(k.Cables) //nolint:errcheck // read has seen it
		}
		s.faults = k.Faults
		s.log.Append(s.event("restored", "", ""))
	})
	return s.doubted(), nil
}

func (s *Server) doubted() fabricapi.Doubted {
	return fabricapi.Doubted{Clock: fabricapi.Clock{Now: s.now(), Scale: s.scale()}, Doubts: []string{}}
}

func text(e fabric.End) string { return e.Enclosure + "/" + e.Port }

func end(of string) fabric.End {
	enclosure, port, _ := strings.Cut(of, "/")
	return fabric.End{Enclosure: enclosure, Port: port}
}
