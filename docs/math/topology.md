# The figures of a fabric

The package `topology` takes switches, terminals and cables, and works out what the network can carry. This page has the
definitions and the proofs that the code rests on, and says of each whether it is ours. [The index](figures.md) has every figure
with its source, its function and its tests, [the sources](sources.md) are listed with what we read of them, and
[predictions](predictions.md) has what a real network would have to do to prove us wrong.

**All figures are capacities.** No routing by the ways that a figure is for can better it, and a real one may do worse: with
static routes a fabric at 1:1 can still put several flows on one cable ([Hoefler08](sources.md#hoefler08); see [Loads and
deadlocks](routes.md)). They say nothing about latency, congestion or packet headers.

## The model

- A *terminal* is one port of an adapter, with one cable to one switch. A host may have several. Terminals pass on no traffic.
- A *cable* carries its rate in each direction at once. Every figure is for **one direction**, but for the second bisection
  bandwidth below, whose authors add both. A cable that works in one direction only is left out: here one is up or down.
- A switch carries whatever its ports can. A director switch is a fabric inside, which is not seen.
- Rates are data rates, after line coding and forward error correction, as whole fractions. [What a cable carries](rates.md) has
  them by technology, with how each comes about and what of that is not known.
- *Levels are told*: 1 for a leaf, more towards the core. Cables alone cannot tell a leaf without terminals from a core switch.
  Where a level is missing, or a cable joins two switches of one level, all that goes up and then down does not exist, and an
  error says why.
- *Up* and *down* also say whether a cable works. Shape and levels are those of all cables. What can be carried is that of the
  cables that are up, between the terminals that are up.
- *A terminal that is down* sends and takes nothing: throughput, bisections, flows and blocking factors are those of the others.
  Hop counts and islands are about who reaches whom, so there it is cut off from all: each pair that it is in counts as cut
  off, and it is an island by itself. The shape counts it, as it does cables that are down.
- *Attached or full.* All figures are for the terminals that are attached, so a fabric at 4:1 that is a quarter full can
  have a throughput of 1. For the full one give a terminal for each port that is meant for one, as
  [the report](../guides/fabric-report.md) does.
- A port that is split into planes which share no switch is a terminal in each plane.

*Ways*: `AnyWay`, or `UpDown`, which goes up any number of levels and then down, as up*/down* routing does
([Schroeder91](sources.md#schroeder91), where the levels come from a spanning tree. Here they are told). In a damaged tree a way
that goes up twice can hide a bad cable, so for trees `UpDown` is the figure to look at. **It is no limit for routing that goes up
more than once**, where a tree is damaged or uneven: three leaves with two terminals each and with 2 and 0, 1 and 1, 1 and 1
cables to two spines have a throughput of 1/2 up and then down, and of 3/4 by any way (`topology.TestAnyWayIsMore`). For a
dragonfly only `AnyWay` exists.

## The figures

| Figure | What it is | Exact |
|---|---|---|
| Radix | Ports as configured, by rate. Never counted from cables | as told |
| Tiers | The highest level | as told |
| Hop count | *Switches* on the shortest way: 1 on the same leaf, 3 over a spine. Largest, and pairs for each value | always |
| Blocking factor of a leaf | Rates below over rates of the cables up | always |
| Flow | The most that a set of terminals can send to another, however it is split | always |
| Worst-case throughput | See below | if proved, else two bounds |
| Bisection bandwidth | See below, two forms | if proved, else two bounds |
| Islands | What no way joins | always |

A blocking factor does not see where the cables go. A leaf with 4 terminals and 4 cables up has 1:1, also if all four go to one
spine that has a single cable to each other leaf. This is the blocking factor of [Solnushkin13](sources.md#solnushkin13), section
3. [AlFares08](sources.md#alfares08), 2.1.2, has "oversubscription" for the whole network, which is nearer to 1/T below. The two
words are used for both.

**Flow.** One node for each switch, an arc each way for each cable, an arc from the source to a switch with the rates of the
senders there, one from a switch to the sink with those of the receivers. The maximum flow is the least cut
([FordFulkerson56](sources.md#fordfulkerson56), section 1), and it is found by the method of Dinic
([Dinitz06](sources.md#dinitz06)). All is in whole numbers of a common unit, so it is exact. For `UpDown` each switch is two
nodes, *going up* and *going down*, with an arc without limit from the first to the second; cables lead up between the first and
down between the second. A direction of a cable serves one of the two only, so this is again one flow.

**Worst-case throughput** T is the largest part t <= 1 so that t D can be carried for every traffic matrix D in which no terminal
sends or receives more than its rate (the hose model, [Duffield99](sources.md#duffield99), [Fingerhut97](sources.md#fingerhut97)).
It is the part of its rate that each terminal keeps under the worst traffic, with ideal routing. T = 1/4 is what one would call
4:1. It is the worst case over all traffic: most patterns keep more. The definition is that of [Jyothi16](sources.md#jyothi16),
II-A, but that they let t pass 1, for a network that could carry more than its terminals send. Here it ends at 1, as no terminal
has use for more. The worst-case throughput of [Towles03](sources.md#towles03) is another figure: it belongs to a routing that is
fixed before the traffic is known, and so is never more than T.

**Bisection bandwidth**, with N terminals:
- `Bisection`: the least flow from floor(N/2) terminals to the others, over all such halves. Switches fall where they cost
  least.
- `BisectionOfAll`, that of [Dally04](sources.md#dally04), 3.1.3: the least capacity of the cables between two parts of the whole
  network, where neither the whole nor the terminals differ by more than one, and the part that is larger by one has the terminal
  more where their number is odd too. Both directions are added. It is at least twice the first and can be more: 4 leaves with 2
  terminals and one cable to each of 4 spines have 4 and 16, where the first is all that half of the terminals can send.

The first is as others have it who divide the end devices ([Merchant25](sources.md#merchant25)); that N may be odd, and that the
switches fall where they cost least, is ours. Many halve the graph or "the network" ([Namyar21](sources.md#namyar21), section 1;
[Jyothi16](sources.md#jyothi16), II-B), often without a word on where the terminals or the switches fall, or which directions
count, and then compare with half of the servers. We halve the servers from the start. A bisection is a poor stand-in for T
([Jyothi16](sources.md#jyothi16), II-B), and is here because it is asked for.

To find the least cut of a graph into halves is NP-hard in general ([Garey76](sources.md#garey76)). That says nothing of fabrics,
but we know no fast way for all of them, so for most there are two bounds.

## Bounds

`Bracket` has a lower and an upper bound, each with its reason, and the figure is exact only if they are equal.

A *subtree* of level l is what hangs together by the switches up to level l, and its *tops* are its switches of level l.
Switches with no terminal that is up below or at them are left out: no way up and then down leads over them. I(X) is the rates
of the terminals in X, I those of all, and need(X) = min(I(X), I - I(X)) is the most that can leave or enter X.

**T, from above.** For disjoint sets A and B of terminals with flow F between them: T <= F / min(I(A), I(B)). *Proof.* There is an
admissible matrix that sends min(I(A), I(B)) from A to B, and no more than F of it arrives. [] The cuts that are looked at are
each leaf and each subtree against the rest, each two of these against each other, the narrowest first, and then the halves that
`Bisection` tries. The narrowest found is named.

Two halves A and B may share a switch s, and a cut is named by whole switches. So s is put with A, with B and on neither side, and
one of these three cuts is as narrow as the halves. *Proof.* Take a least cut between A and B, of capacity F, and a <= I(A) and
b <= I(B), the rates of the terminals of A and of B at s. F <= min(I(A), I(B)), as the terminals of one side can be cut off
themselves. If s is on the side of A, the b is a part of F. With all terminals of s in A the same cut has the capacity F - b, and
the smaller side at least min(I(A), I(B)) - b. A fraction of at most 1 does not grow if the same is taken from both its parts, so
the share is at most what it was. If s is on the side of B the same holds with a. For `UpDown` s is two nodes, and there is a
third case, in which the terminals of A at s and those of B at s are all cut off, a + b of F. Without them the capacity is
F - a - b and the smaller side at least min(I(A), I(B)) - a - b. The fourth would cut the arc without limit. If nothing is left of
a side, F was all of it, and the share 1. [] This is ours, and we did not look for it in print.

**T, from below, theorem 1: trees.** Let Z be the least subtree that holds all terminals. A *tree* is a top of Z, then a top of
each part of Z (the subtrees that the top has joined) that has a cable to it, and so on down to the terminals. So it has one
switch in each subtree on the way and leads to every terminal. A top from which some terminal cannot be reached by going down has
none. A cable c of it leads from a subtree X up. All cables between the same two switches count as one here, and C(c) is what they
carry together. *If trees t have the parts x(t) >= 0 with a sum of 1 at most, and for every cable c*

    need(X) x (the sum of x(t) over the trees t that have c)  <=  C(c)

*then T is at least the sum of the x(t).*

*Proof.* Take an admissible matrix D and let each tree t carry x(t) D, each pair by its one way in t, which goes up and then
down. The cable c of t parts X from all else in t, as t has all terminals of X below c. So of x(t) D it carries what leaves X
one way and what enters X the other, each at most x(t) need(X). Added up over the trees that is C(c) at most. [] For `AnyWay` it
holds since there are only more ways.

*What of this is known.* For a whole PGFT whose cables all have one rate the exact figure is not ours:
[Mollah18](sources.md#mollah18), lemma 2, proves that spreading all traffic evenly carries whatever any routing can, after theorem
1 of [Yuan09](sources.md#yuan09) for the full tree. Both hold for each traffic matrix, which is more than we say. That a cable of
a tree has to carry need(X) is in [Kumar01](sources.md#kumar01) (page 137). To split traffic in fixed parts over several trees is
in [Shepherd06](sources.md#shepherd06), and trees with one hub in each nested region are in [Frechette15](sources.md#frechette15),
III-B. They look for the cheapest capacity to build, and here the capacity is given. We put these together, so that the bound also
holds with damage, unlike trunks and unlike rates, and did not find it stated so. The wider frame is oblivious routing by trees
that stand for the cuts of a network ([Racke02](sources.md#racke02), and over several trees [Racke08](sources.md#racke08)). There
the trees are made for any network, with a loss that grows slowly with its size. Here they are parts of the network itself, given
by the levels. The patent of the authors of [Kodialam06](sources.md#kodialam06) has the same figure T for any network, and a bound
by a random switch, but none by trees that we found. [Ni14](sources.md#ni14) works out what the cables of a fat-tree have to carry
so that all this traffic is carried whichever k cables fail: capacity to build again, and not what a given damaged tree keeps.
What our bound loses is that it is a bound. It is the exact figure only where the cuts above meet it.

Nothing has to be even, known or proved about the shape: number of tiers, rates, cables past a level and levels told wrongly can
only make the sum smaller. The parts are found by giving each top in turn as much as its widest tree has room for, until it has no
tree left. They are whole numbers of one small unit, rounded down, with the unit chosen so that the narrowest places divide it. If
each top has one tree, and the sets of trees that share a cable are nested or apart, any order gives the largest sum. Both are so
in a PGFT, with or without damage: a core is joined to one middle switch in each pod, and so leaves no choice. There only the
rounding is lost, as every filling that cannot be raised has the same sum. *Proof.* Divide each bound by its need(X), and leave
out those with none. Each then says that the parts of some trees add up to a number at most, and so does the sum of 1 for all
trees. If no part can be raised, each tree is in a set whose bound is reached. The largest of these sets have no tree in common,
as sets are nested or apart, and hold every tree. So the sum is that of their bounds, and no filling has more. [] Such bounds are
a polymatroid ([Edmonds70](sources.md#edmonds70); [Schrijver03](sources.md#schrijver03), 44.56). Else a better filling may exist,
and T can be larger than the best: one cable down at a leaf takes its middle switch away from all, also where the narrow place is
above the pods. In a fat-tree of radix 64 with 3 tiers at 1:1, one cable down between a leaf and a middle switch leaves T = 31/32,
and one between a middle switch and a core 1023/1024: there both bounds meet. With several cables down they may not, and then the
report has both.

**T, from below, otherwise: shortest ways.** This is tried where the trees do not reach the narrowest subtree, and the larger of
the two counts. Take the shortest ways, and let what goes from s to d split at each switch in proportion to
min(capacity of the next cable, what the switch behind it can carry on). Let x(s,d) be the part of that traffic on one cable in
one direction. For an admissible D, with r(s) the rates at s,

    sum of D(s,d) x(s,d)  <=  sum over s of r(s) max over d of x(s,d),    and  <=  sum over d of r(d) max over s of x(s,d)

as the rows and columns of D sum to r at most. The lesser of the two over the capacity is a bound on the load of the cable, and
1/T is at most the largest of these, or 1. [] That the worst traffic for a fixed split is found by a matching, where all terminals
have one rate, is from [TowlesDally02](sources.md#towlesdally02), and the dual of that problem from
[Towles03](sources.md#towles03), 3.2. With unlike rates it is a transport problem, and these are two solutions of its dual, so the
bound may be looser than the best. The work grows with the pairs of leaves times the cables between them and with the digits of
the fractions, and beyond a fixed amount this is given up. If there is no tree either, no lower bound is given.

**Bisection, from above and below.** Let m be the sum of the floor(N/2) lowest rates. Then T m <= B <= m. *Proof.* Half of the
terminals with these rates can send no more. And for any half A, both A and the rest have rates of m or more, so an admissible
matrix sends m from A to the rest, and T of it is carried. [] As all capacities are whole numbers of a unit, so is B, and T m is
rounded up. If T = 1, B = m exactly. Any half that is tried gives a bound from above; those tried are made of whole subtrees.
Twice the lower bound is one for `BisectionOfAll`, as its cut parts one half of the terminals from the other. We found no source
for these two lines, which are short enough to check.

**Bisection of two tiers, theorem 2.** *Let there be L leaves with n_1, n_2, .. terminals of one rate r, none of them on a spine,
and let spine j have capacity u_j to every leaf by the cables that are up, U = sum u_j. Then for either kind of ways, with S from
none to all of the leaves,*

    B = min over sets S of leaves of  min(|S|, L - |S|) U + r | n(S) - floor(N/2) |

*Proof.* By any way: in a least cut let S be the leaves on the senders' side. Spine j pays u_j for each leaf on the other side
from it, at best min(|S|, L-|S|) u_j. A terminal pays r if it is parted from its leaf, and over all halves the fewest that are
is |n(S) - floor(N/2)|. Up and down: let S be the leaves whose node going up is on the senders' side, and S' those whose node
going down is; S lies in S'. Spine j pays at best min(|S|, L-|S'|) u_j. If that is |S|, then |S| <= L-|S| too, and S in place of
S' costs no more; if it is L-|S'|, then S' in place of S. So nothing is gained. [] Only |S| and n(S) matter, so a table over
both gives B. Up and down, leaves without terminals are left out, as no way leads over them. We found no source for this theorem,
after a short search. It is a least cut of a complete bipartite graph, and where all numbers are even it is surely known.

`BisectionOfAll` for the same fabrics: call A the part with floor(N/2) terminals. It may be taken to have half of the switches,
rounded up: if N is odd the other part is larger by a terminal and so may not have more switches, and if N is even the parts can
change names. With k leaves in A there are a fixed number of spines in it; one in A pays (L-k) u_j and one outside k u_j, so
they are the lowest u_j if 2k < L and else the highest.

## Planes inside a switch

In a box with P planes inside, as of XDR, a port is one in each plane with a part 1/P of the rate, and so is a cable. The planes
are not looked at: a port with its cable is one thing here. As long as whole cables fail, each plane is the same fabric with rates
of 1/P, so all figures are right. If a fault is in one plane alone, a host that sends equal parts to all planes keeps what the
worst one does, and that is not seen.

## Is it a fat-tree?

`FatTree` looks at all cables, also those that are down, and says whether they are those of a PGFT(h; m; w; p), a parallel ports
generalized fat-tree. The name is that of [Zahavi12](sources.md#zahavi12), and we use the definition as
[Mollah18](sources.md#mollah18), 2.1, gives it, with levels counted from 1. It has parallel cables besides what the XGFT of
[Ohring95](sources.md#ohring95) has. The idea of a fat-tree is that of [Leiserson85](sources.md#leiserson85), whose own is a
binary tree. Each switch of level i has m_i switches or terminals below, and each of level i-1 has w_i above, joined by p_i cables
each. The number below may differ, as leaves and pods may still be missing, so this is a PGFT from which some were taken away. It
is *proved*, for up to 3 tiers, if

1. terminals are on leaves only, whatever their number and rates, cables join neighbouring levels, and those of one level have
   one rate;
2. between two levels the cables form blocks: switches that share one above share all, with the same w and p everywhere;
3. each switch is joined to exactly one switch in each part of its subtree;
4. the fabric is in one piece.

*Proof.* Two tiers: by 3 each spine is joined to every leaf, by p cables. Three: by 2 and 3 a pod is some leaves each joined to
the same w_2 middle switches. A block between middle and top has exactly one middle switch in each pod by 3, so there are w_2
blocks, each with w_3 cores. Number the middle switches of each pod by their blocks: as each is joined to all leaves of the pod,
that changes nothing below. That is the PGFT with some leaves taken away. [] With 4 tiers the numbering of one level may
contradict that of another, so nothing is claimed; theorem 1 does not need the shape.

What breaks this is named, by comparing each switch with most of its neighbours or its level.

`Repair` has the cables to change so that it is proved: to take away, to put in, or both for one that is moved. It finds the pods
and the blocks of cores from what most switches are joined to, and so where each cable belongs. That is no proof of the least.
`make repairs` counts how it does, on trees with 1 or 2 cables put wrong by a fixed seed: of 6000 with one, none had a longer list
than the damage, and of 6000 with two, one had, with 4 changes. For 542 small ones it was tried whether a single change would do,
and it never did. There is no list if switches are missing, nor where a switch has no right cable left to say where it belongs.

## Size

A fat-tree of radix 64 with 3 tiers (65536 terminals, 5120 switches, 131072 cables between them) has all its figures in about a
second, with cables or switches down as well. The work on figures is counted, that on the shape is not, and what would take more
than a few seconds is given up: hop counts with `ErrSize`, a lower bound by being absent, with the reason. The spread over
shortest ways, which fabrics without levels depend on, does for a dragonfly of some 260 routers and not for one of 2000. `New`
refuses more than 65536 switches, 1048576 terminals or 2097152 cables between switches, and rates without a common unit of a sane
size.
