# Dragonflies

The package `topology/dragonfly` reads a fabric as a dragonfly ([Kim08](sources.md#kim08)) or a Dragonfly+
([Shpiner17](sources.md#shpiner17)), names what does not fit, gives its figures and plans one. The model, the words and the
figures of any fabric are in [topology.md](topology.md). This page has what is added and the proofs that the code rests on.

**All figures are capacities.** No routing can better them, and one in use can do less. For a dragonfly the difference is large:
with minimal routing a full one with 72 terminals keeps 1/8 of its rate under the worst traffic, where ideal routing keeps
between 9/17 and 9/16.

## The shape

| | Classic | Dragonfly+ |
|---|---|---|
| A group | a routers, each two joined by t cables | l leaves and s spines, each leaf joined to each spine by t cables |
| Terminals | p at each router | p at each leaf, none at a spine |
| Global cables | h at each router | h at each spine |
| Radix | p + (a-1) t + h | p + s t for a leaf, l t + h for a spine |
| Largest | g = a h + 1 groups | g = s h + 1 groups |

There are g groups, and each two are joined by at least L = a h / (g-1) global cables, rounded down (s h with spines). **Where g-1
does not divide a h, ports stay over.** A plan gives each two groups just L cables and leaves these ports empty: it says how many
of a group (`Left`), and none of its figures counts them. *Balanced* is a = 2p = 2h ([Kim08](sources.md#kim08), 3.1), or p = l = s
= h ([Shpiner17](sources.md#shpiner17), section II, which also has the shape). Its column of the table is as
[Ulmeanu26](sources.md#ulmeanu26) describes it.

*Where this differs from Kim and others.* They spread the ports that stay over among the groups (3.1), so that some pairs have one
cable more, and ask for (ah+1)/g cables at least, rounded down. Our L is never less than that, as a h / (g-1) >= (ah+1)/g for each
g <= ah+1. A network that is cabled in their way is a whole dragonfly here too if no pair has fewer cables than L or more than
L+1, and the cables of each group are laid in turn. t and L are our symbols; their k', the radix of a whole group, is not used.
They count the cables between routers, and we the switches on the way: their diameter of 3 is a hop count of 4 here.

Groups that are not complete, such as flattened butterflies, are not read as dragonflies; `topology` has their figures.

`Read` looks at all cables, also those that are down, and says that a fabric is `Whole` only if nothing is in `Misfits`: every
group has as many switches, each two that belong together have as many cables, of one rate, and **the cables between groups are
spread as evenly as their number allows**. That is one rule for a network that `make` plans and for one that people built:

- Most groups have m cables to others: the number that occurs most often, the largest of several. h is m / a, rounded up, so h a
  ports of a group are for these cables, and h a - m of them are empty.
- Each two groups have m / (g-1) cables, rounded down or up, and one at least. If g-1 divides m, that is one number, and one cable
  more is right only where ports are empty.
- A pair may have one cable more also where the switches are told to have empty ports for it, whatever h is.
- If g-1 divides h a and more than half of the pairs have h a / (g-1) cables or more, that is a full network, and all others lack
  cables.
- A router has h cables to other groups at most, or more if its group has more than h a that are right for its pairs: then as many
  as these take, rounded up. It has at least as many as it has if each two groups have the fewest, laid in turn, rounded down.

So any network fits whose pairs of groups all have the same number of cables, laid in turn, whatever ports are empty. Pairs that
differ by two never fit all.

**A cable too few between two groups is always named if there are four groups or more and most have theirs.** "Most" is as in the
first rule: of numbers that occur as often it is the largest. So with four groups a cable too few is named, and one too many is
not. What cannot be told, as the same cables are also another network that is right:

- *With two groups*, how many cables are missing. *With three*, a cable less, but in a full network with a >= 2, so that a divides
  2 L.
- *With any number*, one cable less for each pair, or for most groups where ports stay over.
- *A cable too many* on a port that stays over: each pair may have one. If no ports are told, it is named as long as most groups
  have none.

A router can show it all the same, if it has fewer cables than it can have by the last rule above. So can the blocking factor, if
the file says what it is to be. Two groups of 4 routers with 8 cables between them are right, and so are they with 7.

`Least` and `Most` are over all pairs. `Unfit` counts what does not fit, and `Misfits` lists the first 65536 of it. Terminals may
be missing.

**`Repair` has the cables to change so that the fabric is `Whole`**: to take away, to put in, or both for one that is moved. It
tries each even spread that the numbers of the groups suggest, and keeps the smallest change after which the rule above finds the
fabric right. So it is never below the least, but it is no proof of that. `make repairs` counts how it does, on dragonflies with 1
or 2 cables put wrong by a fixed seed. Of 6000 with one, and of 6000 with two, no list was longer than the damage, and 4 of the
latter had none. For 149 small ones with two it was tried whether a single change would do, and it did for 4. Where some groups
have a cable more than others, 112 of 6000 with one wrong and 142 of 6000 with two had a longer list, at worst of 10 changes, and
one of the latter had none. Of 110 small ones with two 8 could do with a single change. There is none if groups have unlike
switches, or if a switch has lost all its cables.

**Unlike pairs of groups.** All figures are those of the cables as they are. The blocking factor adds up all cables of a group, so
it takes those on ports that stay over for as good as the others, which they are not for the two groups with the fewest. `Pair` is
for these. The throughput is worked out cable by cable, and its bounds may be further apart. With 545 groups of 32 routers, 8
terminals and 25 global cables at each, and so one or two cables between each two groups, it is 1, and `Pair` by minimal ways is
1/256.

**The groups are told, or found from the cables.** They are found only if there is exactly one division into groups by which the
fabric is Whole with no port over, so that each router has h global cables and each two groups have L, and the numbers prove that.
Else, so also if one cable is missing from the list, the error is that the groups are not told: tell them, and what is wrong is
named. A cable that is listed as down is there.

With spines there is no more than one such division: what hangs together without the cables between spines, as each group does
and no two do. Spines need the level 2 and leaves the level 1.

In the classic form no cable says whether it is local, and there can be several divisions, so groups of two routers are never
found and have to be told: a ring of six routers is a dragonfly with a = 2 in two ways, and two triangles with three cables
between them are also three pairs with two. So a division is looked for, and then a second is ruled out.

*A division is tried if a > h + (L+1)/2, or a > 2h.* Two routers of a group share its a-2 others as neighbours. Let a global
cable join u in group A to v in B, and let them share x neighbours in A, y in B and z elsewhere. The global cables of v lead to
u, the x and the z, so 1 + x + z <= h, and for u 1 + y + z <= h. The cables between A and B are 1 + x + y at least, so
1 + x + y <= L. Added up, x + y + z <= h - 1 + (L-1)/2, and also <= 2h - 2: fewer than a-2. So what hangs together by cables
whose ends share as many as those of a local one is just the groups, and what does so for each number that occurs is tried. []

*Any second division has groups of k routers, and k <= h or (k-h)^2 <= L.* If two of its groups were inside one group of the
first, each router of one would be joined to each of the other by t cables. As all pairs of its groups have as many cables, each
router would have t (g a - a) global cables, which is more than h if h < a. If h >= a, k = a is among the numbers. So else some
group of the second has routers in several groups of the first. Let c be the fewest that it has in one of these, and that is not
0. These are joined to its k-c others by global cables, so k-c <= h; and to the c or more that it has in another group, so
c^2 <= L. [] For each such k, with t' cables between two routers, there are g a / k groups, and a router has h' = t (a-1) + h -
t' (k-1) global cables: k h' has to be a multiple of g a / k - 1. If that is so for no k and t', there is no second division.

With t = L = 1 and a >= h+2 none is ever left, so **each dragonfly of the largest size with one local cable is found if
a >= h+2**, as each balanced one with h >= 2 is: k <= h+1, and k^2 (a+h-k) would have to be a (a h + 1) - k or more. The left side
grows with k up to 2 (a+h) / 3, which is h+1 or more, and at k = h+1 it is (h+1)^2 (a-1), which is less than
a^2 h + a - h - 1 at a = h+2, and falls further behind with each more. More cables between two routers leave fewer for h'. []
With L > 1 the numbers can leave a second one open that is not there: then too the groups have to be told.

## The figures, in the order of a report

1. **Radix**: `Fabric.Radix`, as configured.
2. **Blocking factor**, two of them. *Local*: the rates of the terminals of a router or leaf over those of its cables in the
group. *Global*: the rates of the terminals of a group over those of its cables to other groups. The worst of each is given,
with its place. They do not multiply to anything, and neither is the worst case: a balanced dragonfly has 1:1 globally and keeps
   about half.
3. **Worst-case throughput**, as `topology` defines it: a bracket, exact where both sides meet. With it two patterns, each by
   minimal ways and by any:
   - `Pair`: all of one group send to another, the two with the fewest cables for what they send, and all others are idle. The
     report has it below the worst-case throughput.
   - `Neighbours`: all groups at once send to the group some places on, for the number of places that is worst for ideal routing.

   *Minimal* holds for routing that takes the cables between the two groups and no others. Machines in use have adaptive routing,
   which is between the two: no figure here says where. *Any* holds for ideal routing, which also goes by third groups. By minimal
   ways another number of places can be worse for all groups at once. None is below the upper side of `Pair`: each two groups are
   some number of places apart, and the two with the fewest cables are the worst.

   If terminals are cut off from the others, there is no throughput. These two leave them out, and `CutOff` names their groups.
4. **Hop count**, as switches on the way. By minimal ways 1, 2 or 3 and 4 (local, global, local), or 1, 3 and 4 with spines. A
   way over two global cables can be shorter; `Fabric.Hops` has the shortest. By a random group on the way it is up to 6, by
   a random router up to 7; with spines up to 7 both.
5. **Cut off**: `Fabric.Islands`, all but the first.
6. **Bisection bandwidth**, that of `topology`, with a better bound on either side.

A figure that does not exist is an error, as in `topology`.

## Proofs

r(s) is the sum of the rates of the terminals at switch s that are up, R the sum of all r(s), I(i) that of group i. Traffic is
*admissible* if no terminal sends or receives more than its rate. T is the worst-case throughput.

**From below: by a random switch.** *Let M send r(s) r(d) / R from each switch s to each d. If some routing of M puts the load
x(c) on each direction c of a cable, which has the capacity C(c), then T >= min(1, least C(c) / (2 x(c))).*

The random switch may also be taken from some switches only. With w(s) for r(s) at these, 0 at all others and W for the sum, M
sends (r(s) w(d) + w(s) r(d)) / (2 W). The phases then load a cable unlike each other, but both together by 2 x(c) at most, which
is all that the proof needs.

This bound is not ours. [Kodialam04](sources.md#kodialam04), section 3, has it for any rates and any choice of the switches
between, and the patent of the same authors ([Kodialam06](sources.md#kodialam06)) for any network. The idea of a random stop is
that of [Valiant82](sources.md#valiant82). [Jyothi16](sources.md#jyothi16), theorem 2, has it for terminals of one rate. What is
ours is how M is routed here, and the loads that follow.

*Proof.* Send each packet first to a switch m, taken at random with the chance r(m) / R, and from there to its goal, both times
by the routing of M. Switch s sends r(s) at most, so in the first phase no more than r(s) r(m) / R goes from s to m, whoever it
is for. Switch d takes r(d) at most, so in the second no more than r(m) r(d) / R goes from m to d. Each phase thus loads
a cable by x(c) at most. []

It holds for any cables and any groups. The code routes M so: between two groups over the cables that join them, by their
capacity; where there are none, over all groups with cables to both, by the lesser of the two capacities; inside a group by
the shortest ways, split at each switch by what the next cable can carry on. All loads are worked out cable by cable. No
formula and no regularity is used.

A group can be in pieces, as where all local cables of one router are down. Then each piece counts as a group, and the random
switch is in none of these, as two pieces may have no way over two global cables. There is no bound if that is so between groups
too, or if there is too much to work out, and `LowBy` says which. One such router takes a full balanced dragonfly with 264
routers from 33/65 to 16/33.

**This needs a random *switch*.** By a random *group*, as Valiant routing is often described ([Kim08](sources.md#kim08), 4.1), a
packet changes inside the third group from the cable that it came by to the one that it leaves by. If the h groups cabled to one
router there all send to the h groups cabled to another, h a p / g of that traffic is on the one cable between these routers,
which is almost p at the largest size. Both phases by a random router put 2p (2g - 1) / (a g) on it, which is less whenever a (a -
4) h > 2, so from 5 routers in a group on. In a balanced one that is p >= 3, and for p = 2 it is so with the traffic of that group
itself: the bound does not hold for such routing. [Kim08](sources.md#kim08), 4.1, has that a random group "suffices to balance
load on both the global and local channels". That is so for the traffic that they look at, which is spread evenly inside the
groups, and too strong for this one. **This is not ours**: [Garcia12](sources.md#garcia12), section III, has it for the traffic to
the group h places on, where the one local cable limits the throughput to 1/h, and [Prisacari14](sources.md#prisacari14) has a
random router of the group on the way as the cure. A random group keeps g / (h a p) of it at most, which is near 1/p, and so
the same in a balanced one. Ours is the comparison with a router that is taken from the whole network.

**From above: by global cables.** *Take any division into groups. Let each group i send to group n(i), all n(i) being
different and none its own, D(i) = min(I(i), I(n(i))). Let C be the capacity of all cables between groups, both directions
added, and c(i) that from i to n(i). Then T <= (C + sum of c(i)) / (2 x sum of D(i)).*

*Proof.* This is admissible. Say that t of it is carried. A way that uses just one cable between groups uses one from i to n(i).
So of t D(i) at most c(i) goes by such ways, and the rest takes the capacity of two cables or more. Added up, 2 t sum D(i) - sum
c(i) <= C. [] To count capacity against the cables that each way must use is a common argument ([Dally04](sources.md#dally04),
9.1.1; [Namyar21](sources.md#namyar21), theorem 2.2, for networks with as many terminals at each switch). Ours counts global
cables alone and takes c(i) exactly. Each number of places on is tried and the least is given, within a bound on the work.
[Kim08](sources.md#kim08), 4.2 and note 7, has the 50 % that this comes to for a large balanced one. For one of 33 groups it is
33/64.

The other bounds from above are maximum flows: of the group with the least capacity out for what it has to send, and
those that `topology` tries.

**The formulas of a plan.** *Let all places be filled, r, u and v be the rates of a terminal, a local and a global cable, and
let each two groups have L cables, with h at each router (spine). Then the bounds above are*

    from above   G = g L v / (2 a p r)                       (with spines l for a)
    from below   min(1, G, a g t u / (2 p r (2g-1)))         classic
                 min(1, G, l g s t u / (2 p r (l g - 1)))    with spines

*Proof.* Above: C = g (g-1) L v, sum c = g L v, sum D = g a p r. Below: M puts (a p r)^2 / (g a p r) = a p r / g on the L
cables from one group to another, each phase, which gives G. Local cable from router x to y: p r / (a g) from x for y; for
each global cable at y that leads to another group a p r / g x 1/L from the whole of x's group, of which x has 1/a, so h p r /
(g L); and as much for what comes in at x for y. With L (g-1) = a h this is p r (1 + 2 (g-1)) / (a g), over the t cables. Leaf
x to spine y: h p r / (g L) for other groups, and for the l-1 other leaves p r / (l g) each, split over s spines. With L (g-1)
= s h it is p r (l (g-1) + l - 1) / (l g s), and the way down is the mirror. []

So **with all rates alike and t = 1 the classic form has T = min(1, G) if a >= 2h + L/a**, and at the balanced a = 2h it just
fails: the bounds are g/(2g-1) and g/(2g-2). The exact value there can be neither: the ring of six has 3/5 and 3/4, and 2/3 by
going through all traffic. Nor is T given by p, a, h, g alone: with p = 1, a = 2, h = 2, g = 3 it is 3/4 if both cables between
two groups are at the same routers, and 1 if they are at different ones. That the layout of global cables matters for the
bisection too is in [Hastings15](sources.md#hastings15).

**Ports left over.** With L = a h / (g-1) rounded down, all of the above holds with L (g-1) / a for h, if that is a whole number,
and the ports that stay over empty. If it is not, the routers of a group have unlike numbers of cables. Then the bound from above
is as it is, and the formula from below proves nothing: lay the cables and `Read` them. The same goes for more cables on the
ports that stay over. A plan counts none of that.

**By minimal ways.** From i to n(i) no more than c(i) of D(i) can go: from above. From below, each switch splits what it sends
over the cables to n(i) by their capacity, and the largest load is worked out as before; the worst partners in a group are
covered, as each switch sends and takes no more than r(s).

**Hops.** With one cable on the way between two groups, routers s and d are 2 switches apart if it joins them, 3 if one of
them is an end of a cable between the groups, and else 4. The count needs all cables inside the groups. In a balanced
dragonfly of the largest size some pair is 4 apart by any way: a router has 3h-1 neighbours, so reaches at most 1 + (3h-1)^2
routers over two cables, and there are 4h^3 + 2h, which is more for each h >= 1.

**Bisection.** From below as in `topology`, T times what the slower half of the terminals sends, rounded up to a whole number of
units, with the T of this page. From above by one more cut: whole groups on either side and the last one in two halves, each
other group being on the side to which that one has more cables from it. For p = h, a = 2h, g = 2h^2 + 1 that is h^4 + h^2.

## A plan

`Plan` takes the ports of a switch, the least number of terminals or 0 for the largest size, and one or more of: balanced; the
most that both blocking factors may be; the worst-case throughput. It goes through p, a, t (and s) and finds g and h, so that
the answer is the design with the fewest switches, then the fewest cables between switches, then the most terminals. Within
these limits: all places alike, a >= 2 routers, or any number of leaves and spines, one kind of switch. With a throughput
asked for only designs in which each router can have as many global cables qualify, as only they have a proof. `Design.Figures`
has the figures of any design by its numbers. With spines and more than some 600 ports the largest plan that is not balanced takes
too many steps, and is an error. With a number of terminals told it goes further.

**What is asked is held against the cables that each two groups can have**, and not against all ports. For 10000 terminals on
switches with 36 ports and a blocking factor of 1 at most the plan is g = 76, a = 12, p = 11, h = 13. A group has 156 ports for
global cables and 75 others to join, so that 2 cables go to each and 6 ports stay over, which are empty. The blocking factor is
132/150 = 22/25, and not 132/156. With 64 ports it is g = a = 22, p = h = 21. 60 groups of 8 routers would be 480 switches and not
484, and have 168 ports for the 168 terminals of a group; but 59 others can have 2 cables each, which is 118, and a blocking
factor of 1.42.

The fewest switches for few terminals can be a strange shape: groups of two routers with a trunk of many cables. If only a
certain shape will do, ask for a balanced one.

## Published machines

A dragonfly that is described in print is a check on the formulas. `dragonfly.TestPublished` and `dragonfly.TestPublishedUneven`
have the cases. *Printed* is what the source says, and *worked out* is ours, from numbers that it prints.

| | Printed, and we agree | Worked out by us, or in doubt |
|---|---|---|
| [Kim08](sources.md#kim08) | 72 terminals with 7 ports (figure 5); 1056 for p = h = 4, a = 8, as "1K"; over 256K with 64 ports (3.1) | 262656 with 63 ports. For p = h = 2, a = 8, figure 6(b), the text of 3.2 has "up to N = 1056", and the formula of 3.1 gives 272 |
| Slingshot, [DeSensi20](sources.md#desensi20), II.B | 545 groups, 279040 endpoints | Its footnote 3 says that addresses allow 511 groups |
| [Ulmeanu26](sources.md#ulmeanu26), radix 36 | 105300 and 29412 terminals | 2:1 for Dragonfly+ is an expectation there. Its table has 12:1 for the classic one, with a note on about 2.38:1 from another paper. We did not look into either. We prove that T is between 2925/5849 and 325/648 |
| Frontier, [Atchley23](sources.md#atchley23) | 57 %, 270 TB/s one way, 512 endpoints and 32 switches a group | 292 cables a group, from 7.3 TB/s by 25 GB/s. They are not alike on each switch, so the formula from below proves nothing. The cables, laid in turn, have T = 37/128 |
| Aurora, [Allcock25](sources.md#allcock25) | 84992 endpoints; 1.37 PB/s (table 1) | That this is both directions added. Section 2.2.2 has 1.38. It also says at which switches the cables are: 10 at each, and 10 more at the switches 11 to 15. T is 83/256, as if they were laid in turn, but by our rule for an even spread these five have one too many, and so the network is not `Whole` |
| LEONARDO, [Turisini23](sources.md#turisini23), 2.2 | 1.11 at the leaves, 0.82 at the spines | It has three kinds of cells for computing, and one for storage. The plan is for Booster cells alone |
| Niagara, [Ponce19](sources.md#ponce19) | | That its "effective blocking of 2:1" between wings is the global blocking factor: we took as many cables as make it so, as it does not tell their number. If spread evenly, T is 1/3 and not 1/2 |
| [Jain16](sources.md#jain16), table I | 240 groups of 24 routers with 8 nodes each | 46080 nodes, by that product. The paper has "~46656" for all its networks, so that is no disagreement. 240 ports for 239 other groups: one stays over, and does not count |

## Size

With 114582 terminals (8814 routers) or 105300 (11700 switches with spines) each figure takes a second or less, and reading as
much. Given up are, with the reason: `Fabric.Hops` above some 5000 routers, for which there are the minimal ways; the
bounds inside groups and for ways by third groups after a fixed number of fractions; finding groups or a plan after a fixed
number of steps; and reading more than 4096 groups.
