# Stand-ins

Nothing in flightpath has been compared with real hardware or its software. Where nobody has shown what the real thing does,
flightpath assumes something. This page lists these assumptions.

## NVLink

| Question | What flightpath does |
|---|---|
| Which switch is the primary | The one that `--primary` names, for the whole run. The others serve nothing |
| A plug that is moved to another port of the same network | The link is down until the plug is back, and the log says so once |
| A plug that is moved to a switch port of another network | Its own network has no link there. The other logs once that a cable is in its port that its file does not name, and nothing goes over it |
| When NMX-C answers | As soon as the primary has power. It needs no time to boot, and every change is done at once |
| Location of a GPU or a compute node (`loc`) | It is never given |
| `gpu_id` of a GPU, `partition_type` and `num_allocated_multicast_groups` of a partition | They are never given. NVIDIA's mock gives the first two: the number of the GPU's module, and that GPUs are named by their fabric ids |
| A partition that is made without a name | It has none. NVIDIA's mock calls it `partition-` and its id |
| Health of a GPU | Healthy if all links are up, `NO_NVLINK` if none is, `DEGRADED` between, as the protocol's file says of it: "One or more links are down". `DEGRADED_BW` is never served |
| Health of a compute node | Healthy if all its GPUs are. Unhealthy if none has a link. Unknown if the health of one is unknown. Else degraded, also if no GPU is without any link. The protocol's file says of that state "Some GPUs are degraded to NO_NVLINK", and has no other for a node that lost less |
| Health of a partition | The same, but `DEGRADED` if a GPU has no link, and otherwise `DEGRADED_BANDWIDTH`. The protocol's file says of `DEGRADED` "One or more GPUs has routing disabled", and that a GPU without a link is such a one is assumed. An empty partition is healthy |
| A GPU without power | It keeps its id, with `NO_NVLINK` |
| The fabric id | `IBGUID` is hexadecimal, with or without `0x`. It is what the host shows as the fabric GUID, in the same byte order |
| A new domain | It has no partition, and no default one either. **A real one is said to have one**: NVIDIA's mock begins with a partition of all GPUs, `Default` with the id 32766, as it says that a real controller does. There a GPU is taken until a client deletes that partition. Software that forgets this works here and may fail on a real rack |
| Ids of partitions | They begin at 1. None is given twice, except after a restore of the site. 32766 is left out, because some clients take it for a default partition |
| Multicast groups | There is no limit in all, unless `--multicast-groups` gives one. Flightpath then refuses a partition that asks for more than is left |
| Return codes | Which refusal has which code. If a client deletes a partition that is not there, it succeeds |
| Clients with TLS | With `--nmxc-client-ca`, every certificate that this CA has signed. infra-controller's handbook says that a switch may allow certain identities only |
| Version of the protocol | Flightpath refuses a client of another major version, but not one of another minor version |

## InfiniBand

| Question | What flightpath does |
|---|---|
| GUIDs | They are made from the names of enclosure and port, and are the same in every run: `02`, six bytes of the SHA-256 of the name, `00`, and 1 more for the port. No BMC is asked. The port of a card can be given another by `--data-port`. Flightpath refuses two that are the same |
| The GUID of an adapter | It is 1 less than that of its port, as ibsim has no other way, also where the port's is given. A card may say another of itself in its guest, as cuckoo does: there the adapter and its port have the same |
| Which GUID a port can have | Any but one that is 0 or has an odd first byte, or whose adapter's is so. OpenSM passes over a node or a port with 0. In an address of IEEE an odd first byte marks a group. Neither ibsim nor OpenSM is known to refuse one, so this is a choice of flightpath's |
| A node without power | Its links are down, and that is all. ibsim keeps the LIDs of its ports. A diagnostic program that is placed there still runs, and so does one in a guest |
| A guest with cards that is reset or hangs, or whose QEMU ends | Nothing changes on the fabric. The links stay active until the host has no power or the cable is out. On a real fabric the card itself answers for its port, so a guest that hangs changes nothing there either. A reset is thought to take the link down until the card has started again, but that is not shown |
| `LinkDownedCounter` | With ibsim's patches, both ends count 1 for each cable that goes out and each loss of power. A cable that is out when flightpath starts counts 1 too, as ibsim begins with all links up. A card that was without power keeps its counters. A real one is thought to begin at 0 |
| A plug that is moved to another port of the same network | The link is down until the plug is back, and the log says so once |
| A plug that is moved to a switch port of another network | Its own network has no link there. The other logs once that a cable is in its port that its file does not name, and nothing goes over it |
| Speed of a cable | There is none, unless `--cable-limit` sets one. That has nothing to do with the rate that the file and the ports have |
| The buffers of a cable with a limit | 128 KiB for each direction and one lane, shared by all ports that send to it. Real switches have a buffer for each lane, of a size that few makers publish |
| Who goes next on a cable with a limit | The ports in take turns, packet by packet. Real switches weigh lanes and have more ways |
| A card that cannot be told to wait | Its packets are lost at random where its cable is full. A real card always waits. To lose the last to come would shut out some senders for good |
| Packets that wait in a circle | Those at one port of it are given up within about 0.5 s, and that is said. A real switch drops what has waited longer than a set time |
| A lower width or speed | It is so at once, and the link stays up. A real link is thought to need a new training first, for example by `ibportstate LID PORT reset` |
| Lanes of a cable | Four on each, whatever `lanes` in a network's file says |
| A P_Key where a switch checks what comes in | A packet of a limited member passes a port that has the P_Key as limited or as full. OpenSM gives the switch's port the member's own P_Key, so a stricter rule would cut limited members off. Whether real switches have this rule is not shown |
| When a P_Key is in force | Mostly a moment after the change is done. Nobody knows whether UFM answers before or after that |
| A port with too many P_Keys | Flightpath refuses the change. A port of ibsim has room for 63 beside the default one. OpenSM would leave out the rest, and only its log would say so |

## UFM

| Question | What flightpath does |
|---|---|
| What UFM answers | The shapes are those that infra-controller reads and that its mock gives. infra-controller says that UFM gives another shape without any parameter, and does not give members and QoS together in a list. Flightpath gives both |
| UFM's version | 6.19.0. According to infra-controller, the default partition has a membership from that version on |
| UFM's refusals | Which refusal has which status. If a client removes a member that is not there, it succeeds, as in NVIDIA's mock |
| UFM while its subnet manager does not run | It answers reads from what is known, and refuses a change with 503. Nobody knows what a real one does |
| Members of a partition | Flightpath refuses a member that is no adapter's port of the fabric, as NVIDIA's mock does. It takes one that has no link, and OpenSM gives it the key when it finds it. What a snapshot has is kept, and OpenSM passes over a port that is not there |
| Several P_Keys of a port that are each to be the first | Flightpath takes them, and OpenSM puts the highest one first. infra-controller asks for this with every member |
| The default partition | It is `management`, with IPoIB and full members, as OpenSM is told. No change is taken, even one that would change nothing. Its ports are not listed, although every port is in it. infra-controller takes a listed port for one more partition, and then waits for ever for the port to be in its tenant's partition alone. NVIDIA's mock lists none either. UFM's handbook shows ports there, so this is open |
| The QoS of a partition that was given none | An MTU of 2 KiB, a rate of 2.5 Gb/s and the service level 0, as in NVIDIA's mock. Flightpath refuses what infra-controller could not read back |
| Names in the list of ports | The adapter's port is `dname`, its enclosure is `system_name`, and the adapter's GUID is `systemID` |
| A port without a link in the list of ports | It is in the list as `Down`, at once, with the LID that it had. UFM shows what its subnet manager last saw |
| `index0` of a member | The value that the client asked for, not the P_Key's place in the port's table |

## Ethernet

| Question | What flightpath does |
|---|---|
| How a fabric finds its ways | At once, and by the shortest. A real one needs a moment, and a routing protocol that is not here |
| A broadcast over a cable with loss | Each host's copy is lost by itself. In a real fabric all hosts behind the cable lose the same frame |
| What a cable with loss shows | The frames are gone, and no counter says so, neither the guest's card's nor one of flightpath's. A real bad cable mostly shows as frames with a wrong checksum at the receiver |
| A plug that is moved to a switch port of another Ethernet | A real switch would pass the host's frames. Here the host's port stays a port of its own network, so nothing goes over it, and the other network only logs it |
| Where an address is | All switches learn it at once, from its first frame, as they have one table. Real ones each learn by themselves, or tell each other by a protocol |
| Which of several ways a frame takes | The two MAC addresses choose it, and nothing else. Real switches mostly take IP addresses and ports into account too, so there two flows between the same hosts may go different ways |
| A flood of broadcasts | 1000 a second from a port are passed on. Real switches have a limit that somebody sets, or none |
| How long an address lives, and how many a port has | 300 s and 1024 |
| LLDP of a switch | When it speaks and what it says. The address is made from the switch's name: `02` and five bytes of its SHA-256. A real switch says more |
| A switch that gets power | It passes frames and speaks LLDP at once. It needs no time to boot |
| A fabric that is split over processes, with many cables out | Nothing that came down from the spine goes up again, as in a real fabric with a routing protocol for data centres. A network in one process uses any way that there is |
| How a part of a split fabric learns that a trunk failed | The process at the other end says so, or is silent for 4 s. A real port sees the light go out, and its routing protocol has timers of its own |
| A host that moves to another pod of a split fabric without a word | Other pods send to where it was until it speaks, or for 300 s. Within one process its old place is forgotten with the cable |
| Speed of a cable | There is none. A cable is as fast as the computer |
| A port that the guest of a device shuts (`device-ports-unseen`) | Not seen, as QEMU does not say it. The far end keeps its carrier, and LLDP runs out after its hold time. Also `power-at-once` is said of flightpath's own switches alone: a device boots for as long as it takes |
