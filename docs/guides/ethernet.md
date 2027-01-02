# Ethernet

`flightpath ethernet` runs all switches of an Ethernet in one process. The hosts are virtual machines or programs. Flightpath
carries their frames over the cables. If a cable is out or a switch has no power, frames take another way, or are lost if there is
none. Each switch speaks LLDP.

## Run it

This makes a network of eight hosts with two ports each, and runs it:

```sh
flightpath make mgmt --hosts 8 --adapters 2 --technology "Ethernet 25" > mgmt.yaml
flightpath ethernet mgmt.yaml --dir eth
```

Each port of a host is then on a pair of Unix sockets below `eth/mgmt/sockets`. Options put it on something else. This has the
first port of each host on a tap and the second on sockets, and the taps and the directories have to be there before:

```sh
flightpath ethernet mgmt.yaml --dir eth --tap 'host-%n/eth0=sw%n' --sockets 'host-%n/eth%c=/run/lab/%n/net%c'
```

Once the network is up, it prints a line of JSON: the address of the operator API, the file of its token, and under `networks` the
file `neighbours.json`, [which has what the switches hear](#what-the-switches-do). It runs until SIGINT, SIGTERM or SIGHUP, and
needs no special rights while it runs. [Flightpath by itself](alone.md) says how to pull cables, switch power and take snapshots
with the API, and what `--dir` keeps. [`flightpath serve`](alone.md) takes the same options and runs other networks beside this
one.

- **A host's port** is one that `--tap`, `--sockets`, `--udp` or `--remote` names. After the `=` stands where its frames come
  from. Each letter after a `%` stands for the same text on both sides, and is there once before the `=`. You can give each option
  more than once. If several name one port, the first `--tap` counts, then the first `--sockets`, `--udp` and `--remote`. If you
  give none of these options, each port is on a pair of sockets, `mgmt/sockets/HOST-PORT` in `--dir`.
- **A device** is a switch or a host that flightpath runs in QEMU from an image that you bring:
  `--device 'mgmt-leaf-%n=sonic.yaml'`, with `--qemu` for the QEMU to use. [Devices](devices.md) says how. `--check` does all
  that comes before the network starts, prints what it found, and ends.
- **Names** are those of the file: the first port of a host is `host-1/eth0`, and that of a switch `mgmt-leaf-1/swp1`.
- **If something is missing at the start**, for example a tap that is not there or belongs to another user, flightpath ends with
  exit code 10 and a line for each port. An option that names no host's port with a cable is refused with code 2.
- **If something is missing later**, when its cable is in, flightpath logs it, and the rest goes on. It tries again at each change
  of a cable or of power, and every 10 s. If somebody removes a tap while flightpath uses it, that is logged too, but not tried
  again: pull its cable and put it back once the tap is there again.
- **The way out**: `--uplink mgmt-leaf-1/swp64=up0` connects a port of a switch to the tap `up0`, and so to a router or a network
  outside. No cable of the file may be in that port. With one that is up there, flightpath does not start. If a plug comes into
  the port later, flightpath logs that, and the way out is cut until the plug is gone. The uplink works while the switch has
  power, and without that its tap has no carrier. There is only one uplink, because two into the same network would make a loop
  that nothing breaks. Some bridges send a frame back to where it came from. So flightpath drops a frame from the uplink if its
  address belongs to a host at a port. LLDP goes out by the uplink too. Its bridge should not pass that on, and bridges do not
  unless you tell them to.

## How a host connects

| Way | Needs | Good for |
|---|---|---|
| [Tap](#a-tap) | Linux, and somebody with `CAP_NET_ADMIN` who makes the taps | Programs that have a tap of their own, such as tyto |
| [Sockets](#sockets) | A directory | QEMU, and programs of your own |
| [UDP](#udp-from-qemu) | An address that the guest's computer reaches | QEMU on another computer, with nothing beside it |
| [`ethernet-ports`](#hosts-on-other-computers) | The same, and flightpath on that computer | Taps and sockets on another computer |

### What a card sees of its cable

A host's port has a link while its cable is in and both ends have power. A tap or a `.sw` socket is open only while the port has a
link, and that is what a card can see:

| The host's port is on | Without a link |
|---|---|
| A tap | It has no carrier (`NO-CARRIER`), about a second later at most. So has a bridge with no other port that has one. A guest on another tap of that bridge sees nothing |
| Sockets | PATH`.sw` is not there. A card that takes this for its link, as [cuckoo](https://github.com/sineferro/cuckoo) does, tells its driver within a second. QEMU's `-netdev dgram` drops what the guest sends, says nothing, and goes on once the socket is back |
| UDP | Nothing shows it. Frames are lost |
| `ethernet-ports` | Its taps and sockets are as those above. It hears of a change at once |

The same happens when flightpath ends, and the link is back when it runs again with the cable in. `ethernet-ports` takes the link
away when flightpath has been silent for more than 6 s.

**A guest whose card cannot see it has to be told** by whoever runs it, for example with `set_link` in QEMU's monitor, or
`machine-cable` and `machine-link` in tyto. Else it says that its link is up, and keeps an old neighbour until its hold time is
over.

A link that works badly is up: one with `loss`, even of all frames, or with `delay`, and one to a switch that hangs. So is one
whose other end has lost all its other cables. Pull a cable to have a card see something.

**Nor does flightpath see the card.** If the virtual machine or the program at a port stops, the link stays up for the API, as
its cable is in and its host has power.

### A tap

Two programs cannot share a tap. So each card needs a tap for the virtual machine, a tap for flightpath, and a bridge that joins
them. Whoever sets up the lab makes them, with `CAP_NET_ADMIN`. Flightpath itself only needs `/dev/net/tun`. This is for Linux
only:

```sh
n=1
ip link add br$n type bridge mcast_snooping 0 group_fwd_mask 0x4000
ip tuntap add vm$n mode tap user "$USER"
ip tuntap add sw$n mode tap user "$USER"
for i in br$n vm$n sw$n; do ip link set $i addrgenmode none arp off mtu 9000; done
ip link set vm$n master br$n; ip link set sw$n master br$n
for i in br$n vm$n sw$n; do ip link set $i up; done
```

The virtual machine uses `vm1`, and flightpath uses `sw1`. `group_fwd_mask` lets LLDP through, which a bridge otherwise keeps for
itself. The other settings stop your computer's own kernel from speaking into the lab.

Flightpath cannot see the bridge or its settings. Without the mask, switches and hosts do not hear each other's LLDP. With a
smaller MTU, large frames are lost, and nothing says so.

### Sockets

Sockets need no rights and no bridge. The two programs make them, in a directory that has to be there. The path of one has 103
bytes at most, so in a deep directory give a shorter `--dir`, or `--sockets`. There are two unix datagram sockets for each port,
and each datagram is one frame. Flightpath has PATH`.sw`, and the virtual machine has PATH`.vm`. Either side can start first, and
can go and come back. Flightpath removes PATH`.sw` while the port [has no link](#what-a-card-sees-of-its-cable). A program that
sends then gets an error (`ENOENT`), and the frame is lost as at any port without a link. QEMU uses the sockets so:

```
-netdev dgram,id=net0,local.type=unix,local.path=/run/lab/1/net0.vm,remote.type=unix,remote.path=/run/lab/1/net0.sw
```

The guest then has no checksum offload and no segmentation offload.

**On Linux** set the sysctl `net.unix.max_dgram_qlen` to 512 before flightpath and the virtual machines start. It is how many
frames wait in a socket until its reader takes them, and a new network namespace, such as a container's, has 10. With so few, a
burst of a guest finds PATH`.sw` full, and a program that does not wait then loses the frame, which flightpath cannot see. The
limit is that of the namespace in which a socket is made, at that moment: flightpath's for PATH`.sw`, and the virtual machine's
for PATH`.vm`. With 512 the sender's own buffer is full first, after some 280 short frames if it has the usual size.

**On macOS and FreeBSD** the system limits these sockets more. What follows was read in the sources of the two kernels, and
nobody has tried it:

- **macOS** sends no datagram longer than the socket's send buffer, which has 2048 bytes unless the program asks for more, and a
  receive buffer has 4096. Flightpath asks for 1 MiB each for PATH`.sw`. The program at PATH`.vm` has to do the same with
  `SO_SNDBUF` and `SO_RCVBUF`, or its large frames are lost.
- **FreeBSD** sends no datagram over 8192 bytes, whatever the buffers are. For longer frames set the sysctl
  `net.local.dgram.maxdgram` to 9238. A receive buffer has 16 KiB unless the program asks for more.

### UDP from QEMU

`--udp 'host-%n/eth0=:900%n'` gives a host's port its own UDP port. Each datagram is one frame:

```
-netdev dgram,id=net0,local.type=inet,local.host=192.0.2.7,local.port=9000,remote.type=inet,remote.host=192.0.2.1,remote.port=9003
```

This is faster than `ethernet-ports`: 12 Gbit/s from a guest with an MTU of 9000, where `ethernet-ports` had 7. But it does less:

- If a frame is longer than the network allows, it goes in fragments of IP. Some networks drop those.
- Flightpath learns the guest's address from its frames. So after flightpath starts, or a NAT changes, nothing reaches the guest
  until it sends.
- Neither the log nor `neighbours.json` says that a guest is silent.
- If two guests use one port, the last one to come has it.

## Hosts on other computers

All switches stay in one process. If a host is in another pod or on another computer, UDP carries its frames, over IPv4 or IPv6.
Run `flightpath ethernet-ports` once in each such pod, next to the taps or sockets of its hosts:

```sh
flightpath ethernet mgmt.yaml --dir eth --remote 'host-%n/eth%c' --remote-listen :8433      # where the switches are
flightpath ethernet-ports --to flightpath.example:8433 \
  --tap host-3/eth0=sw3 --sockets host-4/eth0=/run/lab/4/net0      # in the rack's pod
```

`ethernet-ports` knows nothing of the network and has no token. So you name each of its ports in full. It prints
`{"ports":["host-3/eth0",...]}` once it has seen that its taps and sockets are to be had. If one is missing then, it ends
with exit code 10. It opens each while flightpath says that the port has a link. If one goes away later, it logs that and
opens it again as soon as it can. With `--remote-listen` the line of `flightpath ethernet` has `"ethernet":{"listen":...}`
for the network too, with its address.

**Nothing is secret, and nobody proves who they are.** Anybody who reaches the address of `--remote-listen` can act as any host of
`--remote`. They can take a port from the host that has it, and read what is sent to it. Use this only in a network that you
trust, for example inside a cluster. Flightpath drops malformed datagrams.

- **Names**: a port is `ENCLOSURE/PORT`, as `host-3/eth0`. Each datagram has the first 8 bytes of the SHA-256 of that name.
- **Start order**: any. `ethernet-ports` says hello for each port once a second, and flightpath answers. So a port works about a
  second after the later start, also if either side was killed. Neither keeps anything about it on disk.
- **A port that has not said hello yet** is like a host that is off. Its cable is up, and frames to it are lost.
- **A new address of the pod**: flightpath takes it with the next hello. Behind a NAT, that is the NAT's address. If the pod's own
  address changes while `ethernet-ports` runs, it takes about 8 s. After 6 s without an answer `ethernet-ports` begins again and
  looks up the name in `--to` again.
- **Two that claim one port**: the one that came last has it. Flightpath refuses the other, which logs that. The other gets the
  port back when the first has been silent for more than 6 s. The log of `flightpath ethernet` names both addresses once.
- **A refused port**: if no cable ends at a port, or `--remote` does not name it, both sides log that. It works as soon as that
  changes.
- **Another version**: if one side cannot read what the other's version sends, it logs that once, and the port does not work. Run
  the same version on both.
- **Several addresses on one computer**: name one in `--remote-listen`. With `:8433` alone an answer may leave from another
  address than the one in `--to`, and `ethernet-ports` ignores it.

All else is the same as for a host on this computer: cables, loss and delay, power, LLDP and the uplink.

If one side is silent for more than 6 s, the other says so:

| Where | What it says |
|---|---|
| Log of `flightpath ethernet` | `a port of another computer is silent`, and later `a port of another computer is heard again` |
| `neighbours.json` | `"remote": "silent"` at the switch's port, or `"remote": "not heard yet"` if nothing ever came. The rest is what LLDP last said, until its time is over |
| Log of `ethernet-ports` | `flightpath is silent`, and later `flightpath answers` |

This is about `ethernet-ports` and its tap, not about the host behind it.

A whole Ethernet can be spread over computers as well, [by pod](split.md).

### Loss and speed

A datagram has at most 1232 bytes. So it needs no fragments of IP in a network with an MTU of 1280 or more, whatever MTU the hosts
have. A frame of 1514 bytes takes 2 datagrams, and one of 9018 bytes takes 8. **If one datagram is lost, the whole frame is
lost**, and nothing here sends it again. If the network loses 1 % of the datagrams, it loses 2 % of the short frames and 8 % of
the long ones.

It is slower than a tap at the same process. This was measured with one TCP connection between two hosts on taps, all on one
computer, with an MTU of 1450 bytes in the network between:

| MTU of the hosts | Both at `flightpath ethernet` | Both by `ethernet-ports` | An echo of 64 bytes, by each |
|---|---|---|---|
| 1500 | 9.8 Gbit/s | 2.3 Gbit/s | 0.014 ms, 0.030 ms |
| 9000 | 35 Gbit/s | 4.9 Gbit/s | 0.012 ms, 0.033 ms |

In a flood the system drops datagrams when a socket is full. `nstat -az UdpRcvbufErrors` counts them. Set `net.core.rmem_max` and
`net.core.wmem_max` to 4 MiB, and the sockets have all the room that they ask for.

[internal/ethernet/tunnel](../../internal/ethernet/tunnel) has the format of the datagrams, for another program that has hosts'
ports.

## What the switches do

- **Forwarding**: all switches share one table of addresses. A frame goes to the port where its address was last heard, by a
  shortest way that is up. If there are several such ways, each switch chooses one by the two addresses and its own name, so a
  flow keeps its way.
- **Broadcasts**: a broadcast, or a frame to an unknown address, is copied once for each host's port that it can reach. The copies
  are made where the frame came in. So loops in the cables do no harm, and there is no spanning tree.
- **Addresses**: a switch forgets an address when its port loses the cable, and 300 s after its last frame. A port has at most
  1024 addresses. A frame to any further address goes to every port.
- **LLDP**: each port of a switch sends when its cable comes up, 3 more times a second apart, and then every 30 s. Hosts keep it
  for 120 s. The system name is the switch, the port id is the port, and the port description is the other end of the cable, for
  example `host-1/eth0`. A switch answers a new neighbour at once.
- **Link-local frames**: LLDP and the groups `01:80:c2:00:00:00` to `0f` are for the other end of a cable only. No switch passes
  them on. A cable from host to host passes everything.
- **A plug in another port** leads where the plug is.
- **`loss` and `delay` of a cable** act in each direction, on LLDP too. No counter of a guest's card shows the frames that `loss`
  takes, and flightpath does not count them either. `--seed` makes other frames get lost. When you change either, the frames on
  their way are lost.

`neighbours.json`, in the directory of the network in `--dir`, has what each switch hears, by the switch's port. Flightpath
replaces the whole file within a second of a change, so you can read it at any time. A port has one neighbour, the last that
spoke:

```json
{
  "mgmt-leaf-1/swp1": {
    "chassis": "52:54:00:00:01:00",
    "port": "52:54:00:00:01:00",
    "portDescription": "enp1s0",
    "system": "host-1"
  }
}
```

## RDMA between guests

Linux's software RoCE (`rdma_rxe`) can, on a busy computer, report a message as good whose bytes are torn. We saw it in a trial,
and take it for a fault of the driver's. A test that sends data between guests by it should check the length and all bytes.

## Limits

A guest that sends more than this loses the rest, and does not stop the others:

| | |
|---|---|
| A frame | 9238 bytes: an MTU of 9216, the header and two tags |
| Frames that wait for a host that does not take them | 512, and as many again on another computer |
| Frames from another computer that wait for a part | 16 for each port |
| Frames for all ports, from one port | 1000 a second |
| Frames held by a delay | 1024 for each direction of a cable |

There are no VLANs, LACP, MLAG or IGMP, and a switch has no address, management or counters of its own. A tagged frame passes
unchanged. An address is the same host in every VLAN. A switch that does more than this is [a device](devices.md).
