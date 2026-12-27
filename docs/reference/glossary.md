# Glossary

Words as flightpath uses them. A word that has a definition with numbers in it has it on the page that is linked.

| Word | Meaning |
|---|---|
| Act | A change that a driver asks for: a cable, the power of an enclosure, or a fault |
| Adapter | A network card of a host. Its number in the host is its rail, where there are rails |
| Bisection bandwidth | The least that one half of the network can send to the other. [There are two definitions](../math/topology.md#the-figures) |
| Blocking factor | The rate of a leaf's ports for hosts over that of its cables up. 1:1 is called non-blocking. Also oversubscription |
| Bracket | A figure between a lower and an upper bound, each with its reason. It is exact where they are equal |
| Cable, link | What joins two ports. A link is up if the cable is in and both ends have power |
| Channel | One direction of a cable |
| Credit | What a card or a port may still send without a loss, as the other end has room for it. [How a card is told](credits.md) |
| Dragonfly, Dragonfly+ | Groups of switches in which each two groups are joined. [Its page](../math/dragonfly.md) has the shape |
| Enclosure | A device with power and ports, such as a server or a switch |
| Fat-tree | Leaves and one or more levels of switches above. [How one is recognised](../math/topology.md#is-it-a-fat-tree) |
| Fault | What somebody makes fail in a network on purpose. [The kinds](../guides/embed.md#faults) |
| GUID, LID | The fixed name of an InfiniBand port, and the address that the subnet manager gives it |
| Host | A device that uses the networks, by the adapters in it: a server, or a compute tray. The other enclosures are switches |
| Hop count | How many switches are on the way between two adapters |
| Ideal | What the file says that a network is meant to be. What is off it is a deviation, and no error |
| Leaf, spine, core | A switch that hosts are cabled to, one above, and one above that |
| Level | How far up a switch is, 1 for a leaf |
| NMX-C | NVIDIA's gRPC interface for the partitions of an NVLink domain |
| OpenSM, ibsim | An open subnet manager of InfiniBand, and a program that simulates a fabric for it |
| Partition | Ports or GPUs that may reach each other, and no others. In InfiniBand a P_Key names it |
| Path | What one act of the operator API pulls and puts back. Here every cable is a path of its own, by the name of its end `a`. In parliament it is several links that are pulled together |
| Plane | One of several networks that reach the same hosts and share no switch |
| Primary switch | The switch of an NVLink domain that serves NMX-C |
| Radix | How many ports a switch has |
| Rail | The adapters with one number, of all hosts |
| Rail-optimized | The adapters with one number, of a group of hosts, are on one leaf. [Its page](../math/rails.md#the-words) has the conditions |
| Site | All enclosures and cables that the networks run over |
| Snapshot | What a site or a network holds at one instant, to go back to |
| Stand-in | What flightpath assumes where nobody has shown what the real thing does. [The list](../stand-ins.md) |
| Terminal | One port of an adapter, in the figures |
| Tolerance | How far off its ideal a network may be before a check fails |
| UFM | NVIDIA's manager for InfiniBand fabrics |
| Worst-case throughput | The part of its rate that each terminal keeps under the worst traffic, with ideal routing by the ways asked for. [Its definition](../math/topology.md#the-figures) |
