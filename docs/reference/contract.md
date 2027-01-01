# What a driver can rely on

`flightpath serve` and the commands of one network hold the truth about cables, power and networks, and let somebody drive them: a
test, a person or another program. That is the driver. It calls the [operator API](operator-api.json) under `/v0/`, with the
token.

**The contract itself is on [parliament's page](https://github.com/sineferro/parliament/blob/main/docs/reference/contract.md).**
tyto, parliament and flightpath keep it: the state and its number, the changes after a number, acts now or at an instant,
snapshots, and what tells that a run cannot be trusted. What they have in common goes by the same call, with the same members and
the same fixed words. That page also has a table of what parliament and flightpath do differently.

This page has only what is flightpath's own. [The guide](../guides/alone.md) has examples.

## The state

- `status` has the cables and the power in `facts`, the `enclosures`, and the `networks` with their phases and faults.
- `graphql` answers questions about the same with the edges from either side, by [this schema](schema.graphql). It changes
  nothing. A program that drives flightpath needs none of it. Partitions are not in it, as the status has none.
- In a free run `clock` goes as fast as the real one. Its scale is 1, and it cannot be made to stand. A parent sets it by
  `clock/line`: events, the schedule, LLDP, how long a switch knows an address and the pause before a restart go by it.
  OpenSM, ibsim, guests, loss, delay and limits of cables go by real time.
- What a network shows by its own protocol may be later than the status. OpenSM needs a moment for its routes, for example.
- Where two acts are given for one instant, they are done in no promised order. Give the second after the answer to the first.

## A parent

A run with `--driven` has `mode` `driven` in its status, and else `free`. Only a driven one takes `facts/set`, and it refuses
the acts on cables and power.

- `part` in the status is there in a run with `--part` alone, and has that: a pod, or `spine`. Such a run has its own cables and
  trunks only, refuses facts on others as `other-site`, and passes nothing on to the other parts. A parent of a whole site has to
  refuse it, or speak to every part.
- A line has a number above that of the last one, from 1, and numbers may be left out. The last line again does nothing. The
  first line says where the time begins, before or after that of the run: an act that waits has as long left as it had, and what
  has happened keeps its date. From then on the time never goes back: it stands until a line that is behind has reached it.
- The numbers of facts begin at 1 in each run. The last number with the same body has the same answer, and nothing is done twice.
  The next is done. Any other is `out-of-step`, with `expected`, and changes nothing. A state that is refused takes no number.
- A state is whole: what it does not say of a cable or an enclosure is its zero, as no loss.
- A state says what was done: `out` of a cable that is pulled, `to`, `loss` and `delay`, and which enclosures have power. Whether
  a link is up comes of that, and is only read. `why` of the link in the status has what keeps it down: `path-out`, `no-power`,
  `other-port`, or `no-carrier` for a trunk whose other end is another program's, with the reason as `value`.
- What only one kind of network needs or has is under the name of that kind, in the state, in the status and in the line that the
  program prints: `nvlink`, `infiniband` or `ethernet`.
- The run has `no-parent` once it has heard nothing of its parent for the time of `--no-parent-after`. Facts and a line with a
  right number count as heard, done or refused, and so do a hold, its release, a snapshot and a restore. The parent is not missed
  while such a call waits for its answer. An event of the kind `no-parent` says when it begins and when it is over. Reading the
  status or the changes does not count, as others read them too.
- The networks take new facts side by side, and a call waits 10 s for all of them at most.
- `settled` says of each network whether it had the facts when the call was answered. One that is down has them once it is up.
- The logins of BMCs in a state are held in memory alone, and no answer, event, log or file has them.
- A restore leaves the cables and the power as the parent last set them.

## Refusals

A refusal is `{"reason": "fixed-word"}`. It can have a `detail` too, which says what is wrong for a person, as
`max: expected number <= 10000`. It names a member and never quotes what was sent, and its text may change with any release. So a
program goes by the `reason`. The API document has the words of each call. After a status in the 400s nothing changed, but for
`half-restored`.

These words are of networks, or have a meaning of their own here:

| Reason | Status | What it says |
|---|---|---|
| `conflict` | 409 | The port has another plug. A plug is never moved to a port that is taken |
| `no-fault`, `no-manager`, `no-partition`, `no-switch`, `no-api`, `no-limit` | 409 | The network has none, or not now |
| `network-down` | 409 | The network is not up. A snapshot that has faults of it is refused so too |
| `held`, `not-held` | 409 | Another hold is there, or the one that was named is not any more |
| `not-ended` | 409 | What the network ran has not ended yet. Ask again |
| `not-started` | 502 | The network failed again. The status has why |
| `no-answer` | 502 | A network did not confirm a cable, a feed or a fault within 10 s. It may have been done: read the status |
| `other-site` | 409 | The snapshot is sound, and of other networks or cables |
| `half-restored` | 409 | A restore reached only some of it. `why` has the word too, until it is accepted or replaced |
| `too-late` | 408 | The body of the call did not come within 30 s |
| `too-large` | 413 | The body of the call is too long |

A later release may give words beside those that the document lists, as a `reason` or the `kind` of a change, and members that it
does not have. A client has to take both.

## Snapshots and the next run

- A snapshot has the cables, the power, the partitions, the faults and the acts that wait. It is a file on flightpath's computer,
  or goes with the call: 64 MiB at most in a request. It is opaque.
- `restore/check` refuses what `restore` would, and changes nothing.
- Between `networks/hold` and `networks/release`, 30 s at most, no act, no facts and no change of partitions begins. That is for
  a parent that saves several programs at one instant. The answer to the hold has its `id`, and the time of the run `until` which
  it lasts as that time goes now. `lasts` has the same by the computer's time. With the `id` the snapshot and the release are
  done under that hold, or are `not-held`: it was over, and the snapshots are not of one instant. So a parent takes them for good
  only once each release was taken. There is one hold at a time, and another is refused as `held`.
- A snapshot without a `hold` is for who saves this program alone.
- It waits for the act that is under way, and has what came of it. So no restore does an act twice.
- A file that is damaged anywhere is refused as `not-snapshot`, and one of another version of the format as `other-version`.
- It lacks what OpenSM works out, the addresses that switches have learned, and frames on their way.
- The next run with the same `--dir` goes on from the cables, the power and the partitions of the last one, however that ended.
  Faults that were made are gone, and acts that waited are dropped. With `--fresh` it begins anew.

## Why a run is not valid

`why` has these words: `no-parent`, `network-failed`, `network-down`, `network-trouble`, `half-restored`, `not-kept` while
the directory cannot be written, and what the start of this run lost: `new-run`, `dropped` and `cut-short`. A fault that a
driver made is no reason against a run, nor is an act that was refused. `failures` of a network goes up without an event if
it fails again for the same reason.

`standIns` has what is assumed of the real thing in every run. That is no fault. [Stand-ins](../stand-ins.md) explains them.

## How it is held

`TestDriven` in `internal/command` speaks to the program as a driver does, and holds each answer to the API document. It has the
twelve tests that parliament's page lists, under the same names. `TestServeGoesOn` holds that the next run goes on, and
`TestOneNetwork` that the commands of one network do the same.

Package `fabricapi/fabrictest` holds any server of this API to what a caller may rely on. It runs against this program by HTTP,
with Ethernet and NVLink in the ordinary tests and with InfiniBand in `make infiniband`, and against `fabricapi/fake`. What
came of an act it waits for in the status and the changes, as that may come after the answer. A scale of a line and a snapshot
may be refused.
