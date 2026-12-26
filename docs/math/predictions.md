# Predictions

A model is worth as much as the ways in which it could be shown to be wrong. This page has claims about networks that follow from
[the figures](figures.md), each with the measurement that would refute it, and says what a refutation would hit: the model, or
only what it was told.

**We measured none.** What we have are proofs about a model, and agreement with sizes and rates that others printed. One
measurement in print is close to M4 and M7 ([below](#what-a-shared-cable-leaves)). If you
have a network or a packet simulator and try one of these, please [tell us](../../CONTRIBUTING.md) the outcome, above all if it is
no.

## Before any of them

- The cables, rates and tables are those of the network at that time, read from it and not from its design. The rate is that at
  which a cable runs: one with four lanes that came up with one is a common fault.
- **Static routes**: adaptive routing, and anything else that moves a flow while it runs, is off. Where a claim holds without
  this, or is about another routing, it says so.
- All terminals have one rate, and all cables between switches have it too, but where the claim says otherwise.
- Nothing else uses the network, or it is measured first and taken away. Packets that manage it, acknowledgements and other
  answers count as traffic too.
- "Rate" is the data rate of [What a cable carries](rates.md), with the headers of packets in it. Clocks may be off by some 0.01
  %, so a limit is passed only by more than 0.1 %.
- **What is near a figure is measured against one pair alone**, on the same network while it is idle, with messages of the same
  size, of 1 MiB or more. The programs and the adapters also take their part: in [Hoefler08](sources.md#hoefler08), 3.2.3, one
  pair alone had 630 MiB/s, far less than the cable could carry.
- The tolerance is written down before the measurement. Those here are our choice, and no measurement of ours stands behind them.

### What a shared cable leaves

M4 to M8 forecast what a program sees, which no other figure does, and need one rule more than the model: **where one pair alone
gets the rate g, n flows on one cable get g/n each.** The model does not say that. If g is below the rate C of the cable, as it
was for those 630 MiB/s, the model has g or C/n, whichever is less, and so more. The rule is an observation of
[Hoefler08](sources.md#hoefler08), 3.2.3. On random halves of 512 nodes it gives 315, 210 and 157.5 MiB/s for 2, 3 and 4 flows on
a cable, and figure 4 there has 281, 181 and 134, which is 11, 14 and 15 % less. So M4 is at the edge of its tolerance where many
flows share a cable. If one of M4 to M8 fails, look at this rule first.

## The model itself

These can fail although every input is right. They are the real test. M1 to M3 need a routing that is made for them, so a packet
simulator is the place for them. **Paced to t** means that each terminal sends t times what the pattern asks and no more. If more
is offered, the cables share it in their own way, and a pair may get less than t although all together have it.

| | Claim | Rests on | Refuted by |
|---|---|---|---|
| M1 | **What the trees promise can be done.** On a tree, let each packet go by one of the trees of theorem 1, each tree with its part of the packets of every pair. Then every pattern in which no terminal sends or takes more than its rate, paced to the sum of the parts, is carried, whatever is damaged and whatever the rates. That sum is the lower side of T where the report gives trees as the reason. The program does not print the trees and their parts: they have to be worked out again, by the rule of theorem 1 | [Theorem 1](topology.md#bounds) | A queue in a switch that grows for as long as the pattern lasts, paced to 95 % of that sum |
| M2 | **A dragonfly by random routers keeps its bound, and by random groups it does not.** In a balanced one of the largest size with p = 2, 3 and 4, let each packet go first to a random router, any of all, and then on, both times by minimal ways. Any pattern paced to 9/17, 19/37 and 33/65 is carried. For p = 3 and 4 there is [a pattern](dragonfly.md#proofs) of which detours by a random group carry 19/54 and 33/128 at most | [The two paragraphs on it](dragonfly.md#proofs) | A queue that grows with the first paced to 90 % of its figure, or that pattern carried above the second |
| M3 | **The layout counts.** Take six routers in 3 groups with one terminal, one local and two global cables each. If both cables between two groups are at the same routers, there is a pattern of which no routing carries more than 3/4. Call the routers A0, A1, B0, B1, C0 and C1, with two cables each from A0 to B1, from A1 to C0 and from B0 to C1. The pattern is A0 to A1, A1 to B0, B0 to B1, B1 to C0, C0 to C1 and C1 to A0. If they are at different ones, each pattern is carried whole by some split over fixed ways | `dragonfly.TestExactWorstCase`, which goes through all traffic | More than 3/4 of that pattern in the first layout; or a queue that grows in the second, by the split that a linear program gives for the pattern, paced to 95 % |
| M4 | Large messages between the pairs of random halves get a mean rate from 15 % below to 5 % above the effective bisection bandwidth, over the same 100 halves or more | `routes.Network.EffectiveBisection`; [the rule](#what-a-shared-cable-leaves) | A mean outside |
| M5 | Where the figure at fair rates and the one by load alone differ by 5 % or more, the measurement is nearer to the first | the same | It being nearer to the second by more than twice the standard error over the halves |
| M6 | **Order.** If the effective bisection of one routing is at least 1.1 times that of another on the same cables, the measured one is higher too | the same | The other being higher by more than twice the standard error over the halves |
| M7 | On a full fat-tree of two tiers with three leaves or more, d-mod-k routing and ranks in the order of the leaves, each round of a linear shift takes the time of one pair alone, within 10 %. With two ranks exchanged that are at different places in their leaves, or in one leaf, some round takes 1.7 to 2.5 times as long. With two at the same place in two leaves none does. With two leaves no exchange slows a round, and on three tiers other exchanges do: `routes.TestShiftOnThreeTiers` | [Moody09](sources.md#moody09), 3.4 and 3.5, for the first; `routes.TestShiftOnAFatTree` for all; [the rule](#what-a-shared-cable-leaves) for how much longer | A slower round of the first or the last, or none such of the second |
| M8 | An all-to-all in rounds, each beginning when all have ended the one before, takes the time that its terminals need over In step, within 15 %. The messages are so long that to wait for all takes less than 1 % of a round | `routes.Network.InStep`; [the rule](#what-a-shared-cable-leaves) | A time further off |

## Limits

Each of these is arithmetic once the rates are right and the cables are those that were listed. **A refutation hits the table of
rates or the list, not the theorem.** For that they are good: they find a cable that is not where it should be.

| | Claim | Rests on | Refuted by |
|---|---|---|---|
| L1 | No cable carries more in one direction than its data rate: 54.5 Gb/s for FDR with four lanes and 32 for QDR, not 56 and 40 | [The table of rates](rates.md#the-table) | Port counters above it |
| L1b | A cable can be filled up to that rate. If streams of large packets are added until the port's counter rises no more, it stands at 99 % of the data rate at least, with headers. For EDR with four lanes that is more than the 97 Gb/s that some tables have. On Ethernet add the 20 bytes between two frames, which the counters leave out | the same | A cable that ends lower with hosts that together send more over other cables at the same time |
| L2 | What a set of terminals sends to another is never more than their Flow by any way, with adaptive routing too. Flow *up and down* is a limit only where the routing goes up and then down, as OpenSM's ftree and updn do | `topology.Fabric.Flow` | More arriving over a time in which the buffers of the switches are nothing |
| L3 | From L2: if all terminals on one side of the cut that the report names send to the other as much as those can take, evenly, the slowest keeps the upper side of T at most. The ways are as in L2 | `topology.Fabric.Throughput` | The slowest keeping more |
| L4 | If flows of a pattern run at once, the slowest gets Equal at most. In a dragonfly in which the two groups with the fewest cables between them send to each other by minimal ways, neither keeps more as a whole than the upper side of Pair | `routes.Load.Equal`, `dragonfly.Dragonfly.Pair` | Every flow above the first, or the group above the second, over the same seconds |

**Why L2 names the ways.** Take 3 spines and four leaves, A and B with 3 terminals and C and D with one. A has 2, 0 and 1 cables
to the spines, B has 0, 2 and 1, and C and D have one to each. Up and down A sends 1 to B. By way of C and D it sends 3.

## What was read from the network

These test that the tables, the levels and the numbers of the ports were read rightly. The first is the one to begin with.

| | Claim | Rests on | Refuted by |
|---|---|---|---|
| R1 | If each flow of a pattern sends as many bytes, the bytes that a port counts, less those while idle and less the answers to what goes the other way, are in the ratio of the loads | `routes.Network.Load`, `routes.Network.Way` | A port off by more than 2 % of the fullest, with no packets sent again. A trace alone is no test, as it reads the same tables |
| R2 | Where hosts of a rail-aligned group send only between ports with one number and plane, the cables up from their leaves carry none of it | [Conditions 1 to 4](rails.md#the-words) | Bytes of that traffic on a cable up |
| R3 | A network whose tables and levels have no cycle never has a credit loop, whatever the traffic between terminals, as long as these take what arrives and the tables stay. Each packet goes at the level that was judged, and replies at that of the request. Multicast and packets to the switches themselves are left out. With dfsssp the levels are to be [the first of each range](routes.md#what-the-files-do-not-tell) | [DallySeitz87](sources.md#dallyseitz87), theorem 1; `routes.Network.Deadlock` | Ports of a cycle of switches that all still wait without credits after all senders have stopped and the terminals have taken what came. While they send, a cable that is full by itself also makes ports wait, and packets may be dropped there |

A cycle that is found is no prediction that a deadlock will come. Many networks run for years with one.

## What is not claimed

Nothing here says how long a message takes, how fast a job trains, what a switch does while a queue fills, or how good adaptive
routing or congestion control is. M4 to M8 are the exception for the first, for long messages and one pattern at a time. So
nothing is claimed of a dragonfly as most run, with adaptive routing. The lower side of T holds for a routing that is made for it.
A network with another one that keeps less refutes nothing: it shows what its routing costs.

## What agrees already

- Of 16 designs with two tiers that NVIDIA printed the plan has the same numbers for 15, and for one fewer spines. 4 with three
  tiers agree if the plan is told to take no more cables up than ports in use: [Published designs](rails.md#published-designs).
- The sizes and factors of 7 dragonflies in papers: [Published machines](dragonfly.md#published-machines), with what does not
  agree.
- What is known of OpenSM's engines comes out of the tables that they made for simulated switches (`routes.TestOpenSM`): with
  ftree on a whole tree each round of the shift is free of contention, and lash and torus-2QoS have no cycle. Flightpath works out
  no routes, so there is none to compare with OpenSM's.

These could have failed. But they compare arithmetic with arithmetic, and are no measurements.
