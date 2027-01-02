# Flightpath by itself

`flightpath serve` runs networks from their files, and `flightpath ethernet`, `infiniband` and `nvlink` each run one in the same
way. The program holds the cables and the power itself, and an HTTP API changes them. This guide makes two networks, plugs
programs in, cuts cables, has a subnet manager crash, and goes back to a snapshot.

You need `curl`, `jq` and `python3`. For InfiniBand you need Linux, [ibsim](infiniband.md#ibsim-with-patches), OpenSM and
`infiniband-diags` too. Without them leave out `compute.yaml` and its options: `--routes`, `--ibsim`, `--umad2sim` and
`--opensm`.

## Make and run

Build flightpath first. You need Go 1.27 and git:

```sh
git clone --depth 1 https://github.com/sineferro/flightpath && cd flightpath && go build -o bin/ . && PATH=$PWD/bin:$PATH
make ibsim     # only for InfiniBand
```

Then, in the same directory:

```sh
flightpath make compute --hosts 8 --radix 4 > compute.yaml
flightpath make mgmt --hosts 8 --technology "Ethernet 25" > mgmt.yaml
flightpath serve compute.yaml mgmt.yaml --dir run --routes --listen 127.0.0.1:8440 \
  --ibsim local/ibsim/ibsim --umad2sim local/ibsim/libumad2sim.so --opensm /usr/sbin/opensm > ready.json &
```

A `--dir` belongs to the networks that were first run in it, so give other networks another one, or `--fresh` to begin anew.

For one network there is a shorter command, with the options of its kind alone: `flightpath ethernet mgmt.yaml --dir one`. All
else in this guide is the same for it. `flightpath serve` refuses an option of a kind that none of its files is, with code 2.

A file is one network, and its name is the network's. [Making a network](cabling.md) says what is in it, and you may change it by
hand. `flightpath report compute.yaml` then says [what it is worth](fabric-report.md), and how far it is off what it was meant to
be. Once all networks are up there is a line in `ready.json`: the address of the API, the file of its token, and where programs
find each network.

Files on the command line are at most one Ethernet, one InfiniBand and one NVLink. A host that is in several files is one host,
so its power is one. A port is on one cable, so the same port with a cable in two files is refused. [Several networks of a
kind](#several-networks-of-a-kind) come in a file that names them.

| | A host's ports | A switch's ports | `technology` |
|---|---|---|---|
| Ethernet | `eth0`, `eth1` | `swp1`, `swp2` | `Ethernet 25` and the like |
| InfiniBand | `hca0`, `hca1` | `p1`, `p2` | `EDR`, `HDR` or `NDR`. Another is refused, as ibsim has none |
| NVLink | `gpu0-nvlink0` | `p1`, `p2` | `NVLink` |

**All names are those of the file**, so what `flightpath report` says of `host-3/hca0` can be put into a call as it is. [The names
of a file](../reference/network-file.md#names) say which port is which. `flightpath make compute` has the network's name in those
of its switches, as `compute-leaf-1`, as two files with a switch of one name cannot run together.

## Several networks of a kind

A site has a management and a storage Ethernet, InfiniBand rails that are subnets of their own, or several NVLink domains. One
`serve` runs them all from a file of networks, and each has only its own cables:

```yaml
apiVersion: flightpath/v0
kind: Networks
networks:
  mgmt: {file: mgmt.yaml}
  storage:
    file: storage.yaml
    ethernet: {seed: 7}
```

```
flightpath serve --networks site.yaml --dir run
```

The name of a network is that of the file of networks, and it is the one in the status, the faults, `networks/start`, `period`,
GraphQL, snapshots and `--dir`. `file` is the file of the network, as `flightpath make` writes it.

What is one network's own is under its kind, `ethernet`, `infiniband` or `nvlink`, with the keys that
[parliament](https://github.com/sineferro/parliament) takes for a network. A key is the option without the word of its kind, as
`ufm.listen` for `--ufm-listen` and `nmxc.listen` for `--nmxc-listen`. Lists are of several, as `sockets`, `taps` and
`data.ports`, and `data.limits` is `--cable-limit`. `nvlink` has `bmcs` too. A relative path is of the directory of the file of
networks. An InfiniBand needs `ibsim`, `umad2sim` and `opensm`, each one its own. The options of a kind are refused beside
`--networks`: those of all networks, as `--listen` and `--driven`, are options as ever.

Why a file: an option of one network among several would have to say which, in every value. The one network of a kind keeps
its options, and needs no file.

A port has one cable, so a host that is in two Ethernets is there by two ports. In the file of the second, give its hosts an
adapter more, and no cable to the first one. The second is then `eth1`:

```yaml
adapters: [{plane: 1}, {plane: 1}]
cables:
  - {a: "host-{1..8}/eth1", b: "storage-leaf-1/swp{1..8}"}
```

A plug that `facts/link` moves into a switch port of another network is gone from its own. The other network has a cable that
its file does not name: its log says so once, and nothing goes over it there. The status, `changes` and GraphQL have the link
down by `other-port`, with `to` for where the plug is. They do so too for a plug that is moved within an InfiniBand or an NVLink,
which do not follow it. Moved back, it is as before.

The file can name `pods` too, by which `--part` runs [one part of a large Ethernet](split.md) in a process.

Hosts of two NVLink domains are different hosts, and need different names, as `tray-{9..16}` for the second.

Addresses that nobody says are free ones: sockets in the directory of each network, and the ports of UFM and NMX-C that the
system picks. Two networks that are told one address cannot both have it.

## Drive it

The rest uses this:

```sh
call() { curl -s -H "Authorization: Bearer $(cat run/token)" "http://127.0.0.1:8440/v0/$1" ${2:+-d "$2"}; }
call status | jq '{seq, valid, why}'
```

An enclosure that QEMU runs as [a device](devices.md) has `device` in the status: its `state`, `accelerator`, `console`
socket and `management` addresses, each with its protocol. The events are `device` and `device-failed`. A site with one goes by
the real time, and refuses another scale, a snapshot and a restore with the word `devices`.

[The reference](../reference/operator-api.json) is an OpenAPI document, which the program has at `/v0/openapi.json` too.

### Ethernet, and a cable that is cut

If no option says what the hosts' ports are on, each is a pair of Unix sockets in `run/mgmt/sockets`, for QEMU's `-netdev dgram`
or any program. [Ethernet](ethernet.md#how-a-host-connects) has the other ways: taps, UDP and other computers. Save this as
`port.py`:

```python
# "port.py SOCKET" prints what comes to a port, and "port.py SOCKET TEXT" sends one frame to everybody.
import os, socket, sys

path, text = sys.argv[1], sys.argv[2:]
s = socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM)
if os.path.exists(path + ".vm"):
    os.unlink(path + ".vm")
s.bind(path + ".vm")
if text:
    s.sendto(b"\xff" * 6 + b"\x52\x54\x00\x00\x00\x01" + b"\x88\xb5" + text[0].encode().ljust(46), path + ".sw")
while not text:
    frame = s.recv(65536)
    if frame[12:14] == b"\x88\xb5":
        print(frame[14:].decode().rstrip(), flush=True)
```

Host 2 listens, and host 1 sends three times:

```sh
python3 port.py run/mgmt/sockets/host-2-eth0 & sleep 1
python3 port.py run/mgmt/sockets/host-1-eth0 "before"
call facts/path '{"path": "host-2/eth0", "out": true}'
python3 port.py run/mgmt/sockets/host-1-eth0 "while it is out"
call facts/path '{"path": "host-2/eth0", "out": false}'
python3 port.py run/mgmt/sockets/host-1-eth0 "after"
```

It prints `before` and `after`. An act is answered once the switches have it, so there is nothing to wait for.

### InfiniBand, and its routes

The leaf of host 1 has two cables up, `p3` and `p4`. This shows by which port it reaches each LID, before and after one is cut.
The output below has two lines of each table, side by side:

```sh
table() { awk "/'compute-leaf-1'\\)/,/dumped/" run/compute/routes/opensm-lfts.dump; }
table
call facts/path '{"path": "compute-leaf-1/p3", "out": true}'; sleep 1
table
```

```
0x0003 003 # Switch portguid 0x0207889e65c75100: 'compute-leaf-4'         0x0003 004 # Switch portguid 0x0207889e65c75100: 'compute-leaf-4'
0x000d 003 # Channel Adapter portguid 0x02843f429f4bb901: 'host-5/hca0'   0x000d 004 # Channel Adapter portguid 0x02843f429f4bb901: 'host-5/hca0'
```

All that went by port 3 goes by port 4. The link is down when the call is answered. The routes are OpenSM's, which sweeps in its
own time: wait for them, here by the second.

`iblinkinfo` and its like see the fabric with the environment that the network has in `ready.json`:

```sh
links() { env $(jq -r '.networks.compute.infiniband.environment | to_entries[] | "\(.key)=\(.value)"' ready.json) iblinkinfo -l | grep '"  *compute-leaf-1"'; }
links
```

### A snapshot, and a subnet manager that crashes

```sh
call snapshot "{\"file\": \"$PWD/one-out\"}"
call networks/fault '{"network": "compute", "kind": "manager-crash", "on": true}'
call facts/path '{"path": "compute-leaf-1/p3", "out": false}'; sleep 1
links
```

Port 3 is in `Initialize`, as nobody makes it active. Mended, OpenSM starts again, and the port is `Active`:

```sh
call networks/fault '{"network": "compute", "kind": "manager-crash", "on": false}'; sleep 3
links
call restore "{\"file\": \"$PWD/one-out\"}"
links
```

After the restore the cable of port 3 is out again, as it was in the snapshot. [The kinds of faults](embed.md#faults) are those of
the library.

### Later, and what happened

`schedule/add` has an act done `at` an instant or `after` a time, as `2s` or `1m30s`. `act` is the act's path with dashes, and
`body` what it takes. The answer has a number, by which `schedule/clear` takes it back and by which its events are found, and
`schedule` has those that wait and the one that is under way. A `wait` in the question for changes is until there is one, so
nobody has to ask again and again:

```sh
call schedule/add '{"act": "facts-link", "body": {"link": "host-2/eth0", "to": "mgmt-leaf-1/swp20"}, "after": "2s"}'
call "changes?after=$(call status | jq .seq)&wait=10s" | jq -c '.changes[]'
```

```
{"seq":14,"at":"2026-01-02T03:04:05.746426170Z","kind":"fact","key":"link/host-2/eth0","value":"up","to":"mgmt-leaf-1/swp20","actId":1}
```

### NVLink

A network with `technology: NVLink` is served as [NMX-C](../reference/nmxc.md), by the primary switch, which is the first that has
a cable unless `--primary` names another. `--nmxc-listen` is its address. The ids of its GPUs are read from the BMCs
that [the file of `--bmcs`](nvlink.md#the-file-of-the-bmcs) names, and without it the domain is of little use.

### Ask what hangs on what

`graphql` answers questions in GraphQL about the networks, all of one moment. It takes them by POST, as here, or by GET with
`query`, `operationName` and `variables` in the address. `--graphql=false` turns them off, which saves some memory, and the call
is then refused with `graphql-off`. [The schema](../reference/schema.graphql) has what
can be asked. What hangs on a switch, and which of its cables are up:

```sh
call graphql '{"query": "{enclosure(name: \"mgmt-leaf-1\") {ports {plugged {up} peer {enclosure {name switch}}}}}"}' | jq .data
```

Which hosts are cut off, as when a leaf is dark:

```sh
call facts/feed '{"feed": "mgmt-leaf-1", "on": false}'
call graphql '{"query": "{hosts(cutOff: true) {name networks {name}}}"}' | jq -c .data
call facts/feed '{"feed": "mgmt-leaf-1", "on": true}'
```

A host that is in two networks is cut off only once none of its cables is up.

### Driven by a parent

With `--driven` another program has the cables and the power, and tells flightpath all of them at once by `facts/set`. It
numbers what it sends from 1, and sends the last again, the same, to say that it is still there:

```
curl -sS -H "Authorization: Bearer $TOKEN" "$API/v0/facts/set" -d '{"number": 1, "state": {
  "links": [{"a": "host-1/eth0", "b": "leaf-1/swp1"}],
  "enclosures": {"host-1": {"powered": true}, "leaf-1": {"powered": true}}}}'
```

The state has every cable and enclosure of the files. A link says what was done to its cable: `out` if it is pulled, `to` for
where its plug is, `loss` and `delay`. Whether it is up is for flightpath to say. What one kind of network alone needs is under
the name of that, as `nvlink` with its `bmcs`. `facts-path`, `facts-link` and `facts-feed` are refused with `driven`.
`clock/line` gives it the time, as [the contract](../reference/contract.md#a-parent) says.
On `out-of-step` send the whole state with the number in `expected`. A parent that is silent for `--no-parent-after`, 10 s
if not said, is `no-parent` in `why`, and the networks go on with what they were last told.

## Learn how it ended

Flightpath can tell a URL of yours how it ended: by itself, with an error, by a crash or without a word. It can also tell a
Sentry of its errors, without their words. All is off unless a variable of the environment asks for it.

| Variable | Holds |
|---|---|
| `FLIGHTPATH_TELL` | The URL that is told, `http://` only for a loopback address |
| `FLIGHTPATH_TELL_TOKEN` | The bearer token for it, of 16 or more printable characters |
| `FLIGHTPATH_TELL_CA` | A PEM file to trust for that URL, in place of what the system trusts |
| `FLIGHTPATH_SENTRY_DSN` | The DSN of a Sentry |
| `FLIGHTPATH_SENTRY_ENVIRONMENT` | `program` (also if not given), `lab` or `test` |
| `FLIGHTPATH_PROFILES` | `yes`: Go's profiles at `/debug/pprof/` of the operator API, for its full token alone |

Flightpath takes them out of its environment, so no program that it starts gets them. With `FLIGHTPATH_TELL` or
`FLIGHTPATH_SENTRY_DSN` it starts a second process of itself, which sends once the first has ended. To try it, send SIGQUIT.
[libhootl's guide on watching](https://github.com/sineferro/libhootl/blob/main/docs/guides/watching.md) says what is sent, and
what never is.

## What it holds, and when that is in force

- **Every cable is a path of its own**, named as its link by its `a` end, and **every host and switch has a feed of its own**, by
  its name.
- **An act is answered** once Ethernet passes frames by it and ibsim has the links. The routes of InfiniBand follow. NMX-C reads
  the cables at each request, and its port opens and closes a moment after the power of its switch.
- **A network that fails** is down, and the others go on. The status has `network-failed` and `network-down` in `why`, and the
  network's `reason` as a word (`not-started`, `ended` or `panic`) with the text beside it in `error`. `POST /v0/networks/start`
  starts it again, and answers `not-ended` for as long as something of it still runs: ask again. If it fails again for the same
  reason, only `failures` counts it, and no event does. `accept` then says that you have seen it. If one fails before the first
  line, `serve` ends with 10.
- **A snapshot** has cables, power, partitions, faults and acts that wait, all of one instant. It does not have what OpenSM works
  out, the addresses that switches learned, or what is on its way. It fits the same files, in this run or another.
- **The next run with the same `--dir` goes on from the last one**: cables, power and partitions are as they were, and so is why
  that run was not valid. They are written there before an act is answered, so a kill loses no act that was. What is lost is told
  in `why`, until you `accept` it: `new-run`, as the faults that were made are gone and the switches learn their addresses anew,
  `dropped` if acts waited, as none of them is done, and `cut-short` after a kill. The events say more. `not-kept` holds while the
  directory cannot be written.
- **`--fresh` begins anew**, with all cables in, power everywhere and no partitions. It erases what flightpath and its programs
  wrote in the directories of these networks. A file of yours beside that stays, and so does what a link leads to. A start that is
  refused, with code 2 or 4, erases nothing. One that ends with 10, as a network did not come up, has erased what was there.
  `serve` ends with code 2 rather than go on from a file that is damaged, or from cables or power that were changed, or acts that
  waited, with other files than these.

## The contract

[What a driver can rely on](../reference/contract.md) is what stays true of this API, and `TestDriven` holds it to that page.
`standIns` in the status is what is assumed: `no-cable-speed` (a cable is as fast as the computer), `ways-at-once` (Ethernet finds
another way at once), `power-at-once` (a switch needs no time to boot), `dark-node-keeps-lids` (ibsim keeps the LIDs of a node
without power), `guids-of-names` (GUIDs are made from names, where none is given), `width-4x` (every InfiniBand cable has four
lanes, whatever the file says) and `primary-told` (the primary switch is the one that was named, for the whole run).
[Stand-ins](../stand-ins.md) has all of them.

## Who can reach it

The API is at a port of loopback, in plain text, that `--listen` or the system picks. At any other address it needs `--cert` and
`--key`, and is refused without. The file of the key has to be closed to others, as with `chmod 600`. `--listen unix:/path` has
it at a socket instead, which only your user can open. With `--client-ca` a client needs a certificate too, which one of those
in that file has signed. Every call needs the token, which is made in `run/token` at the first start, for your user alone to
read. The next runs have the same one. A new token, certificate, key or CA counts as soon as its file is replaced, without a
restart. If the new file is broken, the last good one stays in use and the log says so. Whoever has the token can have
flightpath write a new file wherever its user can, by `snapshot`, and read any file that its user can, by `restore`, which gives
nothing of it away but whether it is there and is a snapshot.

## In a container

The [image](container.md) has flightpath, ibsim and OpenSM. By itself flightpath needs this of it:

- **A volume for `--dir`, and one with the files.** The token, the hosts' sockets and the snapshots are in the first. A path in a
  call is one inside the container.
- **`--listen` at the container's address with `--cert` and `--key`**, or the network of your computer. Loopback inside a
  container is not that of your computer, and plain text is refused elsewhere.
- **The programs of the image by name**: `--ibsim /usr/bin/ibsim --umad2sim /usr/lib/umad2sim/libumad2sim.so --opensm
  /usr/sbin/opensm`.
- **Taps need rights** (`--cap-add NET_ADMIN --device /dev/net/tun`), and sockets and UDP need none.

This use of the image was not tried yet.
