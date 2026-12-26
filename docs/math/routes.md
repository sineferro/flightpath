# Loads and deadlocks of real routes

The package `topology` says what cables can carry with ideal routing. `topology/routes` takes the forwarding tables that a subnet
manager has really set, and says which cables are the bottleneck of a pattern of traffic, and whether the ways can deadlock. It
runs no subnet manager and no network, and names only switches, ports, terminals and cables.

## The model

- A *flow* goes from one terminal to one LID of another, on the one way that the tables give, for ever. All flows have the same
  weight. An amount of data that is twice as large is the same flow given twice.
- A cable carries its data rate in each direction; one direction is a *channel*. A switch carries whatever its ports can.
- Rates are *fluid and steady*. There are no packets, headers, credits, queues or latency, and congestion does not spread.

**A real network is worse** where a full cable holds back packets for others behind it, which is called head-of-line blocking,
congestion spreading or tree saturation ([Pfister05](sources.md#pfister05), sections I and II; [Dally04](sources.md#dally04),
15.5.1), and by headers and by the time between rounds. Its switches share a cable by port and lane and not by flow: single flows
may then have more than their max-min fair rate, and others less. With adaptive routing the tables do not say the way, and nothing
here holds, nor does the theorem on deadlocks: there a cycle is allowed under conditions ([Dally04](sources.md#dally04), theorem
14.1). [Look for it](#what-the-files-do-not-tell) first. No figure is by itself a forecast of a measured one:
[M4 to M8](predictions.md#the-model-itself) make some of one, with a rule on top that a measurement may refute.

## The figures

| Figure | In one sentence | Source |
|---|---|---|
| Way, fault | The tables are followed: no entry, a port without a cable or to another terminal, a loop, or more switches than the shortest way has | |
| Load | The number of flows in a channel | [Hoefler08](sources.md#hoefler08), 3.1, where it is the congestion factor |
| Equal | The least of rate over load: the most that all flows can have if all have the same | maximum concurrent flow ([Shahrokhi90](sources.md#shahrokhi90)), here on fixed ways |
| Kept | Equal over what the cables at the terminals alone would allow, so at 1/2 it takes twice as long. Whether for the routes or for the count of cables it does not say | ours |
| Kept by the worst | The least, over all flows, of the share in the fullest cable on the way over the lower share in the two at its ends. The share in a cable is its rate over its load, and not the fair rate | ours |
| In step | The time that the cables at the terminals alone would need for all rounds, one after the other, over that with all cables | [Hoefler08](sources.md#hoefler08), 5.1, adds up the fullest cable of each round. To divide by what the terminals need is ours |
| Max-min fair rate, bottleneck | No flow can have more without one that has no more getting less; its bottleneck is a full channel in which none has more | [Bertsekas92](sources.md#bertsekas92), 6.5.2, page 526 |
| Effective bisection bandwidth | The mean over random bisections, each half sending in pairs to the other, of rate over the load of the fullest cable on each pair's way | [Hoefler08](sources.md#hoefler08); [Hoefler09](sources.md#hoefler09), IV.A |
| The same at fair rates | As above, with each pair at its max-min fair rate | ours; never lower |
| Cycle | The shortest cycle of the channel dependency graph on virtual lanes: a credit loop | [DallySeitz87](sources.md#dallyseitz87), section II |

"Ours" means that we made the definition and know of nobody who has it. We did not search all that was written on it.

**Fair rates** are found by progressive filling: all flows rise alike until a channel is full, those in it are held, the others go
on. Rates are max-min fair exactly if each flow has a bottleneck ([Bertsekas92](sources.md#bertsekas92), proposition on page 527),
and `routes.TestFairIsFair` holds every result to that. Arithmetic is in fractions, so they are exact. The first flows held have
Equal. Every fair rate is at least the pair's rate over the load of its fullest cable, as what a channel has left for each flow
never falls when flows are held at a lower rate: so the second kind of bisection is never below the first.

**Against the ideal.** Let a pattern give all flows the same rate, as high as the terminals allow. The routes carry the part Kept
of it, and ideal routing a part between the worst-case throughput T of the [fabric](topology.md) and 1. So the share of the ideal
that the routes keep is between Kept and Kept / T, and is Kept itself where T = 1. `Network.Fabric` gives that fabric, and
`Load.OfIdeal` has Kept / T, or 1 where Kept is above T.

**A slow terminal hides the routes from Kept**, which is about a pattern that ends with its slowest flow. Two leaves with t0 t1
and t2 t3 have one spine and all cables rate 1. t0 sends to t2 and t1 to t3, both over the one cable up: Equal is 1/2, and so is
Kept. Now let t0's cable have rate 1/2. Equal is still 1/2, but t0 could have no more by any routes: Kept is 1, and nothing seems
to be wrong. t1 still has half of what it could have, and Kept by the worst is still 1/2. In the network of 72 terminals below,
with a cable out, minhop and one adapter at a quarter of its rate, all 71 rounds of the shift have Kept 1. By the worst it is 1/2.

- A terminal's rate counts only in the figure of its own flows, as loads come from the tables alone. So a slow one hides no other.
- At fair rates no flow has less than this part of what its own two terminals would leave it, as it has at least the share in its
  fullest cable.
- It is at most Kept: the flows in the channel with the least share have Equal, and their terminals leave them at least the least
  that any does. If all terminals leave their flows the same, both are one.

**All-to-all in sum does not see the order of the ranks**, as every order gives the same flows. It is what an all-to-all keeps
whose messages are all under way at once. If each round waits for the last, the order counts: on the whole network of 72 terminals
below ranks at random keep 1 in sum, and 0.316 in step.

**The effective bisection bandwidth** takes a pair's rate as rate over load, adds up a bisection's pairs, and divides by what they
would have if each were held by its slower terminal alone. At one rate B and with P terminals that is the fraction of B P/2 in
which [Hoefler09](sources.md#hoefler09) gives it (IV.A, with the inverse in its formula), and what the authors' program
[ORCS09](sources.md#orcs09) 1.1 adds up (`get_acc_bandwidth` in `statistics.cpp`). [Hoefler08](sources.md#hoefler08), which
brought the figure in, prints for a pattern the mean of the loads themselves (3.2.4). Its own plots are of bandwidths, so the
inverse is meant and only not printed. One over the mean of the loads of each bisection would be another and lower figure: 0.758
for 0.846. A terminal is in an order only once, and of an odd number one is left out in each bisection.

## Patterns

A pattern is rounds of pairs of ranks; an order of ranks puts them on terminals: host by host, round-robin, or any list. Each
rail has an order of its own, and several are laid at once. Any other pattern can be given as flows. With an LMC above 0 a pattern
takes the first LID of each receiver; flows can name the others.

Rails that are subnets of their own number their LIDs alike, and each needs a `Network` of its own. A LID that is there twice is
an error. Only rails within one subnet are laid at once.

| | Rounds |
|---|---|
| All-to-all by linear shift | p - 1: in round k rank i sends to i + k mod p ([Thakur05](sources.md#thakur05), 4.3, for p that is no power of 2) |
| Allreduce by ring | 2(p - 1), all alike: i sends to i + 1 mod p ([Patarasuk09](sources.md#patarasuk09)) |
| Allreduce by recursive doubling | log2 p: ranks 2^k apart exchange; what is above a power of 2 is folded in before and out after ([Thakur05](sources.md#thakur05), 4.5; the fold is that of 4.4, where the ranks with odd numbers go on) |
| Nearest neighbours | one: both neighbours in each of 2 or 3 dimensions, on a grid that closes on itself |
| Random permutation | one: drawn from all alike; a rank that draws itself is silent |

Random draws come from a seed by SplitMix64: the step is that of [Steele14](sources.md#steele14), and the mixing that of
[Vigna15](sources.md#vigna15). A number below n is drawn as in [Lemire19](sources.md#lemire19), algorithm 3, so that none is more
likely. An order is shuffled by the method of Fisher and Yates in the form that fills a list from its beginning. So a seed gives
the same everywhere and for ever, and `routes.TestSplitMix` and `routes.TestPermutation` hold the two to it.

## A worked example

Two leaves with terminals t0 t1 t2 and t3 t4 t5, one cable from each to one spine, all at rate 1. The flows are t0 to t3, t1 to
t4, t2 to t1, t5 to t3, and t0 to t4.

- The cable up from the first leaf has three flows, more than any other but the one down to the second leaf, which has the same
  three. Equal is 1/3. t0 sends twice, so its own cable would allow 1/2: Kept is 2/3.
- All rise to 1/3, where both cables are full. t5 to t3 goes on alone in the cable to t3, which has 2/3 left, and is held there.
  t2 to t1 goes on to 1 and is held by its own cable.
- So the fair rates are 1/3, 1/3, 1, 2/3, 1/3.

## Deadlock

A packet holds the buffer of one channel on one virtual lane while it waits for the next. The graph has an arrow from each lane to
each that some packet in it may want next. Lanes come from the service level of the packet and the SL2VL table of the switch, by
port in, port out and level ([Schneider16](sources.md#schneider16), section II). **Without a cycle no deadlock can be**: number
the lanes along the arrows, and the packet in the highest lane that is occupied has nobody before it. This is theorem 1 of
[DallySeitz87](sources.md#dallyseitz87), for ways that are fixed and terminals that take what arrives. **A cycle says that a
deadlock may be possible**, given enough traffic at once. The theorem has it both ways, but later work has routings with a
cycle whose deadlock no traffic reaches ([Schwiebert01](sources.md#schwiebert01); [Domke11](sources.md#domke11), section III;
[Dally04](sources.md#dally04), 14.3.1). Those are about wormhole routing. InfiniBand's switches pass on whole packets by credits,
for which the first half of the theorem holds as well, and we do not know whether such a cycle can be there. So no cycle is a
proof, and a cycle is a warning.

**Replies go back at the level of the request.** A reliable connection sends acknowledgements and the data of RDMA reads against
the direction of the request. The two ends of a connection that Linux's connection manager makes use one level: that of the path
record from the side that connects. The other side takes it from the request (`cm_format_paths_from_req` in
`drivers/infiniband/core/cm.c`, by `cm_init_av_by_path` and `ib_init_ah_attr_from_path` in `sa_query.c`; read in v6.12). The first
asks for a path with the reversible flag (`cma_query_ib_route` in `cma.c`). OpenSM sets that flag in the answer if there is any
path back, and does not look whether it has the same level (`pr_rcv_get_lid_pair_path` in `osm_sa_path_record.c`). An engine
that gives the two directions different levels, as dfsssp does, has then not looked at the way of the replies.

So `Deadlock` first takes each way at its own level. If that is free, it adds each way at the level of the way back, and
`Cycle.Replies` says that the cycle is there only with those. A program that has each side ask for its own path sends all that
leaves a side at the level of that way, replies too, and only the first part is about it. Open MPI's openib does so if it is
told to ask (`btl_openib_connect_get_pathrecord_sl`; read in 4.1, and 5 has no openib). A program that uses one fixed level for
all does as if there were no levels: give `Parts.SL` as that.

- A switch without an SL2VL table counts as having one lane. Lanes only part what waits, so a cycle there may be a false alarm,
  and none is missed. `Cycle.NoTable` names those switches in the cycle. If path records have levels other than 0, or the manager
  runs with QoS, a table was most likely not read. If the manager gives levels and sets no tables, this is what it comes to: LASH
  without QoS is such.
- A row that is used and missing in a table is `ErrNotTold`, and so is a level that nobody gave where there are tables.
- Cables at terminals are in no cycle, if terminals take what arrives. One that takes no more requests until it has sent its
  replies is outside of this.
- A loop in the tables is a cycle too. A way that ends before its goal counts as far as it goes, so tables with holes may have no
  cycle only because of these: look at `Faults` first.

*Not covered*: multicast; management packets on VL15; packets to the switches themselves; the time in which some switches have
new tables and others old ones; adaptive routing; Ethernet with pause by priority. Switches may drop a packet that waited too
long, which ends a deadlock with a loss; that is not counted as freedom from it.

What a loss does is a question to the manager, which makes the new tables. With `route` standing for it:

```go
for i := range parts.Cables {
	rest := parts
	rest.Cables = slices.Delete(slices.Clone(parts.Cables), i, i+1)
	n, err := routes.New(route(rest))
	if err != nil {
		return err // such as a terminal without a cable
	}
	cycle, err := n.Deadlock()
	// ...
}
```

## Where the tables come from

| | |
|---|---|
| Topology, LIDs, LMC, rates | `ibnetdiscover` |
| Forwarding tables | `opensm-lfts.dump` of OpenSM, written with log flag 0x40, or `ibroute` for one switch after the other |
| SL2VL tables | `opensm-sl2vl.dump`, written if OpenSM sets any |
| Service levels | path records as `saquery` prints them, for each pair of LIDs; needed where the manager sets SL2VL tables, and refused to be guessed |

OpenSM's `opensm-subnet.lst` has no LMC and no speeds above HDR, so it is not read. `Description` has the names that nodes give
themselves. A file whose last line does not end was cut off, and is refused.

## What the files do not tell

- **Which engine ran.** If the one that was asked for fails, OpenSM goes on to the next in its list and last to minhop. updn that
  finds no roots, and ftree on what is no fat-tree, end so. The log says it with flag 0x02, which is on by default: `minhop tables
  configured on all switches` (`osm_ucast_mgr_process`). The console's `status` has `Routing Engine`. With `no_fallback` in the
  list of engines nothing takes its place.
- **Adaptive routing.** OpenSM 3.3.24 has none. NVIDIA's own turns it on by an engine such as `ar_ftree` in `routing_engine`, by
  `ar_mode`, and by level with `ar_sl_mask`. A switch says it itself: `smparquery ARInfo <lid>` prints `AR Status`. This is from
  [a guide of the HPC Advisory Council][ar]; we have not seen it on a switch.
- **All levels of dfsssp.** Where it has lanes left, it spreads what one lane could hold over a range of levels, and draws one
  of them for each question (`get_dfsssp_sl` in `osm_ucast_dfsssp.c`). Path records are one draw, and the next connection has
  another. For requests alone that changes nothing: a part of what has no cycle has none. With replies one draw may be free and
  the next not. To judge all of them, give in `Parts.SL` the first level of the range for each: without a cycle there no draw
  has one, and with one some draws have it. The log has the ranges, as the lanes side by side with the same number after
  `Approx. #paths per VL (after balancing)`.

[ar]: https://hpcadvisorycouncil.atlassian.net/wiki/spaces/HPCWORKS/pages/1639186443/Adaptive+Routing

## What OpenSM makes of some networks

OpenSM 3.3.24 on ibsim, as kept in the tests. `make opensm` runs it again.

**72 terminals** on 12 leaves with 6 spines, 1:1, ranks leaf by leaf: the least that a round of the linear shift keeps, the
rounds of 71 that keep all, what all-to-all keeps in sum and in step, and the effective bisection bandwidth over 200 bisections,
whose standard error is 0.004.

| | Worst round | Free rounds | All-to-all in sum | In step | Effective bisection |
|---|---|---|---|---|---|
| ftree, updn, minhop, dfsssp: whole | 1 | 71 | 1 | 1 | 0.846 |
| One cable out: updn | 1/2 | 10 | 71/132 = 0.538 | 0.538 | 0.741 |
| One cable out: minhop | 1/2 | 6 | 71/132 = 0.538 | 0.522 | 0.816 |
| One cable out: dfsssp | 1/3 | 5 | 71/126 = 0.563 | 0.473 | 0.811 |
| One cable out: ftree | refuses, and minhop takes its place | | | | |

The worst cable leads down to the leaf that lost one. With updn and minhop two of its six terminals get all that they receive from
other leaves over it. The worst-case throughput of that fabric is 5/6, so these routes keep between 71/132 and 71/110 of what
ideal routing would, and those of dfsssp between 71/126 and 71/105.

Whole, all four have the same figures, though not all the same tables: they only count how many ways share a cable, and so do not
tell these engines apart. With a cable out dfsssp is best for all-to-all in sum and worst if its rounds go in step, updn is best
in step, and minhop is best for random halves. The table does not carry the last, as 0.816 and 0.811 are too close: over 10000
bisections it is 0.818 against 0.814, each with a standard error of 0.001 or less (`routes.TestCloseBisections`).

**Deadlock**, as the shortest cycle. The ring and the torus have a terminal at each switch, the dragonfly 9 groups of 4 routers
with 2 each. dfsssp is judged by the first level of each range: none is for every draw, and a cycle for some. The draw that is
kept of the ring is free with replies too.

| | Ring of 6 | Torus 5 x 5 | Dragonfly of 72 |
|---|---|---|---|
| minhop | 6 | 4 | 4 |
| dor | | 5 | |
| updn, one group as roots | | | none |
| updn without roots | | | falls back to minhop |
| dfsssp with QoS, requests alone | none | none | none |
| dfsssp with QoS, with replies | **6** | **4** | **4** |
| lash with QoS, with replies too | none | none | none |
| torus-2QoS with QoS, with replies too | | none | |
| lash without QoS | 6, on one lane | | |

lash and torus-2QoS gave each pair one level both ways. For lash OpenSM's documents promise that ([OpenSM](sources.md#opensm)),
after [Skeie02](sources.md#skeie02). For torus-2QoS it is what we saw. On the 72 terminals above dfsssp needs one lane only, and
is free with replies too.

## Size

All-to-all of 1296 hosts on 8 rails is added up in less than a second. For 11664 terminals on three tiers a permutation takes
20 ms, a look at all ways less than a second and the search for a deadlock some seconds, or some 20 with eight levels on lanes of
their own. What would pass more than 2^30 cables is `ErrSize`.

Path records are read as a stream, and one byte is kept for each pair of LIDs. saquery prints some 560 bytes for each. Those of
2900 terminals, 4.9 GB, take 9 seconds. The input may have up to 4096 bytes for each pair of LIDs in the network.

## Known results that this rests on

- On a full fat-tree the linear shift is free of contention if the way up is chosen by the number of the receiver, and ranks are
  in the order of the leaves: [Moody09](sources.md#moody09) has the proof for two levels (3.4) and for three (4.4), where the
  highest switches have ports left over, and says without a proof that it holds for full ones too (3.5 and 4.5).
  [Zahavi10](sources.md#zahavi10) has the routing. What an exchange of ranks does is ours: `routes.TestShiftOnAFatTree` finds it,
  and finds that on two tiers with three leaves or more two ranks exchanged halve it, unless they are at the same place in two
  leaves. With two leaves no exchange does. On three tiers, of which `routes.TestShiftOnThreeTiers` goes through one with 16
  terminals, exchanged ranks are harmless only if their leaves are at the same place in their pods too.
- dfsssp, the routing that spreads ways over lanes until no lane has a cycle: [Domke11](sources.md#domke11).
