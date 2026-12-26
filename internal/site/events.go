// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/flightpath/network"
	"github.com/sineferro/flightpath/operator"
)

// Event is one thing that happened.
type Event struct {
	Seq   uint64            `json:"seq" doc:"Its number in the run."`
	At    time.Time         `json:"at" doc:"When it happened."`
	Kind  string            `json:"kind" doc:"What happened."`
	Key   string            `json:"key,omitempty" doc:"What it happened to, as 'path/host-1/eth0', or as the kind says."`
	Value string            `json:"value,omitempty" doc:"What that has become, or as the kind says."`
	To    string            `json:"to,omitzero" doc:"Of a link: the port that its plug is in, where that is not 'b'."`
	Loss  float64           `json:"loss,omitzero" doc:"Of a link: the part of the frames that is lost, each way."`
	Delay operator.Duration `json:"delay,omitzero" doc:"Of a link: how long a frame takes, each way."`
	Error string            `json:"error,omitempty" doc:"What went wrong, for people. It is no fixed text."`
	ActID int               `json:"actId,omitzero" doc:"The number of the act that made it, where that had to wait."`
}

// The kinds of an Event.
const (
	Fact         = "fact"
	Refused      = "refused"
	Restored     = "restored"
	HalfRestored = "half-restored"
	Accepted     = "accepted"

	Resumed  = "resumed"
	CutShort = "cut-short"
	Dropped  = "dropped"
	NewRun   = "new-run"

	Phase          = "network"
	NetworkFailed  = "network-failed"
	NetworkTrouble = "network-trouble"
	NetworkFault   = "network-fault"
	NetworkRefused = "network-refused"
)

// Kinds is what each says to a reader of the operator API.
var Kinds = map[string]string{
	Fact: "A cable or the power changed. The key is `path/LINK` with `in` or `out`, `link/LINK` with `up` or `down`, or " +
		"`feed/ENCLOSURE` with `on` or `off`.",
	Refused: "An act on a cable or the power that had waited was refused. The key is as that of `fact`, and the value why. " +
		"With `no-answer` it was done, and a network did not say in time that it has it.",
	Restored:     "All became a snapshot. The value is the doubts of that, with a space between two.",
	HalfRestored: "A restore did not make all that the snapshot has.",
	Accepted:     "A driver took the run as it is. The value is the doubts that this ended.",

	Resumed:  "The networks go on from what an earlier run kept. The value is as that of `restored`.",
	CutShort: "That earlier run was killed, so an act that it was at may be done or not.",
	Dropped: "An act that waited in that earlier run will not be done. The value has it as JSON, as the " +
		"schedule had it.",
	NewRun: "A network, whose name is the key, was started anew with the program, so the faults that were made in it are gone, " +
		"and so is what its switches had learned.",

	Phase: "A network is in another phase, which is the value. The key is its name.",
	NetworkFailed: "A network failed, or for another reason than before. The key is its name, the value why, in the words of " +
		"`reason` in the status, and `error` has it for people.",
	NetworkTrouble: "Something went wrong by itself in a network that is up, and is tried again: `on`, or `off` once it is " +
		"over. The key is its name, and `error` has it for people.",
	NetworkFault: "A fault of a network is there, which is `on`, or gone, which is `off`. The key is the network's name and " +
		"the kind of the fault, and what it is of, as `lan/switch-stop/leaf-1`.",
	NetworkRefused: "A later act on a network was refused. The key is as that of `network-fault`, and the value why. With " +
		"`no-answer` the network did not say in time that it has it, and it may have been done.",
}

// Lasting is the words of why a run is not valid that stay until a driver accepts them or a restore replaces them. Each is
// that of an event. Whys is every word.
var (
	Lasting = []string{CutShort, Dropped, HalfRestored, NetworkFailed, NewRun}
	Whys    = append([]string{WhyDown, WhyTrouble, WhyUnkept}, Lasting...)
)

// The words that hold for as long as it is so.
const (
	WhyDown    = "network-down"
	WhyTrouble = NetworkTrouble
	WhyUnkept  = "not-kept" // the next run would go on from an older state
)

// kept is how many events there are at least, once there were as many.
const kept = 10000

// tell requires s.mu, and numbers events.
func (s *Site) tell(all ...Event) {
	for _, e := range all {
		s.last++
		e.Seq, e.At, e.ActID = s.last, s.now(), s.doing
		if slices.Contains(Lasting, e.Kind) {
			s.doubts[e.Kind] = s.last
		}
		s.events = append(s.events, e)
	}
	if len(s.events) > 2*kept {
		s.events = slices.Clone(s.events[len(s.events)-kept:])
	}
	if len(all) > 0 {
		close(s.told)
		s.told = make(chan struct{})
	}
}

// look requires s.mu, and tells what is another than at the last look.
func (s *Site) look() {
	now := s.see()
	was := s.seen
	s.seen = now
	s.tell(now.since(was)...)
}

// After is the events after a number, at most so many of them, and the number to read on from. It is not whole where some after
// that number are not kept, or where the number is past the last.
func (s *Site) After(seq uint64, most int) (all []Event, next uint64, whole bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	dropped := s.last - uint64(len(s.events))
	from := min(max(seq, dropped), s.last)
	all = s.events[from-dropped:]
	all = slices.Clone(all[:min(len(all), most)])
	return all, from + uint64(len(all)), seq >= dropped && seq <= s.last
}

// Await is until there is an event after a number, or until ctx ends.
func (s *Site) Await(ctx context.Context, seq uint64) {
	for {
		s.mu.Lock()
		last, told := s.last, s.told
		s.mu.Unlock()
		if last > seq {
			return
		}
		select {
		case <-told:
		case <-ctx.Done():
			return
		}
	}
}

// State is all as it is now.
func (s *Site) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	now := State{Now: s.now(), Seq: s.last, Facts: s.seen.facts, Enclosures: s.seen.boxes, Networks: s.seen.networks,
		Why: s.why(), WhyBefore: slices.Sorted(maps.Keys(s.before))}
	now.Valid = len(now.Why) == 0
	return now
}

// why requires s.mu.
func (s *Site) why() []string {
	words := map[string]bool{}
	for word := range s.doubts {
		words[word] = true
	}
	if s.unkept {
		words[WhyUnkept] = true
	}
	for _, n := range s.seen.networks {
		if n.Phase != network.Up {
			words[WhyDown] = true
		}
		if n.Trouble != "" {
			words[WhyTrouble] = true
		}
	}
	return append([]string{}, slices.Sorted(maps.Keys(words))...)
}

// Accept takes the run as it was in a State with that number, and gives why it is not valid now. What went wrong since stays.
func (s *Site) Accept(seq uint64) (why []string) {
	defer s.store(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	var ended []string
	for _, word := range slices.Sorted(maps.Keys(s.doubts)) {
		if s.doubts[word] <= seq {
			delete(s.doubts, word)
			s.before[word] = true
			ended = append(ended, word)
		}
	}
	if ended != nil {
		s.tell(Event{Kind: Accepted, Value: strings.Join(ended, " ")})
	}
	return s.why()
}
