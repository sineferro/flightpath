// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/sineferro/libhootl/api/gqlguard"
	"github.com/sineferro/libhootl/api/operator"

	"github.com/sineferro/flightpath/fabricapi"
	"github.com/sineferro/flightpath/internal/site"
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
	trust struct {
		Valid bool     `json:"valid" doc:"Whether nothing speaks against the run."`
		Why   []string `json:"why" doc:"Why the run is not valid, in fixed words."`
	}
	done struct {
		At time.Time `json:"at" doc:"The instant that it was done at."`
	}
	schedule struct {
		Now     time.Time    `json:"now" doc:"The time."`
		Entries []site.Entry `json:"entries" doc:"The acts that are under way or wait, the next one first."`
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
		File string `json:"file,omitempty" doc:"The whole path of the file, on flightpath's computer." pattern:"^/"`
	}
	fromBody struct {
		File     string `json:"file,omitempty" doc:"The whole path of the file, on flightpath's computer." pattern:"^/"`
		Snapshot []byte `json:"snapshot,omitempty" doc:"The snapshot as the answer of 'snapshot' had it."`
	}
)

// factsBody is room for the largest number of cables that a state may have.
const factsBody = 32 << 20

// snapshotBody is the most of a snapshot that goes with a call. A larger one goes by a file.
const snapshotBody = 64 << 20

func fileOrSnapshot(s *huma.Schema) { operator.OneOf(s, "file", "snapshot") }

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
			Do: operator.Gives(func(_ context.Context, _ *struct{}) (fabricapi.Status, error) {
				mode := "free"
				if s.Site.Parent != nil {
					mode = "driven"
				}
				return fabricapi.Status{Site: s.Name, Run: s.Site.Run(), Scale: s.Site.Scale(), Mode: mode, State: s.Site.State(),
					StandIns: s.StandIns}, nil
			}),
		},
		{
			Method: "POST", Path: graphqlPath, ID: "graphql", Group: groupRun, Summary: "Ask what hangs on what",
			Text: "Answers a question in [GraphQL](" + pages + "guides/alone.md#ask-what-hangs-on-what) about the networks: " +
				"their switches, hosts, ports, cables and faults. [The schema](" + pages + "reference/schema.graphql) has what " +
				"can be asked. Nothing can be changed.\n\n" +
				"All of an answer is of one moment, whose number is in `extensions`. There is an answer to the whole question " +
				"or a refusal, which has `errors` as GraphQL has them beside its `reason`. Both are of the type " +
				"`application/graphql-response+json` for a client that accepts that and does not prefer `application/json`.",
			Example: `{"query": "{switches {name ports {peer {name}}}}"}`,
			Refuses: refusals("bad-body", "bad-question", "too-deep", "too-much", "stopping"),
			Refused: inGraphQL, Do: operator.Gives(s.ask),
		},
		{
			Method: "GET", Path: "/v0/clock", ID: "clock", Group: groupRun, Summary: "The time",
			Text: "Gives the time. In a free run it goes as fast as that of the computer, and cannot be changed. A parent " +
				"sets it by `clock/line`.",
			Do: operator.Gives(func(_ context.Context, _ *struct{}) (fabricapi.Clock, error) { return s.clock(), nil }),
		},
		{
			Method: "POST", Path: "/v0/clock/line", ID: "clock-line", Group: groupRun, Summary: "Set the time, as a parent",
			Text: "Has the time of a driven run be `site` + `scale` x (now - `epoch`). A `number` that is not above the " +
				"last is `out-of-step`. By this time go the events, the schedule, what Ethernet does by time, and the " +
				"pause before a restart. OpenSM, ibsim, cards, limits of cables and programs at the ports go by the real " +
				"time.",
			Example: `{"number": 1, "epoch": "2026-01-01T00:00:00Z", "site": "2026-01-01T00:00:00Z", "scale": 2}`,
			Refuses: refusals("bad-body", "free", "out-of-step"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fabricapi.Line]) (fabricapi.Clock, error) {
				if err := s.Site.SetLine(in.Body); err != nil {
					return fabricapi.Clock{}, err
				}
				return s.clock(), nil
			}),
		},
		{
			Method: "GET", Path: "/v0/changes", ID: "changes", Group: groupRun, Summary: "What changed since",
			Text: "Gives the events after a number, oldest first. They are numbered from 1 in each run, and at least the " +
				"newest 10000 are kept. Where `whole` is false, read the status again.",
			Refuses: refusals("bad-body"),
			Do:      operator.Changes(s.Site.Changes),
		},
		{
			Method: "POST", Path: "/v0/accept", ID: "accept", Group: groupRun, Summary: "Take the run as it is",
			Text: "Ends the words of `why` that stay until a driver has seen them, `" + strings.Join(site.Lasting, "`, `") +
				"`, as far as they were in the status with that number, and gives whether the run is valid now. The others " +
				"end by themselves.",
			Example: `{"run": "RUN", "seq": 42}`, Refuses: refusals("bad-body", "other-run"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[acceptBody]) (trust, error) {
				b := in.Body
				if b.Run != s.Site.Run() {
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
			Method: "POST", Path: "/v0/facts/set", ID: "facts-set", Group: groupFacts, Summary: "Set all facts, as a parent",
			Text: "Takes all cables, power and lives at once, of a run that was started with `--driven`. The first has the " +
				"`number` 1, and each next one more. The last number with the same body has the same answer, and nothing is " +
				"done, which is also how a parent says that it is still there. Any other number is `out-of-step`, and " +
				"`expected` has the next: send the whole state anew. It is answered once each network that is up has the " +
				"facts, or has had 10 s.",
			Example: `{"number": 1, "state": {"links": [{"a": "host-1/eth0", "b": "leaf-1/swp1", "up": true}], ` +
				`"enclosures": {"host-1": {"powered": true}, "leaf-1": {"powered": true}}}}`,
			Size:    factsBody,
			Refuses: refusals("bad-body", "invalid", "conflict", "other-site", "free", "out-of-step", "stopping"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fabricapi.SetFacts]) (fabricapi.Set, error) {
				return s.Site.SetFacts(in.Body)
			}),
		},
		{
			Method: "POST", Path: "/v0/facts/path", ID: "facts-path", Group: groupFacts, Summary: "Pull a cable, or put it back",
			Text: "Pulls the cable of a path, or puts it back in. Every cable is a path of its own, by the name of its " +
				"link." + anAct,
			Example: `{"path": "host-1/eth0", "out": true}`, Refuses: append(refusals("driven"), refusesAct...),
			Do: act(s, func(b *site.PathAct) site.Act { return factAct(site.FactAct{Path: b}) }),
		},
		{
			Method: "POST", Path: "/v0/facts/link", ID: "facts-link", Group: groupFacts, Summary: "Move, slow or spoil a cable",
			Text: "Changes one thing about the cable of a link: the port that its plug is in, what it loses, or how long a " +
				"frame takes. The body has exactly one of `to`, `loss` and `delay`; a loss of 0 and a delay of `0s` end it, " +
				"and the plug goes back by its own port in `to`. A link of InfiniBand or NVLink is down while the plug is in " +
				"another port. Loss and delay are for Ethernet, and for the data of InfiniBand cards." + anAct,
			Example: `{"link": "host-1/eth0", "loss": 0.01}`, Refuses: append(refusals("conflict", "driven"), refusesAct...),
			Do: act(s, func(b *site.LinkAct) site.Act { return factAct(site.FactAct{Link: b}) }),
		},
		{
			Method: "POST", Path: "/v0/facts/feed", ID: "facts-feed", Group: groupFacts, Summary: "Switch the power of an " +
				"enclosure",
			Text:    "Switches the power of a host or a switch. Each has a feed of its own, by its name." + anAct,
			Example: `{"feed": "leaf-1", "on": false}`, Refuses: append(refusals("driven"), refusesAct...),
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
			Refuses: refusals("bad-body", "past", "no-act", "invalid", "driven"),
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
			Method: "POST", Path: "/v0/networks/hold", ID: "networks-hold", Group: groupSnapshots,
			Summary: "Have nothing move",
			Text: "Has no act, no facts and no change of partitions begin until `networks/release`, or for 30 s, so that " +
				"the snapshots of several programs are of one instant. They wait meanwhile, and so does a restore. A " +
				"snapshot does not. A hold of a run that is held does nothing, and gives no more time.",
			Refuses: refusals("no-answer", "stopping"),
			Do:      operator.Does(func(context.Context, *struct{}) error { return s.Site.Hold() }),
		},
		{
			Method: "POST", Path: "/v0/networks/release", ID: "networks-release", Group: groupSnapshots,
			Summary: "End a hold",
			Text:    "Has what waits go on. It does nothing where there is no hold.",
			Do:      operator.Does(func(context.Context, *struct{}) error { s.Site.Release(); return nil }),
		},
		{
			Method: "POST", Path: "/v0/snapshot", ID: "snapshot", Group: groupSnapshots, Summary: "Take a snapshot",
			Text: "Takes all that there is: cables, power, what each network owns, faults, and acts that wait. With `file` " +
				"it is written to a file that is not there yet, and without it is in the answer. An act or a change of " +
				"partitions meanwhile waits, and one that is under way is done first.",
			Example: `{"file": "/home/me/all-up"}`,
			Refuses: refusals("bad-body", "no-file", "exists", "not-written", "stopping"),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fileBody]) (fabricapi.Snapshot, error) {
				if in.Body.File == "" {
					b, of, err := s.Site.SnapshotBytes()
					return fabricapi.Snapshot{Clock: s.clock(), Taken: of, Snapshot: b}, err
				}
				of, err := onFile(in.Body.File, s.Site.Snapshot)
				return fabricapi.Snapshot{Clock: s.clock(), Taken: of}, err
			}),
		},
		{
			Method: "POST", Path: "/v0/restore", ID: "restore", Group: groupSnapshots, Summary: "Become a snapshot",
			Text: "Makes all as it was in a snapshot, of this run or another of the same files, and answers once it is. The " +
				"time goes on from where it is, and an act that waited has the time that it had left. A driven run keeps " +
				"the cables and the power as its parent set them. But for `half-restored`, a refusal has changed nothing.",
			Example: `{"file": "/home/me/all-up"}`,
			Size:    snapshotBody,
			Refuses: refusals(append(restoreRefuses, "half-restored")...),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fromBody]) (fabricapi.Doubted, error) {
				doubts, err := s.from(in.Body, s.Site.Restore)
				return fabricapi.Doubted{Clock: s.clock(), Doubts: doubts}, err
			}),
		},
		{
			Method: "POST", Path: "/v0/restore/check", ID: "restore-check", Group: groupSnapshots,
			Summary: "Whether a snapshot would be taken",
			Text: "Gives the refusal that `restore` would give now, and changes nothing. A restore that passes it can " +
				"still end `half-restored`.",
			Example: `{"file": "/home/me/all-up"}`,
			Size:    snapshotBody,
			Refuses: refusals(restoreRefuses...),
			Do: operator.Gives(func(_ context.Context, in *operator.Body[fromBody]) (fabricapi.Doubted, error) {
				doubts, err := s.from(in.Body, s.Site.CheckRestore)
				return fabricapi.Doubted{Clock: s.clock(), Doubts: doubts}, err
			}),
		},
	}
}

var restoreRefuses = []string{"bad-body", "not-snapshot", "other-version", "no-file", "other-site", "network-down",
	"not-written", "driven", "stopping"}

// from has do with the snapshot of a body.
func (s *server) from(body fromBody, do func(file string) ([]string, error)) ([]string, error) {
	if body.File == "" {
		return s.Site.WithBytes(body.Snapshot, do)
	}
	return onFile(body.File, do)
}

func (s *server) clock() fabricapi.Clock {
	return fabricapi.Clock{Now: s.Site.Now(), Scale: s.Site.Scale()}
}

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

func onFile[T any](file string, do func(string) (T, error)) (of T, err error) {
	if !filepath.IsAbs(file) {
		return of, refused("bad-body")
	}
	return do(file)
}

// questionBody has the members that clients of GraphQL send.
type questionBody struct {
	Query         string         `json:"query" doc:"The question, in the language of GraphQL."`
	OperationName string         `json:"operationName,omitempty" doc:"The operation to answer, where the question has several."`
	Variables     map[string]any `json:"variables,omitempty" doc:"The values of the variables of the question, by name."`
	Extensions    map[string]any `json:"extensions,omitempty" doc:"What a client says beside that. Nothing is done with it."`
}

// answered has no members but those that GraphQL has for an answer.
type answered struct {
	Data       jsontext.Value `json:"data" doc:"The answer, in the form of the question."`
	Extensions moment         `json:"extensions" doc:"What all of the answer is of."`
}

func (answered) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	s.Properties["data"].Type = huma.TypeObject
	return s
}

type moment struct {
	Run string    `json:"run" doc:"The run that 'seq' is of."`
	Seq uint64    `json:"seq" doc:"The number of the newest event in the answer, as an 'after' for the changes."`
	Now time.Time `json:"now" doc:"The time, by which every event and act is dated."`
}

func (s *server) ask(client context.Context, in *operator.Body[questionBody]) (answered, error) {
	data, seq, now, err := s.graph.Ask(client, in.Body.Query, in.Body.OperationName, in.Body.Variables)
	mistakes, are := errors.AsType[gqlguard.Mistakes](err)
	switch {
	case err != nil && client.Err() != nil: // by the end of the site too
		return answered{}, refused("stopping")
	case are:
		return answered{}, refusal{Refusal: refused("bad-question"), Errors: mistakes}
	case errors.Is(err, gqlguard.ErrDeep):
		return answered{}, refused("too-deep")
	case errors.Is(err, gqlguard.ErrMuch):
		return answered{}, refused("too-much")
	}
	return answered{jsontext.Value(data), moment{s.Site.Run(), seq, now}}, err
}
