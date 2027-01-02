# The networks inside another program

A Go program can run the networks of a site itself, without the command `flightpath` and without an API between. It has the cables
and the power, and packages of this module do the rest. [examples/embed](../../examples/embed/main.go) is a whole program that
does so, with an Ethernet of four cables, one of which is pulled, and a switch that fails. It needs nothing from outside:

```
go run ./examples/embed
```

**These packages may change with any release until v1.** So name the release that you build with, and read what changed before
you take the next one.

These packages are for others, and all else is under `internal/`. The first five run the networks:

| Package | |
|---|---|
| `fabric` | `State`, `Link` and `Source`, which say what cables there are and what has power, `Cables` and `Board`, two ready ones, `Pods`, which say how [a network is split](split.md), `Fault`, and `Clock` |
| `network` | `Site`, which is what every network is given, and `Network`, which is one that is started, fails alone, and is told of |
| `network/ether` | The Ethernet switches. No outside program |
| `network/ib` | InfiniBand by ibsim and OpenSM, the partitions, and UFM's API. Linux only, and you bring the two programs |
| `network/nvlink` | The NVLink domain of a rack as NMX-C. The only one that brings gRPC into your program |
| `nmxc/gpuid` | Where the ids of GPUs are read: a BMC, or the file of them |
| `api` | The OpenAPI document of `flightpath serve` |
| `fabricapi` | The bodies of that API, and a client for a program that drives a run |
| `fabricapi/fabrictest` | Tests that hold a server of that API to what a program may rely on |
| `fabricapi/fake` | A second server of it, which keeps cables, power and the states of devices and carries nothing, for your tests |

For a program that is to be used as `flightpath` is, [libhootl](https://github.com/sineferro/libhootl) has `operator`, `program`
and `yamlfile`: an operator API, a command line and YAML files that people write. They were packages of this module.

These work out what a network is worth, and run nothing:

| Package | |
|---|---|
| `topology` | [What a network can carry](../math/topology.md) |
| `topology/rails` | [Rails and planes](../math/rails.md) |
| `topology/dragonfly` | [Dragonflies](../math/dragonfly.md) |
| `topology/routes` | [Loads and deadlocks](../math/routes.md) of the tables that a subnet manager has set |
| `topology/cabling` | [The file of a network](cabling.md), read, written and made, and the names of its ports |
| `topology/report` | [The report](fabric-report.md) on a network |
| `topology/words` | How reports read |

```go
cables, err := fabric.NewCables(links)                        // or a Source of your own
site := network.Site{Source: cables, Log: log, Clock: clock, RestartAfter: 5 * time.Second}
n, err := ether.New(site, ether.Config{ /* ... */ })          // or ib.Open, or nvlink.Open
err = n.Start()                                               // returns at once
err = cables.Plug(fabric.End{Enclosure: "host-1", Port: "eth0"}, false)  // out
err = n.Fail(ctx, fabric.Fault{Kind: fabric.SwitchStop, Of: "leaf-1"})
status, changed := n.Status()                                 // changed is closed once there is another
err = n.Close(ctx)
```

Where people say what your networks are, take the `Settings` of `ether`, `ib` and `nvlink`, which a YAML file is read into. The
names follow the options of `flightpath`: `--nmxc-client-ca` is `clientCA` of `nmxc`, `--remote-listen` is `remoteListen`, and the
`--tap` that may be repeated is the list `taps`, as `--data-port` is `ports` of `data`. `Config` of each checks them, reads the
files that they name and puts in what nobody said. It is given the directory that a relative path is of, "" for that of the
process. An error is a `network.SettingError`, with the name of the setting. `Check` of `ib` and `nvlink` finds what is wrong
without a look at any file, for a program that prepares settings for another computer.

**Devices.** `ether.Config.Devices` (`ether.ParseDevice` reads `ENCLOSURE=FILE`) and `QEMU` have enclosures run in QEMU, as
[devices](devices.md) says; `Settings` has them as `devices` and `qemu`. `ether.New` checks them and writes nothing; after it
the network's `Plan` says what they would be, and `network.Status.Devices` has their states. They need the real clock, and are
refused with a `Site.Clock` of your own. A program that may not run QEMU refuses the two keys. Your `main` calls libhootl's
`group.Reaper` first, or outside Linux a killed program leaves its QEMUs behind.

NMX-C and UFM's API listen only while their enclosure has power. With port 0, the default, another program may get the port while
they do not, and the network fails: [choose one of your own](nvlink.md#what-it-serves) where you switch power.

`Cables` holds the cables and the power, where nothing else in your program does. `Plug` has a cable in or out, `Move` puts a
plug in another port, `Impair` has it lose or delay what goes over it, and `Power` switches an enclosure. A repeat changes
nothing, and a refusal is a fixed error. In its `State` a cable that is in and has no power at an end is down like one that is
out, and so is one that is `Misplaced`, whose plug is moved to where its network does not have it. `Save` tells these from one
that is out, and `Restore` has all of it be as `Save` gave it. Where your program has them already, show them by a `Board`,
which is given a whole new `State` each time, or by a `Source` of your own.

Each network runs the cables of its `Source`, all of them. So with several of a kind each needs a `Source` with its own cables
alone: `Cables.Part` is one, of the cables that you pick, which changes only when one of these does. You say which ports are
those of the network's switches, and whether it follows a plug that is moved among these, as an Ethernet does. A plug that is
moved into a switch port of another part is gone from its own network, and is in `State.Strays` of the other, which logs it.

A `State` has every cable, also those that are out, and every enclosure that one ends at. For InfiniBand the set of cables is that
of `ib.Open`, for as long as the network is there: another set makes it fail. With a `Board`, `Up` is yours to work out: the cable
is in, and both ends have power. The `Run` of an enclosure matters to NVLink alone, which reads the ids of GPUs again when it is
another.

## Its life, and its failures

A network is `down`, `starting`, `up` or `failed`. `Status` has why it failed last, as a fixed word (`Reason`) and as the error
(`Err`), how many failures there were, what went wrong by itself and is tried again (`Trouble`), and the faults that somebody
made. `Reason` and `Err` stay when it is up again.

**A network that fails ends alone.** The program and the other networks go on. That is so for an ibsim that ends, an address
that is taken, a tap that is missing at the start, and for a panic in any goroutine that these packages start, in what os/exec
calls of theirs, and in a call of UFM's API or of NMX-C. It is `network.ErrPanic` then, and the log has where it was. All that
the network ran is ended, its programs too, and its ports are closed. It is failed until `Start`, or until `Site.RestartAfter`
has passed, if that is given. `Start` is refused with `ErrEnding` for the moment until everything of the last run has ended. A
failure that comes again is one more in `Failures`, and the pause does not grow. `StartAndWait` is `Start` that waits until the
network is up, or gives `ErrFailed`. If you tell others of a network, `Status.After` says what is new, so that one that fails
again and again for one reason is told of once.

`Status` is that of now, so what comes and goes between two calls is not seen. **`Site.Told` is a function of yours that is given
each status, in order and none left out.** The network waits meanwhile, so it returns at once and calls nothing of the network,
not even `Status`: hand the status on, as to a queue. Several networks may call at once, so give each a `Site` with a `Told` of
its own, which also says whose status it is.

An OpenSM that ends by itself is no failure: it is started again after 1 s and then longer, up to 30 s, and is `Trouble` for as
long.

**What cannot be held**, and ends your program:

- a fatal error of the Go runtime, as two goroutines at one map, a stack that is full, or a deadlock of all;
- no more memory, by Go or by the kernel, which may choose your program;
- a panic in a goroutine that a library starts for itself. gRPC has such, and so has `net/http`, for connections and timers, but
  not for calls;
- a panic in a call that you make, as of `Save`, which is in your goroutine. So is one of your `Source` where you call
  it.

Nor is there a wall about processors and memory. Where that matters more than one program, run [`flightpath serve`](alone.md)
and drive it by its API.

## Faults

`Fail` makes one now, and `Mend` undoes it. When is your matter. Each says what shall be so, so a repeat changes nothing, and
`Mend` of what is not there is done. A refusal is a fixed error, and nothing has changed.

| `Kind` | Network | What it is | Refused with | Ends by itself |
|---|---|---|---|---|
| `manager-crash` | InfiniBand | OpenSM is killed, and is not started again. Links still change, and one that comes up stays in `Initialize`. UFM's API refuses changes | `ErrNoManager` | With the power of its enclosure |
| `manager-hang` | InfiniBand | OpenSM stands (`SIGSTOP`). Nobody notices: UFM's API takes changes, and they are in force once it goes on. Mended, it goes on with what it had. It needs an ibsim with the patches: another waits for OpenSM without end once 512 datagrams are due, and the network fails after a few hundred links that came or went | `ErrNoManager`, also where it crashed | The same |
| `partition-lost` | InfiniBand | OpenSM does not know the partition of the P_Key in `Of`, as `0x0007`, and UFM's API still lists it | `ErrNoPartition` | With the partition |
| `switch-stop` | Ethernet | The switch in `Of` passes nothing on. Its ports are up and it speaks LLDP, so the others still send by it | `ErrNoSwitch` | With the switch's power |
| `api-down` | InfiniBand, NVLink | Nobody listens for UFM's API or NMX-C, although there is power. The fabric is as it was | `ErrNoAPI` | With that power |

Each may be refused with `ErrKind`, where the network does not know the kind, and `ErrDown`, where it is not up. All of them are
gone when the network starts again. After an error of the context it may have been done: read `Status`. What goes wrong with a
cable, as loss, delay or a wrong port, is in the `State` that you give. There is no fault yet for
an InfiniBand switch that stops forwarding.

## Snapshots

`Save` gives what the network owns, as bytes at one instant, and `Restore` has a network become that, here or in another program.
Both do so while it is down or failed too. What is broken, or of another network, is refused, and nothing has changed.

- **In it**: the partitions, with the UUID of an NVLink domain. Ethernet owns nothing, and gives `nil`.
- **Not in it, and worked out anew**: LIDs, routes and the ports' tables, which are OpenSM's; the addresses that switches have
  learned; LLDP's neighbours; the ids of GPUs. OpenSM keeps its LIDs in `Dir`, so they stay where that does.
- **Lost**: the faults that were made, a speed or width that a guest or tool has set, counters, and what is on its way.

**Several networks at one instant**: `Hold` each, then `Save` them all and `Cables`, then release them. Who changes a partition
meanwhile waits. `Check` gives the error by which `Restore` would refuse, so look at all of them before you change the first.

The partitions are in `partitions.json` in `Dir` too, and are there again when your program is.

## Time

`Site.Clock` is the time of the site. It may be faster, or stand. By it go the seconds of an Ethernet switch, which are LLDP and
how long an address is known, and the pause before a restart. A clock that stands stands for these too.

All else is by the time of this computer, as somebody outside waits by that: limits of sockets and requests, ibsim, OpenSM and the
pauses between its starts, the cards and ports of guests and of other computers, the limit on floods, reads of BMCs, and the
`Delay` of a cable, as the hosts at its ends are real programs.

## What it costs to pass frames in your program

A flood takes processors from whatever else the program does, and the garbage collector runs for all. Of two hosts on sockets, on
one computer that did other work too, with Go held to 8 processors and the hosts in the same process:

| One flow | Gbit/s | Processors | Collections a second | A sleep of 1 ms elsewhere is late by, 99 % and at most |
|---|---|---|---|---|
| none | 0 | 0.01 | 0 | 0.3 ms, 2 ms |
| Frames of 1514 bytes | 7 to 10 | 4 | 450 to 640 | 0.7 ms, 2 ms |
| Frames of 9014 bytes | 23 to 27 | 3.5 | 1400 to 1600 | 1.1 ms, 5 ms |

So a program that acts by the millisecond, or that has few processors, is better off with [`flightpath serve`](alone.md) in a
process of its own. For the
management of a site, and hosts that do not flood, it makes no difference.

## Beside it

- `Environment` of `ib` is for diagnostic programs, as `iblinkinfo`. Two InfiniBand networks may be in one process: each has an
  ibsim of its own.
- `Settle` of `ether` waits until a change of cables is in force. That of `ib` waits until ibsim has the links, and OpenSM runs or
  not as the power has it; the routes come later, in OpenSM's own time, and nothing tells when. NMX-C reads the cables at each
  request, so there is nothing to wait for, but for its port, which opens and closes a moment after the power.
- The programs that `ib` starts end with yours, also when that is killed.
- `Dir` is of one network at a time. A second one is refused.
- An API without a certificate is refused at any address but loopback.
- Your logger is called from many goroutines, and a panic in it ends the network that called.
