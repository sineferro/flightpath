# How it works, and why this way

What the mechanisms guarantee that a contributor is most likely to trip on, and what breaks if they are made simpler.
[Architecture](architecture.md) names the pieces, and [design decisions](design-decisions.md) has the choices behind them.

## A panic ends one network

**Guarantee.** A mistake in one network takes that network down with a reason, and neither the others nor the program.

**How.** `internal/held` starts each goroutine in a group. The first panic ends the context of the group and of the group that
it was made in, up to the network's. `network` then has the status `failed` with the reason `panic`.

**Trap.** `recover` works only in the goroutine that panicked, so a plain `go` anywhere in the library would end the whole
program. A test fails for one. A function that a standard package calls in a goroutine of its own, as the `Write` of a program's
log, goes through `Group.Do`.

## A run of a network ends before the next begins

**Guarantee.** Two runs of one network never hold its taps, sockets or programs at once.

**How.** After a failure `Start` answers `ErrEnding` until all that the run started has ended. The status says `failed` at once,
however long that takes.

**Trap.** So a status of `failed` does not say that a start will work. Faults end with the run: a network that starts again has
none.

## Programs end with flightpath

**Guarantee.** No OpenSM or ibsim stays behind, also where flightpath was killed.

**How.** On Linux the kernel is asked to kill the program when its parent ends. Each program has a process group of its own, and
`stop` kills the group. libhootl's `process/group` does both, and [its
notes](https://github.com/sineferro/libhootl/blob/main/docs/implementation-notes.md#a-program-and-all-that-it-started-processgroup)
say what is easy to get wrong in it.

**Trap.** The kernel kills only what flightpath started itself. Where that is a script that did not `exec`, its child is killed
with the group by `stop`, and stays where flightpath was killed.

## Nobody may make ibsim wait

**Guarantee.** A card that reads slowly does not stop the fabric for the others.

**How.** ibsim sends to its clients one after the other, and waits for one that does not receive. So whatever reads from it
hands on at once: `internal/infiniband/cards.go` puts it into an outbox with limits. What has no room is lost and counted. A
lighter way to show cards in a guest, without data, is meant for later, and would be held to the same.

**Trap.** A call, a lock or a channel without room in one of these readers stops the fabric. They need the hub's lock, so
`cards.json` is written by a goroutine that does not hold it. Lines of the log are still written under it. In the outbox
management goes before data, and the cards take turns, so that one that floods leaves room for others.

## What OpenSM is told, and when

**Guarantee.** After a change of a partition or a cable OpenSM has looked at the fabric with the new state.

**How.** `partitions.conf` is replaced as a whole first, and then OpenSM gets SIGHUP. A sweep that is under way has read the new
file, or is followed by one that does.

**Trap.** SIGHUP ends an OpenSM that has not brought the fabric up yet. So `Serve` in `internal/infiniband/infiniband.go` waits
for the line `SUBNET UP` in its log, and until then only notes that it has something to tell.

**Trap.** One error anywhere in that file has OpenSM drop every partition. So each member has a line of its own in the simplest
form, and the names of partitions are left out.

## A port's table of P_Keys fills up

**Guarantee.** A partition can be made and taken away any number of times.

**How.** OpenSM remembers the place of each P_Key that a port ever had, and gives a new one the next place. `keySlots` in
`internal/infiniband/partitions.go` counts them. Before a table is full, OpenSM is started anew twice: once with
`keep_pkey_indexes FALSE`, which gives all P_Keys new places, and then again with `TRUE`.

**Trap.** Leaving it at `FALSE` looks simpler. But then OpenSM takes a port whose table did not change for one without P_Keys,
and refuses it paths and groups. The count may be too high, which costs a restart, and never too low, which would lose a P_Key.

## Cables with a limit go by their own time

**Guarantee.** That flightpath handles a packet late changes nothing by itself in how packets share a cable.

**How.** `internal/infiniband/limit.go` has no clock. `run` does all that is due by an instant, in order, and each event at
the instant that it was worked out for. So a cable is busy for as long as its bytes take, also if flightpath wakes up late and
does ten events at once. The reader, the writer and a timer all call it, under the hub's lock.

**What stays.** Cards feel a late wake-up, as they get packets late and so answer late. `internal/infiniband/witness.go` measures
that. What it cannot measure it takes from how long programs waited for a processor. Linux says that in `/proc/schedstat`, and
some kernels count minutes of it in a second for an idle processor. So the time for which the processor ran and
`/proc/pressure/cpu` bound it. It judges windows of about a second, as the sum of an hour would hide a bad half of it, and keeps
only their time and the worst of each kind.

**Trap.** Each way by which something may leave a queue sets the alarm, as all else may wait for that. New tables or cables come
after what was due by the old ones.

**Trap.** Without a limit nothing of this may cost anything. `cross` takes what a limit needs as a parameter: in the journey
itself it would go to the heap for each packet.

**Trap.** Whether packets wait in a circle is found exactly, by asking which ports can still move, and not by a time without
movement: a slow cable is no circle.

## A frame is copied once

**Guarantee.** Ethernet cables may make loops, and no frame goes round in one.

**How.** All switches are one process that knows every cable. `enter` in `internal/ethernet/forward.go` is where a frame comes
in from a host. It finds the port at which it leaves again, or makes one copy for each such port, and from then on each copy has
its way.

**Trap.** No switch may flood by itself: with a loop in the cables that would be a storm. A cable may come out while a frame is
on its way, so `arrive` looks again whether the line is still there.

**Trap.** Some bridges outside send a frame back to where it came from. The host would then seem to be behind the uplink. So
what comes in there with the address of a host of the site is dropped.

## A device parts the switches into islands

**Guarantee.** An address is found on both sides of a device, and devices see a loop that leads through them.

**How.** The ports of a device (`Devices` in `internal/ethernet`) are hosts' ports to the switches, and a dark one has no
carrier. Switches that cables join without passing a device are an island, and each island knows its addresses by itself: host A
is at its leaf in one and behind a device's port in the next. Islands follow where the plugs are, also of cables that are out,
so a cut trunk forgets nothing. Without devices all switches are one. A device's spanning tree frames go to the other devices
that the switches lead to, as over one cable, and to no host. They have a limit of their own (`maxSpanning`): a tree that
loses them to a storm of broadcasts opens a blocked port, and that is a loop.

**Trap.** flightpath's switches block no port. A loop through devices that run no spanning tree is a storm, which that limit
alone holds down.

## Lost frames are the same in each run

**Guarantee.** With the same seed, the same frames of a cable are lost.

**How.** Whether the nth frame of a line is lost comes from the seed, the name of its port and n, and from no random source.

**Trap.** n counts the frames of one direction of one cable, since the fault was made. What the host sends beside the test's
frames counts too.

## What a run leaves for the next

**Guarantee.** Cables that are out and power that is off are so again after a restart, also after a kill.

**How.** `internal/site` writes `kept` before an act is answered. The file is synced, renamed into its place, and the directory
synced, so there is the old one or the new one. Its first line has the digest of the rest, so a file that is damaged is refused.

**Trap.** Acts that waited for an instant are dropped, with an event for each, as the time of the site begins anew. If the
networks' files changed and something was not in order, the run ends with an error: a name may mean another cable now.

## Figures are exact or say that they are not

**Guarantee.** Two figures that are equal compare as equal, and none looks more certain than it is.

**How.** `topology` counts in whole numbers and fractions of `math/big`. A figure without an exact method has a `Bracket` of two
bounds.

**Trap.** One step in floating point, also in a comparison, turns "is it 1:1" into a matter of rounding. How to change a figure
is said in [the figures](math/figures.md).
