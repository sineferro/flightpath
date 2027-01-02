# Run an Ethernet in parts

One `flightpath serve` runs all networks of a site, and that is the default. A large Ethernet can be split by pod instead: a
process for each pod, with its leaves and hosts, and one for the spine. They may be on one computer or on several, and go over
UDP between them. Nothing else changes for the hosts. Who does not split pays nothing for it, and sets nothing.

## The files

Name the pods in [the file of networks](alone.md#several-networks-of-a-kind), and give each Ethernet two addresses:

```yaml
apiVersion: flightpath/v0
kind: Networks
pods:
  p1: [leaf-1, leaf-2]
  p2: [leaf-3, leaf-4]
networks:
  mgmt:
    file: mgmt.yaml
    ethernet:
      remoteListen: "0.0.0.0:8433"   # where the spine's process listens
      spine: "spine.example:8433"    # by which the pods reach it
```

Give every process the same files, and say which part it is:

```
flightpath serve --networks site.yaml --dir run-spine --part spine
flightpath serve --networks site.yaml --dir run-p1 --part p1
flightpath serve --networks site.yaml --dir run-p2 --part p2
```

Without `--part` the same files are the whole site in one process.

- **A pod** is a list of enclosures. Name its switches. A host that you do not name is in the part of its switches, and you may
  name it too. What no pod names is in the part `spine`.
- **A name that is at no cable** of the networks is refused, as it is mostly a typing error.
- **A cable between two parts is a trunk.** One end is in a pod, and the other in the spine. A cable between two pods is
  refused, and so is a host whose switch is in another part. The error names the cable.
- **A pod without a switch of a network** takes no part in that network's split. So one rack can be a pod by itself, with its
  NVLink domain and no leaf: its process runs NVLink alone. Its hosts' Ethernet ports are in the part of the leaf that they are
  at, and get there as [ports on other computers](ethernet.md#hosts-on-other-computers): name them under `remote`.
- **`remoteListen` of a pod** counts only where a port of its own is under `remote`. On one computer that needs another address
  than the spine's, so give that pod a file of networks of its own. The networks and the pods have to be the same in all.

## What is split, and what is not

| Network | By pod |
|---|---|
| Ethernet | Yes, over trunks |
| NVLink | A domain is in one part, whole. No trunk is needed |
| InfiniBand | No. One subnet has one ibsim and one OpenSM, so `--part` refuses a file with one. Run it whole, in a `serve` of its own |

## What a trunk does

- **Ways**: each part knows from the files and from the others which cables are up, so a flow takes the way that it takes in the
  whole network. Two addresses keep to one of several equal ways, and stay in order.
- **Nothing goes up twice**: what came from the spine stays in its pod. In a whole network a way may lead through a third leaf
  when many cables are out. In a split one it does not, and the two hosts do not reach each other.
- **Broadcasts** go up by one trunk. The spine sends one copy down to each pod, with the list of its leaves with hosts, and
  the pod gives it to each of them, as if it had come by the trunk of each. A copy by a trunk with a delay goes by itself.
- **LLDP, tags and frames of up to 9238 bytes** pass as over any cable.
- **Carrier**: a trunk is up while both processes have its cable in, both ends have power, and the processes hear each other. If
  one end is pulled or loses its power, the other end loses its carrier at once, and flows take the other trunks.
- **Load**: any word of the other process keeps the carrier, and there is room for what the two say of their trunks however many
  frames wait. So trunks that are full lose frames and not their carrier.
- **Silence**: if a process ends or the network between them fails, the trunks lose their carrier within 6 s. If only one
  direction fails, the second end follows within 6 s more. Until then, what goes by these trunks is lost.
- **Coming back**: all of it comes back by itself about a second after the processes hear each other, in any order of starts.
  Nothing that an earlier run sent is taken. Addresses are learned anew.

## Not with devices

`--part` is refused with [devices](devices.md).

## Not beside a site

A split flightpath cannot run beside a site of parliament. Parliament speaks to one flightpath, and a part does not pass on what
it is told of cables and power to the others. So parliament takes no flightpath that runs with `--part`, and its status has
`split` as the reason. Run the networks whole there. A parent of your own that says `facts/set` to each part itself may have
them split.

## What you see

Each process has an API, a state and snapshots of its own, with the cables of its part and its trunks. An act on a trunk is done
in one of the two and takes the trunk down in both. These belong to one end alone:

- **The status** has the cables and the power as its own process was told. A trunk that is fine here and has no carrier is down
  by `no-carrier`, with `value` for why. The changes have that as `carrier`, and GraphQL in `why`. `loss` and
  `delay` count for what this process sends by it: for both directions, set them in both.
- **`neighbours.json`** has the same word as `remote` of the trunk's port:

| `value`, `remote` | Why |
|---|---|
| `not heard yet` | The other process never said anything |
| `silent` | It says nothing any more, or does not hear this one |
| `no link` | The other end is out or has no power |
| `other files` | The other process was given other cables or pods. Its log says so too |

A plug can be moved within a part. A trunk whose plug is moved is down, with `other-port` as why in the part that was told, and
`no link` at the other end. It is up again when the plug is back. A plug does not go to a port of another part: that is refused.

## Who can join

**Nothing is secret, and nobody proves who they are**, as with [ports on other computers](ethernet.md#hosts-on-other-computers).
Whoever reaches `remoteListen` and has the same files can claim to be a pod, take its trunks, and read and send its frames. A
second program that claims a pod takes it from the first, which gets it back once the second is silent. What protects it is the
network between the processes: use one that is yours alone, or a VPN, and let only the pods' computers reach the port. The check
of the files guards against mistakes, not against people.

## Speed

Measured with one TCP connection between two hosts on taps at leaves of two pods, all on one computer, with three processes for
the split:

| MTU of the hosts | Whole, in one process | Split, over two trunks | An echo of 64 bytes, by each |
|---|---|---|---|
| 1500 | 10.6 Gbit/s | 2.1 Gbit/s | 0.030 ms, 0.088 ms |
| 9000 | 26 Gbit/s | 4.4 Gbit/s | 0.049 ms, 0.073 ms |

The computer was busy with other work, so take these as an order of magnitude. All trunks of a pod go through one socket.

[Loss and speed](ethernet.md#loss-and-speed) of the tunnel holds here too: a frame that loses a datagram is lost.

## In a program

`Config.Split` of package `ether` is a part, and `Config.Spine` the address. `fabric.Pods` and `fabric.Parts` say which cables a
part has, for its `Source`. With `fabric.Cables`, name the trunks in `Stays` of the `Portion`, so that one whose plug is moved is
down.
