// SPDX-License-Identifier: Apache-2.0

package site

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/sineferro/libhootl/api/eventlog"
	"github.com/sineferro/libhootl/clock"
	"github.com/sineferro/libhootl/clock/duration"

	"github.com/sineferro/flightpath/network"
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
	Delay duration.Duration `json:"delay,omitzero" doc:"Of a link: how long a frame takes, each way."`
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
	Whys    = append([]string{WhyDown, WhyNoParent, WhyTrouble, WhyUnkept}, Lasting...)
)

// The words that hold for as long as it is so.
const (
	WhyDown    = "network-down"
	WhyTrouble = NetworkTrouble
	WhyUnkept  = "not-kept" // the next run would go on from an older state
	// WhyNoParent is a driven site that heard nothing of its parent for the time that it was started with.
	WhyNoParent = "no-parent"
)

// kept is how many events there are at most.
const kept = 10000

// tell requires s.mu.
func (s *Site) tell(all ...Event) {
	for i := range all {
		all[i].At, all[i].ActID = s.now(), s.doing
	}
	seq := s.log.Append(all...) - uint64(len(all))
	for _, e := range all {
		if seq++; slices.Contains(Lasting, e.Kind) {
			s.doubts.Raise(seq, e.Kind)
		}
	}
}

// look requires s.mu, and tells what is another than at the last look.
func (s *Site) look() {
	now := s.see()
	was := s.seen
	s.seen = now
	s.tell(now.since(was)...)
}

// Run is another text each time that the program starts.
func (s *Site) Run() string { return s.log.Run() }

// After is the events after a number, at most so many of them.
func (s *Site) After(seq uint64, most int) eventlog.Changes[Event] {
	s.catchUp()
	return s.log.After(seq, most)
}

// Changes answers a client of the API.
func (s *Site) Changes(ctx context.Context, q eventlog.Query) (eventlog.Changes[Event], error) {
	s.catchUp()
	return s.log.Answer(ctx, clock.Real(), q)
}

func (s *Site) catchUp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
}

// State is all as it is now.
func (s *Site) State() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.look()
	now := State{Now: s.now(), Seq: s.log.Last(), Facts: s.seen.facts, Enclosures: s.seen.boxes, Networks: s.seen.networks,
		Why: s.why(), WhyBefore: s.doubts.Ended()}
	now.Valid = len(now.Why) == 0
	return now
}

// why requires s.mu.
func (s *Site) why() []string {
	words := map[string]bool{}
	for _, word := range s.doubts.Now() {
		words[word] = true
	}
	if s.unkept {
		words[WhyUnkept] = true
	}
	if s.Parent != nil && s.Parent.silent() {
		words[WhyNoParent] = true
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
	if ended := s.doubts.EndAll(seq); len(ended) > 0 {
		s.tell(Event{Kind: Accepted, Value: strings.Join(ended, " ")})
	}
	return s.why()
}
