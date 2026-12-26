# Rails

The package `topology/rails` answers whether a fabric is rail-optimized, names the cables that are wrong and plans a
rail-optimized fat-tree. This page has the definitions and the proofs that the code rests on. Blocking factor, throughput and
bisection bandwidth are those of [the figures of a fabric](topology.md). Rails change none of them: they say *which* port sits
on a leaf, and the figures ask how many.

## The words

- **Rail** i is the ports with number i of all hosts: the number of the adapter in its host. This is after
  [Wang24](sources.md#wang24), where a rail is made of GPUs by their rank. With one adapter for each GPU it is the same.
- **Plane**: one of several fabrics that reach the same hosts and share no switch. A port is known by its rail and its plane.
- **Rail-aligned group**: hosts whose ports with number i are, in each plane, all on one leaf. A scalable unit may hold
  several.
- **Rail set** of a leaf: the numbers of the ports on it.

The words "rail-aligned" and "rail-optimized" are NVIDIA's ([NVIDIA-H100](sources.md#nvidia-h100)). They say of a design in which
the first adapter of every host is on one leaf, the second on the next and so on, that it is often called rail-optimized
([NVIDIA-NCCL](sources.md#nvidia-nccl)). That is condition 3, and we found no page of theirs that says enough to test a fabric by.
**The definition below is ours**, made to fit the fabrics that they print.

A host can pass data from one rail to another inside itself, as GPUs do over NVLink. No figure counts on that: a terminal passes
on no traffic.

A fabric is *rail-aligned* if

1. no switch, and no piece of switches joined by cables, has ports of two planes;
2. every port that a host is meant to have has its cable;
3. number i of all hosts of a group is, in each plane, on one leaf;
4. if a leaf has ports of rails i and j, every host on it that has both, in that plane, has both there;
5. no leaf has all rails.

It is **rail-optimized** if besides every two leaves of a plane have a way up and then down, and **rail-only** if they have
one *exactly if* they share a rail. The kind is the same in all planes. If the site says what kind it wants, or which rails
are to share a leaf, it has to be that. Groups may share all leaves, some or none. Groups that pair their rails unlike pass,
and the rail sets in the answer show it. Hosts of a smaller kind are held to the ports they are meant to have.

Groups are the site's. Hosts without one are put together as long as they share a leaf, and the answer says that they were
found.

## Yes, no, cannot be told

A *filling* tells all that is not told: which of the hosts that are not classified have rails, any kind that holds the ports
seen for a host whose kind is not told, and numbers and planes so that no two ports of a host are alike. How many rails and
planes there are is told, or as seen on all hosts that may have rails, and no filling changes it.

- **yes**: every filling is aligned and of one kind, and two hosts of a group have a number in common;
- **no**: no filling is aligned and of a kind;
- **cannot be told**: all else.

A no is *certain* if it holds however the hosts are grouped, or if the site gave the groups that it rests on. Otherwise it is
for the groups as found, and "the groups" are among what is missing. Where no leaf is to serve two groups, hosts that share one
can only be of one group, so what is wrong with these together is certain. Both take what *was* told as true. A host that is
not classified always leaves a question, and never makes a fault.

**Faults.** All are collected, each from what was told alone:

| | Fault | Certain |
|---|---|---|
| 0 | a host has a number twice, one that it is not meant to have, or one beyond the rails that are told | yes |
| 1 | a piece has ports of two planes, two ports of a host with one number, or more of a host than rails | yes |
| 2 | a host has fewer cables than its kind | yes |
| 3a | a number of a group is on two leaves of a plane | if the site gave the group |
| 3b | hosts of a group and kind, all cabled, are on other leaves by count, or more labels are known for a leaf | likewise |
| 4 | a leaf has a label that a host on it has elsewhere | yes |
| 5 | the numbers on a leaf are all rails, or one host has as many ports there | yes |
| 6 | the rail sets are not those asked for, or a leaf that is to serve one group has two | yes, or as the groups |
| 7 | the leaves are joined as neither kind | yes |
| 8 | now: a switch is down | yes |

In 3b more labels are known than each of the hosts has ports there. A host with fault 0 is left out of all the others. For 7,
two switches have a way up and then down exactly if some switch is reached from both by going up only: the highest on the
way.

*With all told, a fault is a no.* The faults are the conditions denied, one by one. []

*With data missing, a fault is a no.* Take an aligned filling: no fault is there. 0: a filling keeps what is told. 1: a piece
lies in one plane, where the labels of a host differ in the number. 2: every filling keeps a kind that is told. 3a, 4, 6: they
are about told labels and leaves. 3b: the leaf of each label is the same for the whole group, so hosts with the same labels
have as many ports on each leaf, and all labels known for a leaf are among these. 5: a leaf lies in one plane, so as many
ports of a host as there are rails have all numbers. 7, where labels or classes are missing: two leaves of a plane have no
way, and share a told number or rail-optimized was asked for, so it is neither kind. Hosts that turn out to have rails add
ports and take none away, and groups that are found only merge. []

*What is left open.* It can happen that every filling is a no, or a yes, and the answer is still "cannot be told". Something is
missing then, and is named. To close this gap wholly is NP-hard, already for three rails: take a graph, a leaf for each vertex and
one more for each edge, and for each edge a group of two hosts on its three leaves, no numbers told, all leaves joined, and three
rails, one plane and the kind of each host told. By 4 a leaf serves one rail, so a filling is aligned exactly if the leaves of
each group have three colours, which is a colouring of the graph: a certain no is a graph that has none, so to decide it would
decide whether a graph can be coloured. [] That to colour a graph with three colours is NP-hard is from
[Stockmeyer73](sources.md#stockmeyer73); [CLRS01](sources.md#clrs01), problem 34-3, has it with hints of the proof. The step from
it to rails is ours.

**What a fault names.** A cable from a leaf of one plane to a switch of another is named itself. A switch without ports counts
to the plane that most of its cables from below come from, and if the planes still hang together without the cables that cross,
a switch of each plane is named instead. For 7 it is the leaves without a way to the most others. A wrong cable makes a leaf
look as if it had other rails, so where ports are on wrong leaves 7 is asked with the ports where the list below puts them.
Without a list it is asked only now, of a fabric that was rail-optimized as cabled, as there every two leaves need a way.

**As cabled, now, as designed.** `Cabled` takes all cables. `Now` leaves out what is down, but holds the rest against the
fabric as cabled: ports that were meant, the groups, the list, and the kind. A rail-optimized fabric whose spines are all dead
is no rail-only one. A dead switch is named once, and not again as a missing cable of every host on it. For the design, ask
`Cabled` of a site with the design's cables.

**Shares.** They need all numbers, planes and kinds. *Pairs* are of two ports with one number, of one group and plane, that
both hosts are meant to have; good are those on one leaf, both working. *Hosts* are good if every port that is meant works and
none is to be moved.

## The cables to move

Each number of a group goes, in each plane, to the leaf that has most of it. *No list for these groups is shorter*: whatever leaf
a number is sent to, all of its ports that are not there have to move. [] Of leaves with as many, it is the one with most of that
number of all groups, and then that of the first host. So where two hosts differ and nothing else speaks, the first is taken to be
right. If something is still wrong then, the other leaves with as many are tried one after the other, up to 32 of them, and each
is kept if less is wrong with it. So one wrong cable always gets its list, where the groups are told and another host of the group
has a port with that number (`rails.TestListOfOneCable`). One case is apart: a port that goes to an empty leaf of another plane
looks like a leaf that is joined to the wrong plane, and the fault names that cable. Where they are found from the cables, a wrong
one can leave open which hosts are a group, and the answer is then that the groups have to be told.

There is no list, and the answer has the reason,

- if the rails would still not be aligned, as if two groups have most of different rails on one leaf;
- if a leaf has no room for what would go to it. A leaf whose ports are not told is taken to have room;
- if a host has no other in its group. Most of its numbers are where they are, so nothing shows which one is wrong. The same goes
  for a number that no other host of the group has, where the reason given is the first.

A no with an empty list and no reason has a fault in how the leaves are joined: two planes that hang together, or leaves without
the way that their kind has. The fault names it.

Another list may be there all the same. One that is longer sends some number to a leaf that has fewer of it. One as long can be
missed too: leaves with as many are tried one at a time, so two that have to change together are not found, nor what is past the
32nd. Cables that are missing are among the faults, not in the list.

**Groups that were found and are at fault** may be two that one wrong cable joined. Shares and list are then for the groups in
`Regrouped`. Hosts with the same leaf for each number, two or more, are a group. Another host joins the one with which more
than half of its ports agree; and so do several to one of twice their number, or if all of their ports agree. Where a host is
left, or no group comes apart and there is nothing to move, only the site can tell: racks that share a leaf by design look the
same as racks that are crossed.

**Labels.** Wrong labels look just like wrong cables. A host whose moves only change its ports among the leaves that it is on
already has its cables or its labels wrong, and `Labels` names it. It also names one with a number that no other host has,
while it lacks one that others have, if the site does not tell the rails.

## Plans

Radix k, R rails, s of them on a leaf, a blocking factor of at most b, groups of m hosts, o ports of each leaf for other
hosts.

    ports down      d = floor(k b/(1 + b)) - o,  m <= floor(d/s)
    leaves          L = ceil(hosts/m) R/s <= k
    cables up       u >= (m s + o)/b,  u <= k - m s - o
    spines          S = ceil(u / floor(k/L)),  each leaf with floor(u/S) or ceil(u/S) cables to each

There is always such a u: d + o <= k b/(1 + b) says (d + o)/b <= k - d - o. The leaves are built for whole groups.

*The same trunks for every leaf give it all that its cables up carry, also if they differ from spine to spine.* That is theorem 1
of [the figures](topology.md): the cables from spine j to a leaf are a_j, the same for each leaf. So the throughput is min(1, u/n)
with n ports on the fullest leaf: as s < R, a group has two leaves or more that are as full, and the rest has n ports too. []

*For given L, the least u is best.* S does not fall when u grows, and the cables are L u. Only if all trunks have to be equal
can more cables save spines. There, for each trunk of t cables, the least multiple of t is best, and all t are tried. []

`Two` tries all m that are allowed and takes the fewest switches, then the fewest cables, then the most even trunks. **It is the
least among fabrics whose leaves are cabled alike**, and that is all that is proved for a fabric with room to spare. Where every
leaf has exactly u = n/b cables up, all leaves are full, b is 1 or more and all rates are one, no other can do. *Proof.* Let each
leaf send all that it has to one other leaf, and one to it. Then each needs all of its cables up for its own traffic, and none is
left for what passes through. So leaf A reaches leaf B over spines alone, and that is the sum of min(a_j, b_j) at most, if they
have a_j and b_j cables to spine j. It is u only if they are the same. []

`Three` has pods of l leaves at 1:1 with equal trunks: t cables from a leaf to each middle switch of its pod, 2 l t <= k, and
c from a middle switch to each core of its set, pods x c <= k. For given t and c the least multiple of t for the leaf, and of c
for the middle switch, has the fewest switches and cables, so all t and c are tried. **That is the least for the group and the pod
that are told, and for equal trunks.** `flightpath make` tries all pods, but only the largest group that a leaf takes, or the one
that it is told, and a smaller one can need fewer switches: 300 hosts of 8 rails with 64 ports have 224 with 32 hosts in a group,
and 200 with 30. `Three` finds fewer switches than some published fabrics have, which take no more cables up than ports in use.

**What of this is known.** The sums for d, L and S are those of [Solnushkin13](sources.md#solnushkin13), section 3, for given
leaves and given cables up, without rails, groups and other hosts. That paper takes all ports that are left as cables up, and also
chooses by the cost of real switches. The least u, the proofs, equal trunks and `Three` are ours.

**A tree without rails** is the plan with R = s = 1: a group is then just the hosts of one leaf. Of the proofs above only the one
of the throughput needs s < R, as the fullest leaf may be the only one that is full. A leaf with n ports sends no more than the N
- n others take, so there it is min(1, u / min(n, N - n)) for the fullest leaf. []

**Nobody can see rails with one host in each group**, as a yes takes two hosts with a number in common. `flightpath make` refuses
to make these.

## Published designs

NVIDIA prints how many switches its designs have. `rails.TestPublished` and `rails.TestThree` give the size of each to the plan
and compare. All have a blocking factor of 1, and leaves and spines are those of all planes together.

| Design | Ports, rails, rails on a leaf, planes | Hosts | Leaves | Spines | The plan |
|---|---|---|---|---|---|
| DGX SuperPOD H100, [NVIDIA-H100](sources.md#nvidia-h100) | 64, 8, 1, 1 | 32, 64, 96, 128 | 8, 16, 24, 32 | 4, 8, 16, 16 | the same |
| DGX SuperPOD B300 with XDR, [NVIDIA-B300](sources.md#nvidia-b300) | 144, 8, 1, 1 | 72, 144, 288, 576, 1296 | 8, 16, 32, 64, 144 | 4, 8, 18, 36, 72 | the same |
| DGX SuperPOD Vera Rubin NVL72, [NVIDIA-VR](sources.md#nvidia-vr) | 144, 4, 1, 2 | 288, 576, 1152, 2592 | 32, 64, 128, 288 | 18, 36, 72, 144 | 16 spines do for the smallest, else the same |
| HGX B300, [NVIDIA-HGX](sources.md#nvidia-hgx) | 128, 8, 2, 2 | 32, 64, 128 | 8, 16, 32 | 4, 8, 16 | the same |

The DGX SuperPOD GB200 ([NVIDIA-GB200](sources.md#nvidia-gb200)) has three tiers. For 2, 4, 8 and 16 units it prints 64, 128, 256
and 512 leaves, 48, 96, 192 and 384 spines, and 18, 36, 72 and 144 cores. For groups of 18, pods
of 8 leaves and equal trunks those are the fewest switches with no more cables up than there are ports in use, which
`rails.TestThree` finds by trying each. `Three` may take more, and finds a design with fewer switches.

Agreement shows that the plan follows the same rules as these designs. It does not show how one of them performs.

## Planes

The planes of separate boxes are seen from the cables. Those inside one box, as of XDR, are not looked at; see
[the figures](topology.md#planes-inside-a-switch).

## Loads

What rails gain is in the load of cables under a pattern of traffic: with even spread and as many cables up in both cases, a ring
for each rail puts s/u on a cable up, and R/u if all ports of a host are on one leaf. That is a count of ours: where the hosts of
a ring follow each other leaf by leaf, only the last on a leaf sends out of it, by each port that it has there, which are s or R.
Nothing here computes loads: they [follow from routes](routes.md), for any fabric alike.

## Size

1296 hosts of 8 adapters on 144 leaves and 72 spines are answered in some hundredths of a second, with every cable at random
too. Work is counted as it is done, and beyond a bound `ErrSize` says so.
