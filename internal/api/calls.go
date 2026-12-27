// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/sineferro/flightpath/internal/site"
	"github.com/sineferro/flightpath/operator"
)

const (
	groupRun       = "Run"
	groupFacts     = "Acts"
	groupSchedule  = "Schedule"
	groupSnapshots = "Snapshots"
)

var groups = []*huma.Tag{
	{Name: groupRun, Description: "What there is, the time, what happened, and whether that can be trusted."},
	{Name: groupFacts, Description: "What a driver changes: cables, power and faults. " +
		"Each act says what shall be so, and a " +
		"repeat of it changes nothing."},
	{Name: groupSchedule, Description: "The acts that are for later."},
	{Name: groupSnapshots, Description: "All that there is at one instant, in a file."},
}

type (
	// Clock is not of this package alone, as huma sees no member of a type inside another that is.
	Clock struct {
		Now   time.Time `json:"now" doc:"The time, by which every event and act is dated."`
		Scale float64   `json:"scale" doc:"How fast that goes against real time, which is always 1."`
	}
	status struct {
		Site  string  `json:"site" doc:"The names of the networks, with a + between two."`
		Run   string  `json:"run" doc:"Another text each time that the program starts."`
		Scale float64 `json:"scale" doc:"How fast the time goes against real time, which is always 1."`
		site.State
		StandIns map[string][]string `json:"standIns" doc:"What is assumed of each kind of network, in fixed words."`
	}
	happened struct {
		Run     string       `json:"run" doc:"The run of the numbers. Where it is another than before, read all anew."`
		Changes []site.Event `json:"changes" doc:"The events, in the order of their numbers."`
		Seq     uint64       `json:"seq" doc:"The number to go on from, as the next 'after'."`
		Whole   bool         `json:"whole" doc:"Whether none after 'after' was dropped, and it is not past the last."`
	}
	trust struct {
		Valid bool     `json:"valid" doc:"Whether nothing speaks against the run."`
		Why   []string `json:"why" doc:"Why the run is not valid, in fixed words."`
	}
	doubted struct {
		Clock
		Doubts []string `json:"doubts" doc:"Why the run of the snapshot was not valid, as 'why' of the status."`
	}
	taken struct {
		Clock
		site.Taken
	}
	done struct {
		At time.Time `json:"at" doc:"The instant that it was done at."`
	}
	schedule struct {
		Now     time.Time    `json:"now" doc:"The time."`
		Entries []site.Entry `json:"entries" doc:"The acts that are under way or wait, the next one first."`
	}
)

// What the path and the query have.
type (
	ofChanges struct {
		After uint64            `query:"after" doc:"The number of the last event that was read. Without it, 0."`
		Max   int               `query:"max" default:"1000" doc:"How many to give at most." minimum:"1" maximum:"10000"`
		Wait  operator.Duration `query:"wait" doc:"How long to wait for one if there is none: '1m' at most."`
	}
)

// The bodies.
type (
	networkBody struct {
		Network string `json:"network" doc:"The network, by its name."`
	}
	acceptBody struct {
		Run string `json:"run" doc:"The 'run' of that status."`
		Seq uint64 `json:"seq" doc:"The 'seq' of that status."`
	}
	fileBody struct {
		File string `json:"file" doc:"The whole path of the file, on the computer that flightpath runs on." pattern:"^/"`
	}
)

func oneChange(s *huma.Schema) { operator.OneOf(s, "to", "loss", "delay") }

const anAct = "\n\nIt is done at once, and answered then. It is carried through although the client goes away. `schedule/add` " +
	"has it done at an instant."

var refusesAct = refusals("bad-body", "invalid", "no-answer", "stopping")

// calls is every call of the API. One is added here, and make reference writes it to docs/reference.
func (s *server) calls() []operator.Call {
	return []operator.Call{
		{
			Method: "GET", Path: "/v0/openapi.json", ID: "openapi", Group: groupRun, Summary: "This document",
			Text: "Gives the OpenAPI document of the API as this program has it.",
			Do:   operator.Reference(),
		},
		{
			Method: "GET", Path: "/v0/status", ID: "status", Group: groupRun, Summary: "All as it is",
			Text: "Gives the run, the time, the number of the newest event, the cables and the power, the networks, " +
				"what is assumed, and whether the run is valid. All of it is of one instant, so the events " +
				"after `seq` are what changed since.",
			Do: operator.Gives(func(_ context.Context, _ *struct{}) (status, error) {
				return status{Site: s.Name, Run: s.run, Scale: 1, State: s.Site.State(), StandIns: s.StandIns}, nil
			}),
		},
		{
			Method: "GET", Path: "/v0/clock", ID: "clock", Group: groupRun, Summary: "The time",
			Text: "Gives the time. It goes as fast as that of the computer, and cannot be changed, as OpenSM and the " +
				"programs at the ports go by the same.",
			Do: operator.Gives(func(_ context.Context, _ *struct{}) (Clock, error) { return s.clock(), nil }),
		},
		{
			Method: "GET", Path: "/v0/changes", ID: "changes", Group: groupRun, Summary: "What changed since",
			Text: "Gives the events after a number, oldest first. They are numbered from 1 in each run, and at least the " +
				"newest 10000 are kept. Where `whole` is false, read the status again.",
			Refuses: refusals("bad-body"), Do: operator.Gives(s.changes),
		},
		{
			Method: "POST", Path: "/v0/accept", ID: "accept", Group: groupRun, Summary: "Take the run as it is",
			Text: "Ends the words of `why` that stay until a driver has seen them, `" + strings.Join(site.Lasting, "`, `") +
				"`, as far as they were in the status with that number, and gives whether the run is valid now. The others " +
				"end by themselves.",
			Example: `{"run": "RUN", "seq": 42}`, Refuses: refusals("bad-body", "other-run"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[acceptBody]) (trust, error) {
				b := in.Body
				if b.Run != s.run {
					return trust{}, refused("other-run")
				}
				why := s.Site.Accept(b.Seq)
				return trust{len(why) == 0, why}, nil
			}),
		},
		{
			Method: "POST", Path: "/v0/networks/start", ID: "networks-start", Group: groupRun,
			Summary: "Start a network that failed",
			Text: "Starts a network that failed, and answers once it is up. It does nothing to one that is up. What the " +
				"network owns is as it was, and faults are gone.",
			Example: `{"network": "compute"}`,
			Refuses: refusals("bad-body", "invalid", "not-ended", "not-started", "stopping"),
			Do: operator.Does(func(_ context.Context, in *operator.Body[networkBody]) error {
				return s.Site.Start(in.Body.Network)
			}),
		},
		{
			Method: "POST", Path: "/v0/networks/period", ID: "networks-period", Group: groupRun,
			Summary: "What cables with a limit did",
			Text: "Ends the period since the last call, or since the network is up, and begins the next. So call it when what " +
				"you want to compare begins, and again when it ends: the second answer is of the time between. It has what " +
				"each cable carried of the cards' data and whether the limits were kept. [The guide](" + pages +
				"guides/infiniband.md#compare-two-runs) says how to compare two runs. `no-limit` is a network whose cables " +
				"have none. There is one period for all who ask.",
			Example: `{"network": "compute"}`,
			Refuses: refusals("bad-body", "invalid", "network-down", "no-limit", "stopping"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[networkBody]) (site.Period, error) {
				return s.Site.Period(in.Body.Network)
			}),
		},
		{
			Method: "POST", Path: "/v0/facts/path", ID: "facts-path", Group: groupFacts, Summary: "Pull a cable, or put it back",
			Text: "Pulls the cable of a path, or puts it back in. Every cable is a path of its own, by the name of its " +
				"link." + anAct,
			Example: `{"path": "host-1/eth0", "out": true}`, Refuses: refusesAct,
			Do: act(s, func(b *site.PathAct) site.Act { return factAct(site.FactAct{Path: b}) }),
		},
		{
			Method: "POST", Path: "/v0/facts/link", ID: "facts-link", Group: groupFacts, Summary: "Move, slow or spoil a cable",
			Text: "Changes one thing about the cable of a link: the port that its plug is in, what it loses, or how long a " +
				"frame takes. The body has exactly one of `to`, `loss` and `delay`; a loss of 0 and a delay of `0s` end it, " +
				"and the plug goes back by its own port in `to`. A link of InfiniBand or NVLink is down while the plug is in " +
				"another port. Loss and delay are for Ethernet, and for the data of InfiniBand cards." + anAct,
			Example: `{"link": "host-1/eth0", "loss": 0.01}`, Refuses: append(refusals("conflict"), refusesAct...),
			Do: act(s, func(b *site.LinkAct) site.Act { return factAct(site.FactAct{Link: b}) }),
		},
		{
			Method: "POST", Path: "/v0/facts/feed", ID: "facts-feed", Group: groupFacts, Summary: "Switch the power of an " +
				"enclosure",
			Text:    "Switches the power of a host or a switch. Each has a feed of its own, by its name." + anAct,
			Example: `{"feed": "leaf-1", "on": false}`, Refuses: refusesAct,
			Do: act(s, func(b *site.FeedAct) site.Act { return factAct(site.FactAct{Feed: b}) }),
		},
		{
			Method: "POST", Path: "/v0/networks/fault", ID: "networks-fault", Group: groupFacts,
			Summary: "Have something in a network fail, or mend it",
			Text: "Makes a fault in a network, or mends it. [The kinds](" + pages + "guides/embed.md#faults), and which " +
				"network has which, are the same as for a program that has the networks inside. A fault ends with the power " +
				"of what it is in, and where the network starts again." + anAct,
			Example: `{"network": "compute", "kind": "manager-crash", "on": true}`,
			Refuses: append(refusals("network-down", "no-fault", "no-manager", "no-partition", "no-switch", "no-api"),
				refusesAct...),
			Do: act(s, func(b *site.FaultAct) site.Act { return site.Act{Fault: b} }),
		},
		{
			Method: "GET", Path: "/v0/schedule", ID: "schedule", Group: groupSchedule, Summary: "What is under way or waits",
			Text: "Gives the acts that are under way or wait, in the order in which they are done, and the time. An act is " +
				"there until it is over or taken back. Once it is gone the changes have what came of it, by its number as " +
				"`actId`, and one without any changed nothing. So look for it here first, and in the changes after that.",
			Do: operator.Gives(func(context.Context, *struct{}) (schedule, error) {
				now, all := s.Site.Schedule()
				return schedule{now, all}, nil
			}),
		},
		{
			Method: "POST", Path: "/v0/schedule/add", ID: "schedule-add", Group: groupSchedule,
			Summary: "Have an act done at an instant",
			Text: "Has an act be done `at` an instant or `after` a time, and gives its number at once. `act` is the name of " +
				"the act, which is its path with dashes, and `body` is what that takes. What can be told to be wrong before " +
				"the instant is refused here. The events with the number as `actId` tell what came of it, and `refused` is one " +
				"of them. None, once the act is gone from the schedule, is an act that changed nothing.",
			Example: `{"act": "facts-feed", "body": {"feed": "leaf-1", "on": false}, "after": "10s"}`,
			Refuses: refusals("bad-body", "past", "no-act", "invalid"),
			Do:      operator.Schedules(s.Site.Now),
		},
		{
			Method: "POST", Path: "/v0/schedule/clear", ID: "schedule-clear", Group: groupSchedule, Summary: "Take acts back",
			Text:    "Takes back an act that waits, by its `id`, or `all` of them. One that is under way stays.",
			Example: `{"id": 1}`,
			Refuses: refusals("bad-body", "no-entry", "not-pending"),
			Do:      operator.Clears(s.Site.Cancel, s.Site.Clear),
		},
		{
			Method: "POST", Path: "/v0/snapshot", ID: "snapshot", Group: groupSnapshots, Summary: "Write a snapshot",
			Text: "Writes all that there is to a file that is not there yet: cables, power, what each network owns, faults, " +
				"and acts that wait. An act or a change of partitions meanwhile waits, and one that is under way is done first.",
			Example: `{"file": "/home/me/all-up"}`,
			Refuses: refusals("bad-body", "no-file", "exists", "not-written", "stopping"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fileBody]) (taken, error) {
				of, err := onFile(in.Body, s.Site.Snapshot)
				return taken{s.clock(), of}, err
			}),
		},
		{
			Method: "POST", Path: "/v0/restore", ID: "restore", Group: groupSnapshots, Summary: "Become a snapshot",
			Text: "Makes all as it was in a snapshot, of this run or another of the same files, and answers once it is. The " +
				"time goes on from where it is, and an act that waited has the time that it had left. But for " +
				"`half-restored`, a refusal has changed nothing.",
			Example: `{"file": "/home/me/all-up"}`,
			Refuses: refusals("bad-body", "not-snapshot", "other-version", "no-file", "other-site", "network-down",
				"half-restored", "stopping"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fileBody]) (doubted, error) {
				doubts, err := onFile(in.Body, s.Site.Restore)
				return doubted{s.clock(), doubts}, err
			}),
		},
	}
}

func (s *server) clock() Clock { return Clock{s.Site.Now(), 1} }

func factAct(a site.FactAct) site.Act { return site.Act{FactAct: a} }

// act is a call that does what of makes of its body.
func act[B any](s *server, of func(*B) site.Act) operator.Doer {
	return operator.Act(func(_ context.Context, in *operator.Body[B]) (done, error) {
		_, at, err := s.Site.Do(time.Time{}, of(&in.Body))
		return done{at}, err
	}, func(_ context.Context, at time.Time, in *operator.Body[B]) (operator.Due, error) {
		id, at, err := s.Site.Do(at, of(&in.Body))
		return operator.Due{ID: id, Due: at}, err
	})
}

func onFile[T any](body fileBody, do func(string) (T, error)) (of T, err error) {
	if !filepath.IsAbs(body.File) {
		return of, refused("bad-body")
	}
	return do(body.File)
}

func (s *server) changes(r context.Context, in *ofChanges) (happened, error) {
	if in.Wait.Duration < 0 || in.Wait.Duration > time.Minute {
		return happened{}, refused("bad-body")
	}
	all, seq, whole := s.Site.After(in.After, in.Max)
	if len(all) == 0 && whole && in.Wait.Duration > 0 {
		ctx, cancel := context.WithTimeout(r, in.Wait.Duration)
		defer cancel()
		s.Site.Await(ctx, in.After)
		all, seq, whole = s.Site.After(in.After, in.Max)
	}
	return happened{s.run, append([]site.Event{}, all...), seq, whole}, nil
}
