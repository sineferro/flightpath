# What a driver can rely on

`flightpath serve` and the commands of one network hold the truth about cables, power and networks, and let somebody drive them: a
test, a person or another program. That is the driver. It calls the [operator API](operator-api.json) under `/v0/`, with the
token. A *run* is one start of the program, until it ends. tyto's words are the grammar: what flightpath and tyto both have goes
by the same call, with the same members and the same fixed words.

This page is what stays true whatever flightpath does inside. [The guide](../guides/alone.md) has examples.

## What is true now

`status` is the whole state at one instant: `now`, the cables and the power in `facts`, the `enclosures`, and the `networks` with
their phases and faults. `seq` is the number of the last event that is in it. The state and the number are
of one moment, so reading on from that number misses nothing.

There is one clock, `clock`, which goes as fast as the real one and never goes back within a run. Every instant in the API is of
it.

What a network shows by its own protocol may be later than the status. OpenSM needs a moment for its routes, for example.

## What changed since

`changes?after=N` has the events after a number, in order, and `seq`, the number to go on from. With `wait` the call is answered
once there is one. If events after that number are no longer kept, or the number is past the last, the answer has `whole: false`:
read the status again. No change is left out in silence.

- What changes nothing is no event, as a cable that is pulled twice.
- A restore is no gap. What it changed is told by events that go on in number.
- A new run counts anew. The status and the changes have `run`, so compare that first: a number means nothing in another run.
- `failures` of a network goes up without an event if it fails again for the same reason.

## Do this at an instant

An act is `POST` to a noun and a verb, and its body names what it changes. By itself it is done now. `schedule/add` has it done
`at` an instant or `after` a time, as `30s`: `act` is its name, which is its path with dashes, and `body` is its body. It has one
of three ends:

| End | How a driver tells | What is so then |
|---|---|---|
| Done | It is answered with a status in the 200s, or by events with its number as `actId` | The state has it |
| Refused | A status in the 400s with a `reason`, or for a later act the event `refused`, or `network-refused` for a fault | Nothing changed |
| Unknown | No answer, a status in the 500s, or one of those events with `no-answer` | It may have been done. Read the status |

The `reason` is a fixed word, and never quotes what was sent. Where tyto has a word for the same mistake it is that one, with the
same status:

| Reason | Status | The mistake |
|---|---|---|
| `bad-body` | 400 | A body, a query or a value in them is not as the call takes it |
| `invalid` | 400 | There is nothing of that name |
| `conflict` | 409 | The port has another plug |
| `no-act` | 400 | There is no such act, or it is none that can wait |
| `no-entry` | 400 | No act was given that number |
| `not-pending` | 409 | The act is under way, or was done, refused or taken back |
| `not-snapshot` | 400 | The file is broken, or is no snapshot |

The others are flightpath's own:

| Reason | Why it is none of tyto's |
|---|---|
| `past` | tyto does an act at once whose instant has passed |
| `other-version`, `other-site` | In tyto that is `not-snapshot`. The file is sound here, and wants another flightpath or its own networks |
| `exists`, `no-file` | tyto gives a snapshot as an answer, and writes and reads no file. `no-file` is 404: none can be read at that path, or made |
| `other-run` | tyto has no `accept` |
| `network-down`, `not-ended`, `half-restored`, `no-fault`, `no-manager`, `no-partition`, `no-switch`, `no-api` | They say what a network is or has, and tyto has none |
| `no-route`, `no-method`, `too-large`, `not-written`, `no-answer`, `not-started`, `stopping`, `broken-answer` | tyto answers those statuses without a body |

Every length of time is a text, in what is asked and in what is answered: a number with its unit, as `20ms`, `30s` or `1m30s`. A
text that is no length, one that is out of range and a number without quotes are all `bad-body`, as any value that a call cannot
take.

- **A repeat is safe**, as each act says what shall be so: a cable that is out, a feed that is on.
- **A wrong act is refused when it is added** to the schedule, and not when it is due: a name, a member or a value that is wrong,
  `no-act` for what is no act on cables, power or faults, and `past` for an instant that has passed.
- **Two acts of one instant** are done in no promised order. Give the second after the answer to the first.
- **A plug cannot be moved to a port that is taken**. That is 409 `conflict`.
- **A cable or a feed that a network does not confirm** within 10 s gives 502 `no-answer`.

## What became of it

`schedule/add` answers with an `id`. By it the driver finds the end of the act among the events, and `schedule/clear` takes it
back before, or `all` that wait. One that has begun, or was taken back already, is refused as `not-pending`, and a number that was
never given as `no-entry`.

`schedule` has the act that is under way and those that wait. An act stays there until it is over, and by then the changes have
its events. So look in the schedule first, and in the changes after that: an act that is not there any more and has no event has
changed nothing.

## Save and restore

`snapshot` writes the cables, the power, the partitions, the faults and the acts that wait to a file on flightpath's computer, all
of one instant. The answer has that instant as `at`, and the newest event in the snapshot as `seq`. `restore` makes that the
state, in this run or in another with the same files of networks. The clock goes on from where it is, and what waits has the time
that it had left.

- A snapshot waits for the act that is under way, and has what came of it. So no restore does an act twice.
- Where no file can be made, as in a directory that is not there, the snapshot is refused as `no-file`.
- A snapshot that is broken, or of other networks or cables, is refused, and nothing changed.
- A snapshot with faults of a network that is not up now is refused as `network-down`. Without such faults it is restored.
- If a restore reaches only some of it, `why` has `half-restored`, until a driver accepts that or restores again.
- A snapshot lacks what OpenSM works out, the addresses that switches have learned, and frames on their way.

**The next run** with the same `--dir` goes on from the cables, the power and the partitions of the last one, however that ended.
With `--fresh` it begins anew.

## Can this be trusted

`valid` is false as long as `why` has a word. Each word is a reason for which a result of the run means less than it seems:
`network-failed`, `network-down` and `network-trouble`, `half-restored`, `not-kept` while the directory cannot be written, and
what the start of this run lost: `new-run`, `dropped` for acts that waited, and `cut-short` after a kill.

A driver takes them away with `accept`, by the `run` and `seq` of the status that it read. So nothing newer is accepted unseen.
What is still so stays, and flightpath accepts nothing by itself. A fault that a driver made is no reason against a run, nor is an
act that was refused.

`standIns` has what is assumed of the real thing in every run. That is no fault. [Stand-ins](../stand-ins.md) explains them.

## What it lacks

A call that flightpath does not have gets 404 `no-route`, a method that a path does not take 405 `no-method`, and a fault that a
network cannot have a word of its own. Nothing is answered as if it had been done. The document has all calls, at
`/v0/openapi.json` too, and an answer may have members that the document does not: pass over them.
A later release may give words beside those that it lists, as a `reason` or the `kind` of a change. A client has to take both.

- The scale of time is 1. No clock can stand, as OpenSM and guests go by real time.
- A driver elsewhere cannot fetch a snapshot, nor give one.
- An act cannot be marked, so one that is given twice counts twice. As each says what shall be so, that does no harm.
- Nothing here is about machines: there are no sensors, leaks or buses.

## How it is held

`TestDriven` in `internal/command` speaks to the program as a driver does, and holds each answer to the API document. It has one
test for each of these:

| Test | What it holds |
|---|---|
| `state and changes are one` | The events after a state, laid over it, give the state as it is read again |
| `a lost change is told` | A number whose events are not kept, or that is past the last, gives `whole: false` |
| `a new run is seen` | One answer tells a driver with an old number that it is another run |
| `a repeat changes nothing` | An act that asks for what is so is done, and there is no event |
| `at its instant` | Acts that wait, given in any order, are each done at their instant, in the order of these |
| `refused is unchanged` | A wrong name, value or shape gets a fixed word that quotes nothing, and the state is as before |
| `a later act has an end` | Once a later act is gone from the schedule, a driver finds by its number that it was done, or refused and why |
| `taken back or too late` | An act that is taken back is never done, and one that was done is refused by its own word |
| `a snapshot is an instant` | After a restore, in this run or a new one, the state and the time left are as saved |
| `a bad snapshot changes nothing` | One that is broken and one of something else are refused |
| `what went wrong is told` | What nobody asked for is in `why`, and does not go away by itself |
| `a lack is said` | What flightpath does not have is refused by a fixed word |

`TestServeGoesOn` holds that the next run goes on, and `TestOneNetwork` that the commands of one network do the same.
