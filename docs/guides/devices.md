# Devices

A device is a switch or a host of your network that flightpath runs in QEMU: you give it the image of the operating system, and
its ports are at the cables of the network's file. The cables, the power and the faults are those of any other enclosure, so you
can pull a cable of a real network operating system and see what it does.

Flightpath ships no maker's image and fetches none. You bring the image, under its maker's licence.

## What you need

- `qemu-system-x86_64` with `qemu-img` beside it or in `PATH`. `--qemu` names another one. [The image](container.md) of
  flightpath has one.
- An x86-64 image of the system, as qcow2 or raw. Others are converted first, by the `qemu-img` of your system, as with
  `qemu-img convert -O qcow2 system.vmdk system.qcow2`. The QEMU of flightpath's image reads only qcow2 and raw.
- KVM for an image that has to boot in minutes. Without it the guest is emulated, ten or more times slower.
- Memory: what the device's file says, for each device.

## A first device

A small Linux guest, which the repository's test of devices builds, shows all of it with public parts. From a checkout, on
x86-64 Linux with mtools, `jq` and flightpath in `PATH`:

```sh
make device                                   # builds the guest and fetches QEMU, both pinned, into local/device
mkdir try && cd try
cp ../local/device/guest/vmlinuz ../local/device/guest/initrd.gz .
truncate -s 4M config.img disk.raw
mformat -i config.img -v cidata :: && mcopy -i config.img ../internal/command/testdata/device/day0 ::
mformat -i disk.raw -v data ::
cat > guest.yaml <<EOF
apiVersion: flightpath/v0
kind: Device
memory: 256MiB
disk: {image: disk.raw, format: raw}
media: [{image: config.img, as: usb}]
management: {forward: {ssh: 22, snmp: 161/udp}}
ready: guest ready
arguments: [-kernel, "$PWD/vmlinuz", -initrd, "$PWD/initrd.gz", -append, "console=ttyS0 loglevel=3 panic=-1"]
EOF
flightpath make mgmt --hosts 2 --technology "Ethernet 25" > mgmt.yaml
set -- mgmt.yaml --dir run --qemu "$PWD/../local/device/qemu/bin/qemu-system-x86_64" --device mgmt-leaf-1=guest.yaml
flightpath ethernet "$@" --check
```

The guest plays `mgmt-leaf-1`, the one switch of that network. `--check` does all that comes before a network starts, prints
what it would run, and ends:

```
mgmt-leaf-1: guest.yaml, disk.raw (raw), 256 MiB, 1 processors, 2 port cards, KVM
memory: 256 MiB for 1 devices, 88 GiB are free
```

Then run it, and wait until the guest has booted:

```sh
flightpath ethernet "$@" --listen 127.0.0.1:8440 > ready.json &
until [ -s ready.json ]; do kill -0 $! || break; sleep 1; done
api() { curl -s -H "Authorization: Bearer $(cat run/token)" "http://127.0.0.1:8440/v0/$1" ${2:+-d "$2"}; }
until api status | jq -e '.enclosures["mgmt-leaf-1"].device.state == "ready"' >/dev/null; do sleep 1; done
api status | jq -c '.enclosures["mgmt-leaf-1"].device'
```

```
{"state":"ready","accelerator":"kvm","console":"/home/you/try/run/mgmt/console/mgmt-leaf-1",
 "management":{"snmp":{"address":"127.0.0.1:40091","protocol":"udp"},"ssh":{"address":"127.0.0.1:45027","protocol":"tcp"}}}
```

`accelerator` is what QEMU says that runs the guest: `kvm`, `hvf` or `tcg`, which is emulation and slow. The management port is
reached at those addresses. The guest has no SSH server and no SNMP agent: at its port 22 it says its
name, and this reads it.

```sh
port=$(api status | jq -r '.enclosures["mgmt-leaf-1"].device.management.ssh.address' | cut -d: -f2)
timeout 5 bash -c "head -n 1 </dev/tcp/127.0.0.1/$port"
```

Pull the cable of the second host, and look at the guest's console. `Ctrl-]` leaves `socat`.

```sh
api facts/path '{"path": "host-2/eth0", "out": true}'
socat -,raw,echo=0,escape=0x1d UNIX-CONNECT:run/mgmt/console/mgmt-leaf-1
```

At its prompt, `ip link show eth2` says `NO-CARRIER`: `eth2` is the guest's second port card, at `swp2`. `kill %1` ends
flightpath and the guest.

## SONiC

[SONiC](https://sonicfoundation.dev) has a virtual switch image, `sonic-vs.img`, which its public build pipeline makes
([sonic-buildimage](https://github.com/sonic-net/sonic-buildimage) says how). It runs as a switch of flightpath. We tried it on
2027-01-02 with [build 1322600][sonicbuild] of branch 202511 (`SONiC.202511.1322600-cca083555`), on x86-64 Linux with KVM. The
numbers below are of that build, on one computer with an AMD Ryzen AI Max+ 395.

The build's file `target/sonic-vs.img.gz` has 2.1 GB, and `sonic-vs.img` from it 6.6 GB. It needed no account. The pipeline
removes old builds, so keep your copy. Ours had the SHA-256
`aa81caf024a0dd4844c8e16df1eebf0ecaf34d818663ddf8c51aa4e4c80a295b` as `.img.gz`.

[sonicbuild]: https://dev.azure.com/mssonic/build/_build/results?buildId=1322600&view=results

This is [its file](devices/sonic.yaml). Put it beside the image.

```yaml
apiVersion: flightpath/v0
kind: Device
memory: 4GiB
processors: 2
disk: {image: sonic-vs.img}
management: {forward: {ssh: 22, snmp: 161/udp}}
arguments: [-global, virtio-net-pci.speed=40000, -global, virtio-net-pci.duplex=full]
```

### Two hosts through it

In `try`, as [above](#a-first-device), with `sonic.yaml` and `sonic-vs.img` there too:

```sh
flightpath ethernet mgmt.yaml --dir sonic --qemu "$PWD/../local/device/qemu/bin/qemu-system-x86_64" \
	--device mgmt-leaf-1=sonic.yaml --device 'host-%n=guest.yaml'
```

SONiC routes as it comes: `Ethernet0` has `10.0.0.0/31`, `Ethernet4` has `10.0.0.2/31`, and so on. So two hosts need nothing
typed in SONiC. Each host takes the other address of its port's pair. At the console of `host-1`:

```sh
ip link set br0 down; brctl delbr br0
ip addr add 10.0.0.1/31 dev eth1; ip link set eth1 mtu 9100
ip route add default via 10.0.0.0
```

At `host-2`, the same with `10.0.0.3/31` and `10.0.0.2`. Then `ping 10.0.0.3` on `host-1` answers, with `-s 8972` too. The
ports of SONiC take 9100 bytes: with the guest's 9200, a TCP connection sends frames that are too long.

To have it switch instead, remove the two addresses and put both ports into a VLAN. With two SONiCs in a row, type this
on both, as both come with the same addresses:

```sh
sudo config interface ip remove Ethernet0 10.0.0.0/31
sudo config interface ip remove Ethernet4 10.0.0.2/31
sudo config vlan add 10
sudo config vlan member add -u 10 Ethernet0
sudo config vlan member add -u 10 Ethernet4
sudo config save -y
```

The hosts then take addresses of one net, such as `192.168.10.1/24` and `192.168.10.2/24`, and need no route.

### What was seen

- **Login**: `admin`, with SONiC's public default password `YourPaSsWoRd`, at the console or by `ssh` at the forwarded port.
- **Ports**: the first port card is `Ethernet0`, the next `Ethernet4`, in steps of four: `swp3` is `Ethernet8`. The image has
  32 ports, and those without a card are `down`. LLDP names a port by its alias, as `fortyGigE0/8`, and `Ethernet8` is the
  description.
- **Times**: `ready` (the login prompt) after 27 to 30 s, and hosts reach each other after some 45 s, on a first start and
  after a power cycle. LLDP and SNMP start later: after 2.5 to 3 minutes. `sudo reboot` takes the cables' light after some
  30 s, and the device is `ready` again some 25 s later.
- **Memory**: QEMU held up to 3.1 GiB of the 4 GiB.
- **Cables**: a pulled cable, or a far end without power, is `down` in `show interfaces status`, on both sides where both are
  SONiC. Ask SONiC, not `ip link`, which showed the port up while the cable was out. With `loss` of 1 the port stays `up`.
- **Power**: switching off cuts it. Configuration that `config save` wrote is there after switching on.
- **LLDP**: SONiC names flightpath's switches, hosts and the other SONiC, and `neighbours.json` names SONiC's ports. Set
  `sudo config hostname NAME`, as every SONiC calls itself `sonic`.
- **SNMP** (community `public`) answers at the forwarded UDP port. The ports of the forwards change on each start.
- **Pasting** 1500 lines (140 KB) at the console arrived whole.
- **Speed**: one TCP connection between the two hosts carried 130 Mbit/s through one SONiC that routes, and 55 Mbit/s through
  two that switch. Without SONiC it carried 4 Gbit/s. It is an image to configure and to break, not to carry load.

## Cisco, Juniper and Arista

Their images come from the maker, each under its licence. **We have not tested any of them.** Each file says where its values
come from and when that was read. Check them against the maker's guide for your version.

| | File | Memory, processors | Disk, cards | Also | What a port is called |
|---|---|---|---|---|---|
| Cisco Nexus 9300v | [nexus9300v.yaml](devices/nexus9300v.yaml) | 10 GiB, 4 | SATA, e1000 | UEFI. Configuration as `nxos_config.txt` on a CD | `swp1` is `Ethernet1/1`, the management card `mgmt0` |
| Juniper vJunos-switch | [vjunos-switch.yaml](devices/vjunos-switch.yaml) | 5 GiB, 4 | virtio, virtio | `nested: true`, an SMBIOS product, configuration on USB | `swp1` is `ge-0/0/0`, the management card `fxp0` |
| Arista vEOS-lab | [veos.yaml](devices/veos.yaml) | 4 GiB, 2 | IDE, e1000 | Older images also boot from Arista's Aboot ISO | `swp1` is `Ethernet1`, the management card `Management1` |

Where the values are from, all read 2027-01-01:

- **Nexus**: Cisco's [Nexus 9000v (9300v/9500v) Guide, Release 10.5(x)][n9kv], its Overview and Deployment chapters. It asks
  for 10 GiB at least and recommends 12, and has a UEFI of OVMF's for QEMU. Its table has 64 line card ports.
- **vJunos-switch**: Juniper's guide "vJunos-switch for KVM". It needs VT-x in the guest (`nested: true`), which QEMU gives
  only where your computer lets a guest have guests. Juniper says never to cut its power, which can corrupt its disk; a cut
  is what switching off does here. `--fresh` gives a new disk.
- **vEOS-lab**: only community launchers, [vrnetlab](https://github.com/srl-labs/vrnetlab) and
  [GNS3's registry](https://github.com/GNS3/gns3-registry). **Arista's own guide was not read**, as its page does not load
  for a program. Its VMDK has to be converted to qcow2.
- **Catalyst 9000v** has no file here. Cisco's [developer page](https://developer.cisco.com/docs/modeling-labs/cat-9000v) asks
  for 12 or 18 GB of memory and 4 processors, and calls it a beta; community launchers give it virtio cards and its
  configuration as `iosxe_config.txt` on a CD. Its `ready` would be `Press RETURN to get started`.

A Nexus whose boot image no configuration sets stops at `loader>` after a restart, and is then never ready. Set it in its
configuration (`boot nxos bootflash:...`).

[n9kv]: https://www.cisco.com/c/en/us/td/docs/dcn/nx-os/nexus9000/105x/configuration/n9000v-9300v-9500v/cisco-nexus-9000v-9300v-9500v-guide-release-105x.html

## The file of a device

| Key | What it is | Default |
|---|---|---|
| `apiVersion`, `kind` | `flightpath/v0`, `Device` | needed |
| `memory` | 256MiB to 64GiB | needed |
| `processors` | 1 to 16 | 1, and 2 with 64 virtio port cards or more |
| `disk.image` | The image. It is never written to | needed |
| `disk.format`, `disk.bus` | `qcow2` or `raw`; `virtio`, `sata` or `ide` | `qcow2`, `virtio` |
| `firmware` | `bios`, `uefi`, or the path of a whole image of firmware | `bios` |
| `ports.model` | `virtio` or `e1000`, for the management card too | `virtio` |
| `ports.count` | 1 to 128 port cards, 112 at most with `e1000` | up to the highest port that has a cable |
| `management` | `none`, or `forward` with names and ports of the device, 8 at most: a number is TCP, and `161/udp` is UDP | `{forward: {ssh: 22}}` |
| `media` | 4 at most, read only: `image`, `as` (`cdrom` or `usb`), `boot`. `%h` in a path is the enclosure's name | none |
| `ready` | A text of the console, 64 bytes at most. `""` is ready as it starts | `login:` |
| `readyWithin` | 1s to 2h. After it the network's `trouble` names the device, also one that restarts over and over | `20m` |
| `nested` | The guest runs guests of its own. It needs a computer that lets it | `false` |
| `arguments` | More for QEMU, 32 at most, passed on as they are, but those that flightpath or a key here sets, as `-m` | none |

Paths are of the file's directory. Every image has to be there, and to start as its format does. With `-kernel` in `arguments` no
medium can have `boot`, as both want to be first.

## Which enclosure it plays

On the command line of `ethernet` and `serve`, `--device ENCLOSURE=FILE`, more than once. Letters after `%` are as those of
[`--tap`](ethernet.md#run-it). In a [file of networks](alone.md#several-networks-of-a-kind), `ethernet.qemu` and
`ethernet.devices`:

```yaml
apiVersion: flightpath/v0
kind: Networks
networks:
  mgmt:
    file: mgmt.yaml
    ethernet:
      devices: {mgmt-leaf-1: sonic.yaml}
```

- A **switch** that is a device: `swp1` is its first port card. You rename no cable.
- A **host** that is a device, as a router, a firewall or an appliance that is none of the switches: `eth0` is its first port
  card. All hosts of a file have the same `adapters`, so one with four ports means four adapters for each.

Refused, with code 2: a name that is no enclosure of the file; one that `--tap`, `--sockets`, `--udp`, `--remote` or `--uplink`
names too; a cabled port above `ports.count`; `--part`.

## What a device does to the network

- **States** are `off`, `booting`, `ready`, `halted` (its guest shut down) and `failed` (its QEMU is gone). Only at `ready` do
  its cables have a carrier; at the far end the link is `no-carrier` with the state. A `failed` device stays so until its power
  is off and on, as does a `halted` one. The events are `device` and, for a failure, `device-failed`.
- **Power** off ends QEMU at once, as a cut: the disk file stays whole, and the guest's system sees what a real one would.
- **Cables.** A pulled cable, or a far end without power, takes the link from the card. A QEMU that does not take that
  within 3 s is `failed`.
- **A port that the guest shuts is not seen** by the far end, as QEMU does not say it: its carrier stays, and LLDP runs out
  after its hold time.
- **LLDP.** The switches of flightpath hear the device, so `neighbours.json` has its own names for its ports. Between two
  devices all passes as on a wire.
- **Spanning tree** frames of a device pass flightpath's switches to the other devices, and no host. Through a device a loop can
  form, which `--check` names: the devices have to run a spanning tree, or route.
- **MTU.** A frame has 9238 bytes at most.

## Reaching it

- **Console**: a Unix socket, `DIR/NET/console/NAME`, that only you can open. Whoever connects gets the last 64 KiB and all that
  follows, and can type. Four may at once; one that does not read is closed. A whole configuration can be pasted: while
  the guest does not read, who types waits, and nothing is lost.
- **Management port**: the first card is on QEMU's own network, with no way out. Each forward is a port of `127.0.0.1` that QEMU
  picks, so read it from the status: `.enclosures.NAME.device.management.NAME.address`, with its `protocol`. Point `ssh`, an SNMP
  or a gNMI tool at it. The GraphQL `Enclosure.device` has the same.

## Disks

Each device has `DIR/NET/devices/NAME/disk.qcow2`, which is laid over the image, and `base.json`, which says which image it was
made over. It lasts over power cycles and over runs, so the configuration does. If the image has changed, the run is refused with
code 2: `--fresh` begins anew and erases these files. Keep your images out of `DIR/NET/devices`.

## What does not work with devices

| What | What you get |
|---|---|
| A time that goes at another scale than 1 | `devices` (409) on `clock/line`, as a guest goes by the real time |
| `snapshot`, `restore`, `restore/check` | `devices` (409). `networks/hold` and the next run with the same `--dir` work |
| `--part`, and so a network split over processes | Refused |
| A management port at a cable of another network | Not there |
| Guests that are not x86-64, other machines than `pc`, other formats than qcow2 and raw | Not there |

## Limits

128 ports, 4 media, 32 arguments and 8 forwards for each device, 32 devices a run, and all their memory below the computer's.
[Bounds](../bounds.md) has them all.

QEMU ends while a guest boots with some more than 112 `e1000` port cards, so more are refused. A guest with 64 virtio port
cards or more needs 2 processors for their interrupts, as far as we have seen: a file that says none gets 2, and one that says 1
is warned of.

## Security

- The forwards and the consoles are for the user who runs flightpath and for programs on that computer: the forwards are on
  loopback only, which every user of it can reach, and the consoles are sockets that only your user can open.
- QEMU runs as you, with your environment. A device's file can pass QEMU anything in `arguments`, so treat a device file as a
  program: run only files and images that you trust. [Security](../security.md) says what flightpath takes for granted.
