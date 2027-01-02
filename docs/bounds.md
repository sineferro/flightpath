# Bounds

What flightpath reads comes from files, from a BMC that may be broken, from clients and from guests. This page lists the limits it
holds them to, and the limits on its own work, and says [what has none](#what-has-no-limit). A value is named by its constant,
`package.name`. One with a small letter is in the sources of that package. A test holds the numbers to the constants.

## The model

What sends the input may malfunction, and is not an attacker: see [the threat model](security.md#threat-model). A limit on work is
there because some figures take a time that grows fast with the network. **What is past a limit is said and never guessed**: a
figure is given as two bounds, or is an error that says it is too large.

## Files

| What | Limit | Constant | Past it |
|---|---|---|---|
| The file of a network | 16 MiB | `cabling.MaxBytes` | Refused. `flightpath make` writes none that is larger |
| A file of networks, of `--networks` | 1 MiB | `command.maxNetworks` | Refused |
| The file of a device | 64 KiB | `device.MaxBytes` | Refused |
| Of a device: port cards, forwards, media, arguments | 128, 8, 4 and 32 | `device.maxPorts` and beside it | Refused |
| Of a device with `e1000` cards: port cards | 112 | `device.maxE1000` | Refused |
| Devices that a program runs | 32 | `device.MaxDevices` | Refused |
| The console of a device that a viewer gets, and that may wait for it on top | 64 KiB | `device.maxHistory` | Older text is gone, and a viewer that does not read is closed |
| Viewers of a console | 4 | `device.maxViewers` | Refused |
| Typed at a console and not read by the guest | What the socket to QEMU holds, and 1 KiB for each viewer | the system's | Who types waits |
| A QEMU that is told to set a card's link | 3 s | `device.linkTime` | The device fails |
| `qemu-img`, and a QEMU that is told to quit | 30 s and 2 s | `device.imgTime` and `quitTime` | Killed |
| A snapshot, and what a run keeps for the next | 1 GiB | `site.maxSnapshot` | Refused, and nothing changes. Flightpath writes none that is larger |
| Cables in the file of a network | 2097152 | `cabling.maxCables` | Refused |
| A line of a routes file | 4 KiB | `routes.maxLine` | Refused |
| A routes file | 4 GiB | `routes.maxInput` | Refused |
| Path records | 4 KiB for each pair of LIDs | | Refused. They are read as a stream |

## BMCs

| What | Limit | Constant | Past it |
|---|---|---|---|
| An answer of a BMC | 4 MiB and 5 s | `gpuid.maxAnswer`, `gpuid.answerLimit` | It counts as no answer |
| All answers of one BMC | 1 min | `gpuid.readLimit` | Another try after 1 s, and later 10 s at most |
| The pause before another try | 10 s | `gpuid.longestPause` | |

## Clients

| What | Limit | Constant | Past it |
|---|---|---|---|
| The header of a request | 10 s, and 64 KiB | those of libhootl's httpserver package | The connection is closed, or the request is refused |
| The body of a request | 64 KiB for the operator API, 1 MiB for UFM's, 30 s for both | `ufm.maxBody`, `ufm.bodyIn`, and for the operator API those of libhootl's operator package | Refused |
| The facts of a parent, by `facts/set` | 32 MiB, and 131072 cables | `api.factsBody` | Refused |
| A snapshot in a request of `restore` or `restore/check` | 64 MiB | `api.restoreBody` | Refused. Use a file |
| A hold of `networks/hold` | 30 s | `site.holdLimit` | It ends |
| A question in GraphQL | 16 fields deep, 30000 things visited, 1000 fields named, 16 operations and fragments | those of libhootl's gqlguard package | Refused, `too-deep` or `too-much` |
| An answer to a question | 8 MiB, by 16 bytes for each field and those of its texts | `graph.maxAnswer` | Refused, `too-much` |
| A file of a certificate or of its key | 1 MiB | those of libhootl's tlscert and tlsfiles packages | Refused at the start, and later the last good one stays |
| A token, and its file | At least 16 characters for the operator API, 1 for UFM's, and 64 KiB for either file | those of libhootl's secret package | Refused at the start |
| A connection without a request | 30 s | that of libhootl's httpserver package | It is closed |
| Connections to one API | 64 | that of libhootl's httpserver package | More wait until one closes |
| An answer of which the client reads nothing | 1 min | that of libhootl's httpserver package | The connection is closed |
| A request of NMX-C | 4 MiB, and 2 min for the handshake, as gRPC has by itself | | Refused, or the connection is closed |
| A question for changes that waits | 1 min | | Refused |
| Events that are kept | The last 10000 | `site.kept` | The oldest are dropped, and `changes` says so by `whole: false` |
| A network that is to confirm an act | 10 s | `site.answerLimit` | `no-answer`. The act may have been done |
| The delay of a cable | 1 h | `site.maxDelay` | Refused |
| A wait for `changes` | 1 min | | Refused |

## Ethernet

| What | Limit | Constant | Past it |
|---|---|---|---|
| A frame | 9238 bytes: 9216 of data, two tags and the header | `ethernet.maxFrame` | It is lost |
| Frames that wait for a slow host | 512 | `ethernet.maxWaiting` | More are lost. At a Unix socket the queue of the system fills before this one. It has `net.unix.max_dgram_qlen` frames, 10 in a new network namespace |
| Frames that a delay holds, for each direction of a cable | 1024 | `ethernet.maxLate` | More are lost |
| Frames for all ports, from one port | 1000 a second | `ethernet.maxFlooded` | More are lost |
| Frames of a spanning tree, from one port of a device | 100 a second | `ethernet.maxSpanning` | More are lost |
| Frames of a device that are thrown away as its port gets a cable | 16384 | `device.maxStale` | More arrive |
| Switches' ports of `--remote`: a datagram, a name, frames in parts of one port | 1232 bytes, 512 bytes, 16 | `tunnel.MaxSize`, `MaxName`, `slots` | Dropped. An older frame in parts gives way to a newer one |
| Silence of the program at such a port | 6 s | `ethernet.silence` | Another may take the port |
| Programs that lost such a port, for each port, and refused names that the log has | 64, 1024 | `ethernet.maxLost`, `maxRefused` | The first are forgotten all at once. More names are not logged |
| Silence of another part of a split network, before its trunks have no carrier | 4 s, and it is looked at each second | `ethernet.trunkSilence` | They are down until it is heard again |
| Frames that wait for another part, and as many of it. A frame for all takes one place for each part, and one more for each delayed trunk or each datagram that its list of switches fills | 4096 | `ethernet.trunkWaiting` | More are lost |
| Places beside those for what parts say of their trunks | 64 | `ethernet.trunkStates` | More are lost, and said again in a second |
| Frames a second of a pod that the spine spreads to all | 1000 for each of its hosts' ports and an uplink | `ethernet.maxFlooded` | More are lost |
| A network that is split | 76936 switches and cables between them, together, as what a part says of them has to fit a frame of the tunnel: `tunnel.MaxFrame` | | Refused |
| Addresses behind a switch of another part | 1024 for each of its hosts' cables | `ethernet.maxStations` | Frames for the others go to all ports |
| Earlier runs of flightpath that a port or a pod remembers | 8 | `ethernet.maxPast` | The first is forgotten |
| Addresses that are known at a port | 1024, each for 300 s | `ethernet.maxStations`, `ethernet.stationLife` | Frames for the others go to all ports |

## InfiniBand

| What | Limit | Constant | Past it |
|---|---|---|---|
| Nodes, switches, ports | 2048, 256, 13312, as ibsim has | `infiniband.maxNodes`, `maxSwitches`, `maxPorts` | Refused at the start |
| Switches on a packet's way | 256 | `infiniband.maxHops` | The packet is lost. It was in a loop |
| Packets that wait to be sent | 8192 of data, and as many of management | `infiniband.maxQueued` | More are lost, and the log counts them. Data that a delay held goes in without a check |
| Management datagrams of a card that ibsim has not taken | 64 | `infiniband.maxAsked` | More are lost |
| Senders that the log names because they are refused | 2048 for each reason | `infiniband.maxNodes` | More are refused without a line |
| An answer of ibsim | 16 MiB and 10 s | `infiniband.maxAnswer`, `answerIn` | The network fails |
| The path records of one port, by saquery | 1 min | `infiniband.pathsIn` | The routes have no service levels then, and the log says so |
| Packets that a delay holds | 65536 and 64 MiB | `infiniband.maxLate`, `infiniband.maxHeld` | The same |
| The limit of a cable | 1000000 to 100000000000 bytes a second | `infiniband.minLimit`, `infiniband.maxLimit` | Refused |
| Bytes that wait at an end of a cable with a limit | 128 KiB | `infiniband.room` | The sender waits. What comes from a card that does not is lost at random |
| Bytes that wait at cables with a limit, all together | 1920 MiB, which is 128 KiB for each of the most ports and once more for each of the most cards | `infiniband.maxWaiting` | More are lost, and the period is `not-kept`. Only copies for a group can come to that: for all else there is room at each cable. The memory for 128 KiB is 0.3 MiB with packets of 4 KiB, and 1.2 MiB with the smallest |
| A log of ibsim or OpenSM | 16 MiB | `infiniband.maxLog` | It is cut there |
| Partitions of a port | 63 | `infiniband.maxKeys` | The change is refused |

## Figures

The size of what is taken. More is an error, and nothing is worked out:

| What | Limit | Constant |
|---|---|---|
| Switches, terminals, cables between switches | 65536, 1048576, 2097152 | `topology.MaxSwitches`, `MaxTerminals`, `MaxLinks` |
| Levels | 16 | `topology.MaxLevel` |
| The sum of all rates, in their common unit | 2^58, so that no sum overflows | `topology.maxUnits` |
| Hosts, ports, rails, planes, for rails | 65536, 1048576, 64, 8 | `rails.MaxHosts`, `MaxPorts`, `MaxRails`, `MaxPlanes` |
| Groups of a dragonfly | 4096 | `dragonfly.MaxGroups` |
| Cables that do not fit a dragonfly, in its list | 65536. More are counted, and not listed | `dragonfly.MaxMisfits` |
| Switches, for routes | 16384 | `routes.MaxSwitches` |
| Radix, hosts and adapters of a host, for `make` | 1024, 65536, 64 | `cabling.MaxRadix`, `MaxHosts`, `MaxAdapters` |
| Adapters of all hosts, for `make` without rails | 131072 | `cabling.maxPlaces` |
| Radix up to which `make` looks for three tiers | 128 | `cabling.maxPods` |

The work on one figure, in steps of some instructions each. Past it a bound is left out, with that as its reason, or the figure is
an error:

| What | Limit | Constant |
|---|---|---|
| Cuts that are tried | 2^28 arcs | `topology.cutWork` |
| Trees | 2^27 arcs | `topology.treeWork` |
| Cables of the tree that a network would be repaired to, where past it no number says how far off the shape is | 2097152 | `topology.MaxLinks` |
| Hop counts, and what is cut off | 2^30 arcs | `topology.pairWork` |
| The spread over shortest ways | 2^22 fractions | `topology.spreadWork` |
| The exact bisection of two tiers | 2^26 words | `topology.countWork` |
| Reading a dragonfly, finding its groups, its spread | 2^30, 2^28, 2^23 | `dragonfly.readWork`, `findWork`, `spreadWork` |
| Designs of a dragonfly that are looked at | 2^28 | `dragonfly.planWork` |
| Judging rails | 2^32 | `rails.maxWork` |
| Loads of routes | 2^30 cables passed | `routes.maxWork` |
| Fair rates | 2^26 cables passed, and 4096 bits of a denominator | `routes.maxPassed`, `routes.maxDigits` |
| A shorter cycle | 2^28 dependencies | `routes.maxSearch` |

## What has no limit

- **Files of flightpath's own and of the BMCs** are read whole: the partitions in `--dir`, what OpenSM writes there, and the
  file of `--bmcs`. Whoever can write them is trusted.
- **The networks of one `serve`** are as many as its files name. Each InfiniBand runs an ibsim and an OpenSM of its own, and
  the limits of InfiniBand below are those of each.
- **Acts that wait** are as many as were given, and all of them are written again at each change.
- **The partitions of an NVLink domain**, and their names but for the size of a request. Each change writes all of them again.
- **Connections** to the operator API and to NMX-C, as many as the system gives.
