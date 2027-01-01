# The file of a network

`flightpath make` writes it, `flightpath report` and `flightpath serve` read it, and so does the package `topology/cabling`. It is
YAML. [rails.yaml](../../examples/networks/rails.yaml) is an example.

| Key | Holds | Without it |
|---|---|---|
| `apiVersion`, `kind` | `flightpath/v0`, `Network` | Refused |
| `technology`, `lanes` | What each cable is, as `NDR` with 4 lanes | Refused |
| `shape`, `blocking`, `throughput`, `rails` | What it is meant to be: `fat-tree` or `dragonfly`, the blocking factor at most as `"2:1"`, the worst-case throughput at least as `"1/2"` or `1`, and the number of rails. [Which to ask for](../guides/fabric-report.md#ideals-and-tolerances) | Not told |
| `tolerance` | How far off that it may be before a check fails: `blocking`, the factor that is still taken, `throughput`, the part that is, and `cables`, how many may not fit | Not at all |
| `deviationAcceptedBy` | Who has decided that it is as it is, or why, in any words. Then no check fails for it | Nobody has |
| `adapters` | The ports of every host in [their order](#names), each with its `rail` and `plane` | There are none |
| `hosts` | By name, with the `group` whose rails share leaves | There are none |
| `switches` | By name, with `level` (1 for a leaf), `plane`, `group` in a dragonfly, how many `ports`, and how many of these are for `hosts`, which are [the first](#names) | There are none |
| `cables` | A list, each with the ends `a` and `b` as `leaf-1/p3`. A host is in `a` | There are none |

`leaf-{1..8}` is eight switches, and beside it `spine-1/p{1..8}` is a port for each, by order. Each name can hold one range.

## Names

**What the file calls a host, a switch or a port, everything calls it**: the report, the running network, its log and its API. A
port is `host-1/eth0`, with a name that its technology gives it:

| `technology` | A host's ports, in the order of `adapters` | A switch's ports |
|---|---|---|
| `Ethernet 25` and the like | `eth0`, `eth1` and on | `swp1`, `swp2` and on |
| `NDR` and the others of InfiniBand | `hca0`, `hca1` and on | `p1`, `p2` and on |
| `NVLink` | `gpu0-nvlink0`: the GPU, then its port. The GPU of rail 1 is `gpu0`. Without rails the first adapter of each plane is a port of `gpu0`, and plane 1 has `nvlink0` | `p1`, `p2` and on |

A switch with `ports: 8, hosts: 4` of InfiniBand has `p1` to `p8`, of which `p1` to `p4` are for hosts and `p5` to `p8` for
switches. Port 1 in words is `p1` or `swp1`, and that of a host `hca0`, `eth0` or `gpu0-nvlink0`.

**A host that is in several files is one host**, and in files that run together a port has one cable, and no switch has the name
of another switch, or of a host. So `flightpath make compute` calls its first leaf `compute-leaf-1`. In a file of your own,
begin a switch's name with the network's.

A file that people changed is read like one that was made. **It is broken**, and refused, if a port has two cables, if a name or
a port is not there, as `leaf-1/3` for `leaf-1/p3`, or with a key that is not above. **It is no error** if it is off what it is
meant to be, as every network is that has to fit a room: [`flightpath report`](../guides/fabric-report.md) says how far off it
is and by which cables.
