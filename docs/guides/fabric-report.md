# What a network is worth

`flightpath report FILE` reads [the file of a network](../reference/network-file.md) and prints how much the network can carry,
whether it is rail-optimized, what is cabled wrong, and how far it is off what it was meant to be. It starts nothing, so it does
for a network that nobody has built too. The figures and their proofs are in [the figures of a network](../math/topology.md),
[rails and planes](../math/rails.md) and [dragonflies](../math/dragonfly.md).

It looks at the cables of one network. For a whole site, with its power, places and machines, there is
[parliament](https://github.com/sineferro/parliament), whose command `report` does this for each of the site's networks.

**All figures are capacities.** For a dragonfly no routing at all can better them. For any other network whose switches have
levels, no routing that goes up and then down can, as OpenSM's ftree and updn do. One that goes up again on the way can do more
where a tree is damaged or uneven. The line `ways` says which of the two holds. A real routing may do worse. The report says
nothing about latency, congestion or what a collective will reach.

The package `topology/report` does the same for programs, and also for a network as it is now, with cables down or in another
port.

## An example

[rails.yaml](../../examples/networks/rails.yaml) has eight hosts with four adapters each, eight leaves and four spines:

```
$ flightpath report examples/networks/rails.yaml
rails: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as the file has it
  radix                         8 (4 of 400 Gb/s for hosts, 4 of 400 Gb/s): leaf-1, leaf-2, leaf-3, leaf-4 and 4 more
                                8 (8 of 400 Gb/s): spine-1, spine-2, spine-3, spine-4
  blocking factor               1:1
  worst-case throughput         1
  hop count                     1 switch between 48 pairs, 3 switches between 448 pairs
  bisection, one way            6400 Gb/s
  bisection (Dally), both ways  12800 Gb/s
  ways                          up and then down; any for bisection (Dally)
  rail-optimized                yes: 4 rails, 1 on a leaf, 2 groups of 4
                                48 of 48 pairs and 8 of 8 hosts are right
  cables down                   nothing
  cut off                       nothing
  does not fit                  nothing
  intended                      shape fat-tree: yes, off by 0 cables
                                blocking factor 1:1: yes, it is 1:1
                                rails 4: yes, off by 0 cables
```

The exit code is 0. In [swapped.yaml](../../examples/networks/swapped.yaml) host 3 has two cables the wrong way round, and the
exit code is 1:

```
$ flightpath report examples/networks/swapped.yaml
swapped: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as the file has it
  radix                         8 (4 of 400 Gb/s for hosts, 4 of 400 Gb/s): leaf-1, leaf-2, leaf-3, leaf-4 and 4 more
                                8 (8 of 400 Gb/s): spine-1, spine-2, spine-3, spine-4
  blocking factor               1:1
  worst-case throughput         1
  hop count                     1 switch between 48 pairs, 3 switches between 448 pairs
  bisection, one way            6400 Gb/s
  bisection (Dally), both ways  12800 Gb/s
  ways                          up and then down; any for bisection (Dally)
  rail-optimized                no: 2 cables to move
                                or the cables are right, and the rails told of host-3 are wrong
                                42 of 48 pairs and 7 of 8 hosts are right
  cables down                   nothing
  cut off                       nothing
  does not fit                  2 cables to move: host-3/hca0 from leaf-2 to leaf-1, host-3/hca1 from leaf-1 to leaf-2
  intended                      shape fat-tree: yes, off by 0 cables
                                blocking factor 1:1: yes, it is 1:1
                                rails 4: no, off by 2 cables, by host-3/hca0, host-3/hca1
flightpath report: the network is not as intended, or it cannot be told, and nobody has accepted that: --accepted-by, or deviationAcceptedBy in its file, says who does
```

No figure of capacity sees the swap, as each leaf still has four cables down and four up. Only the rails do. The cure is in `does
not fit`: each cable by its port, where it is, and where it belongs. If the cables are right, the rails of the file's `adapters`
are wrong for that host, which looks just the same.

## The lines

They are the same and in the same order for every network. Where the hosts that are attached do not use all ports that are meant
for hosts, a line has both figures: first `with all ports for hosts in use`, by which a design is judged, and then `for the hosts
attached`.

| Line | What it means | What it does not say |
|---|---|---|
| `radix` | The ports of each kind of switch, with their data rate each way | Whether they have cables |
| `blocking factor` | The rate of a leaf's ports for hosts over that of its cables up, at the worst leaf | Where the cables go |
| `worst-case throughput` | The part of its rate that each adapter keeps under the worst traffic in which none sends or receives more than its rate, with ideal routing by the ways above. `at` and `against` name a narrowest place, of which there may be others | What real routes give |
| `hop count` | How many pairs of adapter ports have so many switches between them, by the shortest way. In a dragonfly a way takes one cable between groups at most | Which way traffic takes |
| `bisection, one way` | The least that one half of the adapter ports can send to the other at once | What a given half can |
| `bisection (Dally), both ways` | That of Dally and Towles: both directions are added, and the switches are halved too | Anything to compare with the line above it |
| `ways` | By which ways the lines above it hold: no routing that keeps to these can better a throughput or a bisection. `up and then down` is for switches with levels, and `any` for a dragonfly, or with the reason where the levels give no up and down. Bisection (Dally) is by any way in each case, and the hop count of a dragonfly by those with one cable between groups at most | By which ways traffic goes: that is up to the routing |
| `rail-optimized` | Yes, no or cannot be told, and why. Groups of hosts are the file's, or it says that they were found from the cables. A *pair* is two adapters of one number in one group, and is right if both are on one leaf | How much is gained by it, or anything of the cables up: that is the blocking factor |
| `cables down` | Those that do not work, by their reason | Those that lose frames |
| `cut off` | The adapter ports that the most others cannot reach, the hosts and ports for which the file has no cable, and in how many pieces the network is | Whether that is meant, as with a piece for each plane |
| `does not fit` | Cables and switches that are not as the rest is, and cables to move | The least that has to change, but for cables to move |
| `intended` | What the file wants, whether it is so, [how far off](#ideals-and-tolerances) it is and by which cables or switches | What the file does not say |

- **At least x, at most y**: the figure is known only between two bounds. What each rests on is behind it.
- **Cannot be told without** `switches.leaf-1.group`: the file leaves that key out, and nothing is guessed. Where a key is missing
  in several places, the first is named.
- **Hosts without any cable**: with one of them the `shape` cannot be told, as nobody said where it belongs.
- **Several pieces**: each figure is that of the worst piece, and the hop count that of all. If the ports for hosts are in more
  pieces than the hosts that are attached, as with a leaf that has no cable up, the line says in how many, and the answer on a
  `fat-tree` is no. A network of several planes has one for each, and a rail-only one for each rail.
- **NVLink** is counted in lanes, as we know no published rate after coding.
- **Planes inside a switch**, as of XDR, are not looked at: a port with its cable is one thing here. As long as whole cables fail,
  each such plane is the same fabric with an equal part of the rate, and all figures are as here. A fault in one of them is not
  seen.

## Ideals and tolerances

`shape`, `blocking`, `throughput` and `rails` in the file are ideals. A real room has pillars, short cables and racks that cannot
be cooled side by side, so a good network may be off them. **A deviation is not an error**, and `flightpath serve` runs such a
network like any other. What is broken is refused: a port with two cables, a name that is not there, a technology that nobody
knows.

The report gives the score of each ideal, also where it is met:

| | How far off | At most, without a failure |
|---|---|---|
| `shape` | How many cables to change at most until the network has its shape: to take away, to put in, or to move by one end or both. It is the size of a repair that was worked out, so never too low, and it can be too high. So the report says `at most`: a check may then fail that a smaller repair would pass. For one wrong cable we never saw it above one in a tree, nor in a dragonfly where all pairs of groups have as many cables. Where some have one more it can be [ten](../math/dragonfly.md#the-shape) | `tolerance.cables` |
| `rails` | How many cables are to be moved, are missing or join two planes | `tolerance.cables`, by itself |
| `blocking` | The worst blocking factor, and how many times the wanted one that is | `tolerance.blocking` |
| `throughput` | The worst-case throughput, and how many times the wanted one that is, or the two bounds where it is not known | `tolerance.throughput` |

**To ask what the network can carry, ask for a `throughput`, and not for a `blocking`.** The blocking factor is that of a leaf
alone. It does not see the tiers above or where the cables go, so a network of three tiers can be at 1:1 and keep a quarter, and
pass. `blocking: "1:1"` is right for how a leaf's ports are divided, as in an order for switches. `throughput: "1/2"` wants each
adapter to keep at least half of its rate under the worst traffic, by the ways above. A whole fat-tree
at 1:1 in every tier has 1, and a balanced dragonfly [about half](../math/dragonfly.md#the-figures-in-the-order-of-a-report): ask
for no more than the design has, which `flightpath make` prints.

It passes only on what is proved. If the lower bound is at least what is wanted, it is a yes, and if the upper one is below that,
a no. If what is wanted is between them, the answer is `cannot be told`, with both, and a check fails. The tolerance is held
against the lower bound too.

With `tolerance: {cables: 2}` in the file the swapped cables pass, and the last line ends with `within the tolerance of 2 cables`.
A tolerance of a throughput or a blocking factor needs both of its figures: while a key is missing for that with all ports for
hosts in use, it does not pass.

Some deviations no number says, as a switch that is gone or has lost all of several cables, or another number of rails. No
tolerance covers these.

**A network in too many pieces, or with hosts that reach no other, is never as intended**, also where each piece by itself is. No
tolerance covers it, whichever ideal it is for and whatever else is off: only somebody who accepts it does. There may be one piece
for each plane, and one for each rail where the file does not ask for a tree or a dragonfly. Cables that are down count as missing
for this. One adapter of a host that is cut off is a cable to count, as long as the host has another. The number of cables is
still there where some can join the pieces. If so many cables are wrong that another network of that shape is nearer, the number
is by that one.

Where somebody has decided that the network is to be as it is, the file says so in `deviationAcceptedBy`, or `--accepted-by` does
for one call. The text is for people: a name, a tool, a reason. The report shows it below the scores, which stay the same, and the
exit code is 0:

```
$ flightpath report examples/networks/swapped.yaml --accepted-by "pillar in row 3"
swapped: InfiniBand NDR, 8 hosts, 12 switches, 64 cables, as the file has it
  radix                         8 (4 of 400 Gb/s for hosts, 4 of 400 Gb/s): leaf-1, leaf-2, leaf-3, leaf-4 and 4 more
                                8 (8 of 400 Gb/s): spine-1, spine-2, spine-3, spine-4
  blocking factor               1:1
  worst-case throughput         1
  hop count                     1 switch between 48 pairs, 3 switches between 448 pairs
  bisection, one way            6400 Gb/s
  bisection (Dally), both ways  12800 Gb/s
  ways                          up and then down; any for bisection (Dally)
  rail-optimized                no: 2 cables to move
                                or the cables are right, and the rails told of host-3 are wrong
                                42 of 48 pairs and 7 of 8 hosts are right
  cables down                   nothing
  cut off                       nothing
  does not fit                  2 cables to move: host-3/hca0 from leaf-2 to leaf-1, host-3/hca1 from leaf-1 to leaf-2
  intended                      shape fat-tree: yes, off by 0 cables
                                blocking factor 1:1: yes, it is 1:1
                                rails 4: no, off by 2 cables, by host-3/hca0, host-3/hca1
                                deviation accepted by: pillar in row 3
```

## In a check

| Exit code | |
|---|---|
| 0 | All that the file wants is so, or within its tolerance, or somebody has accepted that it is not. A file that wants nothing always gives 0 |
| 1 | Something that the file wants is further off than its tolerance, or cannot be told, and nobody has accepted that. The line `intended` has how far off it is, or the key that would tell it, or the bounds between which it is |
| 2 | The command line or the file is wrong |

`shape` wants every cable to fit it, `blocking` the blocking factor to be so at most, `throughput` the worst-case throughput to be
so at least, and `rails` a yes with that many rails. The two in the middle are wanted with all ports in use and as it is.

`--json` prints the same with all names, where a list in the text has four at most and says how many more there are. Every figure
is text, as `"2/3"`, and exact. It is known where `low` and `high` are the same. A cable is its two ends, `a` and `b`, and a list
that is empty is there. `apiVersion` is the version of the form. For each ideal `intended` has:

| Key | Holds |
|---|---|
| `what`, `want` | Which one, and what the file says |
| `is` | `yes`, `no` or `cannot-be-told` |
| `found` | What there is in its place: a blocking factor, a throughput, `none` where there is no such figure and none is missing, as with one switch, or a number of rails |
| `between` | The bounds of a throughput in place of `found` and `off`, as of any figure, where they are not the same |
| `pieces` | In how many the network is, if these are too many for its shape |
| `off`, `unit` | How far off it is, in `cables`, or in `times` the wanted blocking factor or throughput. For `shape` it is the size of a repair, and the least may be smaller. They are not there where no number says it |
| `cause` | The cables or switches by which it is off. For a blocking factor none means every leaf |
| `tolerance` | As the file has it |
| `uncovered` | What the network has that no tolerance covers. Without `found` and `off` it alone is why the answer is no |
| `passes` | Whether a check passes |

**Compare [the codes](#the-codes), and not the text.** These are for people, and their words may change: `detail`, which is
beside a `none` and names the switches, `anyWay`, and all of the report without `--json`. A pair of groups in `worstPair` has
`found` where the cables told the groups, and then each has the name of its first switch.

## The codes

What `--json` has for a program to compare is one of these words. They stay the same where the text report says it in other
words, and a new release may add some.

### Answers

`rails.answer`, `rails.asCabled`, and `is` of `intended`.

| Code | |
|---|---|
| `yes` | yes |
| `no` | no |
| `cannot-be-told` | cannot be told |

### What is intended

`intended[].what`. It is the key of the file.

| Code | |
|---|---|
| `shape` | shape |
| `blocking` | blocking factor |
| `throughput` | worst-case throughput |
| `rails` | rails |

### What it is off in

`intended[].unit`.

| Code | |
|---|---|
| `cables` | So many cables |
| `times` | So many times what is wanted |

### Ways

`ways`. `bisectionOfAll` is by any way in each case, and `hops` of a dragonfly by those with one cable between groups at most.

| Code | |
|---|---|
| `up-and-down` | up and then down |
| `any` | any |

### What no tolerance covers

`intended[].uncovered`.

| Code | |
|---|---|
| `pieces` | More pieces than it is meant to have, also by cables that are down |
| `hosts-cut-off` | Two hosts that are cut off from each other in all planes and rails, or hosts that are cut off by themselves |

### Why there is no figure or answer

`none`, of a network, a figure, `hops`, `rails` and `intended`. Beside `not-told`, `needs` is the key that is missing, and beside
`no-cable` it is the host.

| Code | |
|---|---|
| `not-told` | a key of the file is missing |
| `no-switch` | the network has no switch |
| `no-cable` | a host has no cable |
| `no-tier` | no switch above the leaves |
| `few-ports` | fewer than two ports of adapters |
| `no-rails` | no adapter is told to have a rail |
| `no-pair` | no two hosts to compare |
| `no-cable-up` | no cable up |
| `cut-off` | terminals are cut off from each other |
| `no-up-and-down` | the levels do not give an up and a down |
| `too-large` | too large |
| `bounds` | what is wanted is between the two bounds |
| `unfit` | the network has not what the figure is of |

### What does not fit

`misfits[].why`. `have` is how many there are, and `want` how many most have. For `above-leaves` they are levels.

| Code | |
|---|---|
| `above-leaves` | a terminal on a switch that is no leaf |
| `skips-level` | cables between levels that are no neighbours |
| `other-rate` | cables of another rate than most of their level |
| `other-cables` | more or fewer cables between the two than its neighbours have |
| `other-parents` | more or fewer switches above than most of its level |
| `other-trunk` | more or fewer cables between the two than most of their level |
| `no-child` | no cable down |
| `mixed` | the switches below it are not joined to the same switches |
| `crossed` | not joined to exactly one switch in each part below |
| `other-routers` | a group with more or fewer routers or leaves than most |
| `other-spines` | a group with more or fewer spines than most |
| `other-trunk-in-group` | more or fewer cables between two switches of a group than most have |
| `no-place` | cables where the shape has none |
| `other-rate-of-kind` | cables of another rate than most of their kind |
| `other-global` | more or fewer cables to other groups than most |
| `groups-not-joined` | no cable between two groups |
| `uneven` | more or fewer cables between two groups than an even spread has |
| `out-of-network` | a cable out of the network |
| `no-switch` | a cable without a switch at either end |
| `host-at-switch-port` | a host at a port that is for switches |
| `to-itself` | a cable from a switch to itself |
| `switch-at-host-port` | a switch at a port that is for hosts |
| `same-level` | a cable between switches of one level |

### What a bound rests on

`lowBy` and `highBy`. Where there is no lower bound, `lowBy` says why.

| Code | |
|---|---|
| `rate` | no terminal sends more than its rate |
| `cut` | the maximum flow across the cut named |
| `trees` | traffic split over trees that each reach every terminal |
| `shortest-ways` | the largest channel load with traffic spread over shortest ways |
| `throughput` | the worst-case throughput times what half of the terminals inject |
| `twice-throughput` | twice the worst-case throughput times what half of the terminals inject |
| `all-cuts` | the least over all cuts, by the count of leaves and terminals |
| `cut-off` | terminals are cut off from each other |
| `halves` | the capacity of a cut in halves that was found |
| `too-large` | nothing: the fabric is too large to spread traffic pair by pair |
| `random-router` | each packet by a random router or leaf first, over at most one global cable each time, or two where none is up between the two groups |
| `two-global-cables` | each way that is not direct takes two global cables |
| `direct-cables` | the capacity of the cables between the two groups |
| `even-split` | traffic split over the cables between the two groups by their capacity |
| `split-group` | nothing: a group hangs together only by other groups |
| `worst-case` | the worst-case throughput, which holds for any traffic |
| `no-way` | nothing: between two groups, or parts of groups that only others join, there is no way over two global cables |
| `unlike-routers` | nothing: with as many cables between each two groups the routers or spines of a group have unlike numbers |
| `twice-one-way` | twice the bisection one way |

### Kinds of rails

`rails.kind`, of a yes.

| Code | |
|---|---|
| `rail-optimized` | Every two leaves of a plane have a way up and then down |
| `rail-only` | Two leaves have a way exactly if they share a rail |

### What makes a no on rails

`rails.faults[].rule`.

| Code | |
|---|---|
| `impossible-numbers` | numbers that the host cannot have |
| `planes-joined` | two planes joined |
| `no-cable` | no cable |
| `rail-on-several-leaves` | one rail on several leaves |
| `group-on-different-leaves` | hosts of a group on different leaves |
| `leaf-of-several-groups` | a leaf serves several groups |
| `other-rails-on-leaf` | a leaf with other rails for one host than for another |
| `all-on-one-leaf` | all rails on one leaf |
| `not-asked-for` | not the rails that were asked for |
| `leaves-not-joined` | leaves not joined as either kind |
| `switch-down` | a switch that is down |

### What is not told of rails

`rails.missing[].what`, of the `host` beside it.

| Code | |
|---|---|
| `numbers` | The rails of its adapters |
| `planes` | Their planes |
| `host-kind` | Which rails and planes a host of its kind has |
| `has-rails` | Whether it has rails at all |
| `groups` | The groups of the hosts that were found together with this one |
| `no-pair` | Nothing is missing, but no two hosts can be compared |

### Why there is no list of moves

`rails.list.none`.

| Code | |
|---|---|
| `groups-not-told` | the groups have to be told |
| `not-aligned` | with each number on a leaf that has most of it, as far as was tried, the rails are not aligned |
| `no-room` | a leaf has no room for the ports that would go to it |
| `alone` | a host has no other in its group that would show where its ports belong |
