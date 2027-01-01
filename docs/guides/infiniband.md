# InfiniBand

`flightpath infiniband` runs an InfiniBand fabric. It starts two programs, which you bring:

- [ibsim](https://github.com/linux-rdma/ibsim) simulates a fabric. It answers management datagrams, as the ports and switches of a
  fabric do.
- [OpenSM](https://github.com/linux-rdma/opensm) is a real subnet manager. It finds the fabric, gives each port its address (LID)
  and works out the routes.

Flightpath moves each link of ibsim when a cable or the power at its ends has changed. When flightpath ends, or is killed, the two
programs end too. This works on Linux only, because ibsim's library does. It was tried with ibsim 0.12 and OpenSM 3.3.24.

## Run it

This makes a fabric of eight hosts, and runs it:

```sh
flightpath make compute --hosts 8 --radix 4 > compute.yaml
flightpath infiniband compute.yaml --dir ib \
  --ibsim /usr/bin/ibsim --umad2sim /usr/lib/umad2sim/libumad2sim.so --opensm /usr/sbin/opensm > ready.json
```

Flightpath looks in `PATH` for a program that you give by name alone, for example `--opensm opensm`. If you give a script that
sets something up and then starts the program, it has to end with `exec`, for example `exec /usr/sbin/opensm "$@"`. Without `exec`
flightpath's signals reach the script and not OpenSM, and OpenSM may stay behind if flightpath is killed.

Flightpath prints a line of JSON once the fabric is up. If the host with OpenSM has no power, or its cable is out, it prints the
line once the links are set. The line has the address of the operator API and the file of its token. [Flightpath by
itself](alone.md) says how to pull cables, switch power and take snapshots with that API, and what `--dir` keeps.
[`flightpath serve`](alone.md) takes the same options and runs other networks beside this one.

Under `networks` the line has the environment that lets a diagnostic program see the fabric:

```
{"IBSIM_SOCKNAME":"flightpath-4711-K7QX2MRD","LD_PRELOAD":"/usr/lib/umad2sim/libumad2sim.so","SIM_HOST":"H-02a5596724f56100"}
```
```sh
env $(jq -r '.networks.compute.infiniband.environment | to_entries[] | "\(.key)=\(.value)"' ready.json) iblinkinfo -l
```

- **`SIM_HOST`** is where the program is in the fabric. At first it is the port of OpenSM. You can name any other adapter's port,
  for example `host-2/hca0`, or a switch, for example `compute-leaf-1`. If a name is longer than 31 characters, use the id from
  `compute/ibsim.net` in `--dir`.
- **How many programs**: ibsim has room for ten at once, or for 1000 [with flightpath's patches](#ibsim-with-patches). OpenSM and
  each [card of a guest](#cards-that-send-data) are among them.
- **If you kill a program**, it may keep its place until OpenSM starts again. If you kill it just when it connects, ibsim can end,
  and then the network fails.
- **In a container** of its own the program also needs flightpath's PID namespace, and not only its network. Else flightpath
  cannot see that it runs, and takes its place away when OpenSM starts or stops.
- **`sys-PID`** is a directory that ibsim's library makes where the program runs. The library removes it when the program ends
  normally. If the program is killed, the directory stays, and you can delete it.

## What the fabric is made of

- **The set of cables is fixed** for a run, and is that of the file. You can pull a cable or move a plug, and not add one.
- **Ports**: each adapter's port is an adapter of its own with one port. The names are those of the file: the first port
  of a host is `host-1/hca0`, and that of a switch `compute-leaf-1/p1`, because port 0 is the switch itself.
- **Speed**: `technology` in the file is that of the whole fabric: `EDR`, `HDR` or `NDR`. Each link has four lanes (4X).
- **OpenSM** runs at the port of `--manager`, for example `host-3/hca0`. Without it that is the first port that has a cable.

## When something changes or fails

- **A plug is in another port**: the link is down, and the log says so once. Flightpath does not follow the cable here.
- **A cable has a `loss` or `delay`**: this only acts on the data of [cards](#cards-that-send-data).
- **You lower a link's rate**, for example by `ibportstate LID PORT espeed 4` for HDR, or `width 1` for one lane. With
  [the patches](#ibsim-with-patches) one end is enough, both ends show it, and it stays when the cable is out and in again. ibsim
  refuses a rate that the other end is not set to. No snapshot has this rate, and it is gone when flightpath ends.
- **The manager has no power** (the host in `--manager`): flightpath kills OpenSM. The links and routes stay as they are.
  Links still change after that, but one that comes up stays in `Initialize`. When the power is back, a new OpenSM finds all of
  it. It gives the same LIDs, because they are kept in
  `--dir`.
- **Only the cable of the manager is out**: OpenSM keeps running. When the cable is in again, OpenSM finds out at its next sweep,
  within 10 s.
- **OpenSM ends by itself**: flightpath starts it again after 1 s. If it ends again, the pauses grow to 30 s. The log has the exit
  code or signal, the last error of OpenSM, and a line when it runs again. Meanwhile the fabric stays as it was, and no partition
  can change.
- **OpenSM runs but does not bring the fabric up**: after 20 s the log says so, and again after longer and longer times.
  Flightpath waits.
- **OpenSM cannot start, or ends before the fabric is up**: flightpath ends with exit code 10 and the reason.
- **ibsim ends or refuses a command**: the network has failed, because the fabric is gone. Before the first line flightpath then
  ends with exit code 10. Later it goes on, and [the operator API](alone.md#what-it-holds-and-when-that-is-in-force) says why and
  starts the network again.

The network has a directory of its own in `--dir`, here `ib/compute`. `ibsim.log` and `opensm.log` in it have what the two
programs said, at most 16 MiB each. `ibsim.log.1` and `opensm.log.1` are from the run before. OpenSM also writes some of it to
the log of the system.

## Routes

`--routing-engine` and `--qos` are OpenSM's options of the same names, for example `--routing-engine dfsssp --qos`. The default is
minhop without QoS. If an engine cannot route a fabric, OpenSM tries the next one, and minhop is the last.

With `--routes` flightpath writes files about the routes into `routes` in the directory of the network, here `ib/compute/routes`.
[An example](alone.md#infiniband-and-its-routes) shows them before and after a cable is cut. [`parliament
routes`](https://github.com/sineferro/parliament/blob/main/docs/guides/routes-report.md) makes a report from them. It says which
cables carry the most in the patterns of MPI, and whether the routes can deadlock.

- **The files** have the forms that the tools of a real fabric write: `ibnetdiscover.txt` and `opensm-lfts.dump`, and
  `opensm-sl2vl.dump` if OpenSM has set SL2VL tables, for example with `--qos`. Flightpath makes the first from OpenSM's list of
  links and ibsim's rates. `opensm.txt` names the engine that you asked for and the one that ran.
- **`saquery.txt`** has the service levels if there are SL2VL tables and `--saquery` names that program. It asks for the paths of
  one adapter after the other. That took 0.1 s for 72 adapters, and 14 s and 1 GB of memory for 1296. It needs ibsim
  [with the patches](#ibsim-with-patches).
- **When**: flightpath writes the files after each sweep in which OpenSM has set routes, about 0.1 s after a cable is out.
  `routes` is a link to a directory `routes.N`, so you always see a complete set or none. The set before stays until the next one.
  While OpenSM does not run, the files stay as they were.

## Cards that send data

A virtual machine can have a card on the fabric. The card sends whole InfiniBand packets by UDP, and flightpath is the switch at
the other end of its cable. So verbs, UCX and MPI work between virtual machines, and the packets go by the tables that OpenSM has
set. [cuckoo](https://github.com/sineferro/cuckoo) has two such cards:

- **The package `cuckoo-pib`** is [a driver for the guest](https://github.com/sineferro/cuckoo/blob/main/docs/guides/guest.md),
  which needs no device from QEMU.
- **`cuckoo serve`** is [a PCI card for QEMU](https://github.com/sineferro/cuckoo/blob/main/docs/guides/attach.md), for the driver
  that Linux has.

Each `--data-port` says at which adapter's port a card is, and `--data-listen` at which address flightpath listens for all of
them:

```
  --data-port host-3/hca0 --data-port host-4/hca0=02:a5:00:00:00:00:71:01 --data-listen 192.0.2.1:8432
```

This needs ibsim [with the patches](#ibsim-with-patches), and IPv4. A port is named as for `--manager`. At the start flightpath
refuses one that has no cable, one that is there twice, and one of the two options without the other.

### The GUID of a card

**Flightpath knows a card by the GUID of its port**, so both sides have to have the same. There are two ways:

- **Let flightpath make it**, of the names of host and port, and give it to the card. The network in the line that flightpath
  prints has it, for example `"infiniband":{"guids":{"host-3/hca0":"02:..."}}`. It is the same in every run.
- **Say it behind the port**, as for `host-4` above, if the card has one already. Then it is the port's GUID everywhere: in
  OpenSM, in UFM's API and in that line. Write it with colons, or as `0x` and 16 digits, in lower case.

`cuckoo serve` takes this GUID as `--guid`, or as `unit.guid` in its card file, and `cuckoo-pib` as `guid` of a card in its file.
Only the option `guid=` of the kernel module of `cuckoo-pib`, written by hand, is the adapter's. That is the one before it, as 16
digits without colons: `02a5000000007100` for the port above.

**The adapter has the GUID before that of its port**, because ibsim numbers them so. So flightpath refuses two ports whose GUIDs
follow each other, as `...:71:11` and `...:71:12`: leave out every second number. It also refuses a GUID that another port,
adapter or switch has, and one that is 0 or has an odd first byte, which stands for a group and not for one port. If a card has a
GUID that no port for data has, flightpath refuses the card and logs that once.

If a port has another GUID in the next run with the same `--dir`, it is a new port to all that goes by the GUID:

- **Partitions** keep the old GUID, and so does a snapshot. The port is in none of its partitions until you add its new GUID.
  Remove the old one yourself. If another port has it now, that port is the member.
- **OpenSM** gives the port another LID.
- **The card** joins once it sends with its new GUID. If you give the GUID of a card to another port, the card is at that port,
  and flightpath finds it where it was.

### What to know

- **The highest speed is NDR**, because ibsim has none above. So a card for 800 Gb/s shows 400.
- **The card at the port of `--manager`** can ask others, but `ibping` to it gets no answer, because OpenSM gets what comes there.
  If that matters, give OpenSM an adapter's port that is no guest's card.
- **Flightpath trusts what a guest sends.** The programs in a guest can set ports, like anybody who has a card on a fabric without
  keys.

### How a packet goes

- **Management**: ibsim answers all management datagrams, so ibsim's port is what OpenSM sees. Flightpath sets the card to the
  same LID, state, MTU, lanes and P_Keys. It uses a manager's ordinary datagrams for that and reads the values back, twice a
  second and at each change. If the card does not answer, flightpath sends the datagram again after 0.05 s. The log names a card
  that does not take the values.
- **Data** goes from switch to switch by the forwarding tables, and to a group by the multicast tables. So a wrong table sends a
  packet the wrong way. In a loop a packet ends after 256 switches.
- **Drops**: a packet is lost at a port that is not active, at a cable that is out or in a wrong port, and at a switch's port with
  another P_Key if OpenSM has set that check. The `loss` and `delay` of a cable act on each packet of data at each
  cable. Management is neither lost nor late by them, and so neither are path queries, joins of groups or the handshake of
  librdmacm.
- **Counters** of all ports on the way count packets, data, discards and errors, about 0.1 s later. `perfquery` shows them.
- **IPoIB and librdmacm** work, and so does any program that asks OpenSM for a path. They work during a sweep and during a change
  of partitions. A partition with IPoIB may have a child interface in its guests. While OpenSM [starts again](#partitions), an
  answer may be late or a path refused.

### When a card or flightpath goes away

- **You start flightpath again** with the same `--dir`: it finds its cards where they were. If it ends normally, it tells the
  cards, and their links are down until it is back.
- **A guest is killed or hangs**: its port stays active, with its LID and routes. The port goes down only when the
  host has no power. After about 6 s without a sign of the card the log names it, and again when it is back.
- **A guest starts again**: it has its port at once, from another address too.
- **A NAT changes the address** of a card that only receives: flightpath reaches the card again once its driver asks. `cuckoo-pib`
  asks after 3 s without a word from flightpath.
- **Two guests have one GUID**: the one that came last has the port. The log names the GUID once, with both addresses. Flightpath
  drops what the other sends, until the first has been silent for about 6 s.
- **A card speaks another version of the format**: flightpath drops its datagrams, and the log has one line for each address.

### Speed and loss

**A measurement on it says nothing about a real fabric.** One process passes every packet, at about 1 GB/s at best. There are
no virtual lanes and no congestion control, and without [a limit](#limit-the-cables) no rate and no credits, so a cable of HDR
is as fast as one of NDR. Flightpath does not check the MTU on the way.

If a receiver is too slow, packets are lost, because nothing waits. Reliable connections send them again. The log says up to twice
a second what was lost:

| Word in the log | Where it was lost |
|---|---|
| `unread` | The system had no room in flightpath's socket |
| `noroom` | Flightpath's own queue was full. Lost data is then also a discard of the last port on its way |
| `unsent` | The system refused to send it |

Flightpath cannot know what the system of a guest or the network drops, and in a flood that is a lot. It counts a packet for a
port without a card as received there. Management goes before data once flightpath has read it, but in the socket both can be
lost.

For more speed set `net.core.rmem_max` and `net.core.wmem_max` to 32 MiB, and use an MTU of 9000 in the network between.

libhootl's [iblink](https://github.com/sineferro/libhootl/blob/main/net/iblink/doc.go) has the format of the
datagrams, for a program that is another kind of card. Such a card says that it is there by its GUID, answers a manager's
datagrams for its port, and sends its packets.
[datagrams.txt](https://github.com/sineferro/libhootl/blob/main/net/iblink/testdata/datagrams.txt) has examples, for a
test on the card's side.

### Limit the cables

With a limit you can compare two runs of one job: how much longer does it take without this cable? `--cable-limit` is for all
cables, and again for single ones, by either end:

```
  --cable-limit 30MB/s --cable-limit leaf-1/p3=10MB/s
```

It is in whole `MB/s` or `GB/s`, of 10^6 or 10^9 bytes, from 1MB/s to 100GB/s, for **each direction** by itself. The bytes are
those of the cards' packets with InfiniBand's headers. Management has no limit and is not counted. A limit needs [cards that
send data](#cards-that-send-data). It is refused with `--qos`, as a cable with a limit has one lane, and for Ethernet and
NVLink.

- **Packets wait** at each cable for their turn, and for room at its other end, where there are 128 KiB. So a full cable holds
  up those before it, back to the card.
- **A card that can be told waits too**, and nothing is lost. [credits.md](../reference/credits.md) is how it is told.
- **A card that cannot be told loses packets**, at random, where its own cable is full. Flightpath names it in the log and in
  `cannotWait`. What a job then does depends on how it sends again, so its times are no ratio of the network, and the period is
  `not-kept`.
- **A cable with a delay** carries at most 128 KiB in each delay, whatever its limit is, as the room at the other end is taken
  while packets are on their way. With 10 ms that is 13 MB/s. A real long cable needs larger buffers for the same reason.
- **Packets can wait in a circle**, each for room that the next one has, if the routes have a loop, as `minhop` may on a ring
  or a torus. Flightpath looks twice a second, gives up the packets at one port of the circle and logs `packets waited in a
  circle`. Take `--routing-engine updn`, which has none. [`flightpath report`](fabric-report.md) finds such loops beforehand.

#### Find a limit that holds

The limit has to be below what the computer can carry, and that depends on what else it does. Start the guests, have them as
busy as they will be, and run `flightpath measure-limit`. It takes three runs of a second for each limit, from the lowest up, and
ends at the first that does not hold: after about a second, or half a minute if all hold. It prints the highest limit that held
three times, such as `30MB/s`. If it prints none and ends with code 1, the computer is too busy now.

#### Compare two runs

1. Start flightpath with the limit, and the guests.
2. When the job begins, end the period before it, and do not look at the answer:

   ```
   curl -H "Authorization: Bearer $(cat run/token)" -d '{"network": "compute"}' http://127.0.0.1:8440/v0/networks/period
   ```
3. When the job ends, do the same again. This answer is of the job.
4. Pull the cable, with `/v0/facts/path`, wait for the routes, and do 2 and 3 again.
5. If **both** verdicts are `kept`, compare the times of the job, or the `bytes` of a cable over the same time. The ratio is the
   result, and no rate is.

| `verdict` | What it means |
|---|---|
| `kept` | The cables were as fast as their limits, as far as flightpath can see |
| `not-kept` | They were not: do not use this run. `because` says why |
| `cannot-tell` | No card sent anything, the period is under a second, or the computer does not say how busy it is, as on a system other than Linux |

`because` is one or more of these:

- **Packets were lost**: by flightpath itself, at the full cable of a card, or as they waited in a circle. One is enough, as
  nobody knows how long a program waits before it sends again.
- **Flightpath was too slow**: it sent packets late, left a full cable without anything to carry, or had no time to spare.
- **Programs on this computer waited long for a processor.** A guest may have been one, and too slow to send. Then the job was
  held up by the computer and not by a cable.

For the last two flightpath looks at windows of about a second. `spoiled` is the part of the period in the windows that were not
in order. The period is `not-kept` if that is more than 0.01: a job stands still at worst while flightpath is too slow, so a
hundredth of the time makes it about 1 % longer. One bad window is too much for a job of a minute, and not for one of three
minutes. Try again with a lower limit or with less beside it.

**The log warns while it happens**, so that you need not wait for the end: `this computer does not keep up with the limits of the
cables`, with the reason. It says so at the first bad window in which packets were sent, and again only in a new period or after
a minute in order. A long period may still be `kept` after that, if the bad part stays below a hundredth.

`cables` has each direction that carried something: `bytes`, `packets`, `share` of the limit, `waited`, the part of the time in
which packets had to wait for room at the other end, and `lost`. A cable with a `share` near 1 is what holds up the job. One with
a high `waited` is held up by a cable behind it.

**What it cannot see**: a guest or a computer elsewhere that is too slow, and a guest whose own program is. Then no cable has
a share near 1, though the verdict may be `kept`.

#### How good the verdict is

These numbers are from **one computer**, with 32 processors, on which other programs ran the whole time, at a load average of 4
to 6. They say how the verdict errs and not what your computer can carry. Four cards of a test sent to each other over two leaves
and two spines, at limits from 30MB/s to 300MB/s, for about a second each, all at once or two or three of them to one. All could
be told to wait. In the second and third row there were programs without end on the 4 processors of the cards. A run is spoiled if
the shares are off what the limits give by more than 3 % in all, or 5 % for one flow.

| Beside the cards | Runs | Spoiled, and `kept` | Good, and `kept` |
|---|---|---|---|
| Nothing of the test | 60 | none was | 60 of 60 |
| 4 programs | 36 | 0 of 22 | 7 of 14 |
| 8 programs | 72 | 0 of 59 | 0 of 13 |

So the verdict errs to one side: it refuses good runs where programs fight for one processor, and all where many do. Then
`measure-limit` finds no limit either. From inside, such a run cannot be told from one in which a guest was slow: in 72 of the 81
only the look at the whole computer told. A card whose cable is never idle is no sign that all is well, as one of its programs may
be slow while another fills the cable. **A long period is refused more often than a short one**, as it has more seconds in which
something may be busy. Have the computer do nothing else.

## ibsim with patches

Flightpath runs with the ibsim of a distribution, but [cards of guests](#cards-that-send-data) do not work with it: the log says
so, and with more than eight cards flightpath ends at the start. The [patches](../../third-party/ibsim) change this, and more:

- There is room for 998 cards beside OpenSM and one more program.
- Both ends of a link count when it goes down (`LinkDownedCounter`).
- A link has the best rate that both of its ends are set to.
- ibsim tells its tables, which cards need.
- A long answer of OpenSM arrives, for example the lists of `saquery` and `ibqueryerrors`. Without the patches they show
  one record.
- When OpenSM starts again, guests join their multicast groups again, for example those of IPoIB.
- ibsim does not wait for a program that hangs.
- A program that is asked something that it does not know goes on. Without the patches an `ibping` to the port of OpenSM
  ends OpenSM, and flightpath then starts it again.

This builds ibsim with the patches:

```sh
make ibsim     # into local/ibsim: ibsim, libumad2sim.so and their licence
```

It fetches ibsim's source at one commit, by its hash. It needs `git`, `make`, a C compiler, and the headers of libibmad and
libibumad (on Debian `libibmad-dev libibumad-dev`). ibsim gives a choice between the GPL and the OpenIB.org BSD license.
Flightpath uses it and gives its patches under the [OpenIB.org BSD license](../../third-party/ibsim/LICENSE).

## Partitions

[UFM's API](#ufms-api) makes and changes the partitions, if you turn it on.

- **A partition** has a P_Key from `0x1` to `0x7ffe`, a name, and adapters' ports as full or limited members, by GUID. A port may
  be in 63 partitions. When the last member leaves, the partition is gone.
- **The default partition**, `0x7fff`, has every port as a full member. You cannot change it.
- **Where they are kept**: in `partitions.json` in the directory of the network. The next run with the same `--dir` has them
  again, and so has [a snapshot](alone.md#a-snapshot-and-a-subnet-manager-that-crashes).
- **When a change is in force**: a change is done once the file has it. Then flightpath writes `partitions.conf` and tells OpenSM
  to look. OpenSM writes the P_Keys into the tables of the ports, mostly in a moment. `smpquery pkeys` shows them. It takes up to
  10 s if OpenSM started while its own cable was out, or if it is just going to sleep.
- **While the manager has no power**, the ports keep their P_Keys. A change is in force once the power is back.
- **If the disk is full**, flightpath cannot write the file. It says so and tries again, and the ports keep their P_Keys until
  then.
- **QoS**: flightpath keeps the QoS of a partition, and a snapshot has it. It changes nothing, because OpenSM is not told.
- **IPoIB that you turn off**: if the partition stays, its multicast group may stay in OpenSM until OpenSM starts again. This is
  what OpenSM's source says, and nobody has tried it.

### The place of a P_Key in a port's table

A card knows the P_Key of a connection by its place in the table. A P_Key keeps its place while others come and go, with two
exceptions:

1. Another P_Key may become the first.
2. OpenSM never gives a used place to the default P_Key, so in time a port would lose the default one. To prevent this, flightpath
   counts. When a port may have used up the 32 places of a guest's card, after about 32 changes at that port, flightpath starts
   OpenSM twice. The first run uses `keep_pkey_indexes FALSE`, which gives the P_Keys of all ports new places without gaps. The
   second runs as before.

The log says when this happens. It takes about as long as two sweeps, and the ports register again. A connection may end if its
P_Key gets another place. A port may have 63 partitions, but a guest's card sees only the P_Keys in the first 32 places.

## UFM's API

UFM is NVIDIA's manager for InfiniBand fabrics. With `--ufm-listen` flightpath serves the part of its REST API that NVIDIA's
[infra-controller](https://github.com/dsx-ai-factory/infra-controller) uses for partitions:

```
  --ufm-listen 0.0.0.0:8443 --ufm-token-file ufm-token --ufm-cert ufm.crt --ufm-key ufm.key
```

The network in the line that flightpath prints then also has `"ufm":"0.0.0.0:8443"` under `infiniband`.

- **When it listens**: only while the host of `--manager` has power. Without power the port is closed and connections break.
  Choose a port outside of the range that the system gives to any program, for the same reason as with
  [NMX-C](nvlink.md#what-it-serves).
- **TLS**: without a certificate it is plain text, and flightpath then accepts only a loopback address. A renewed certificate or
  key is used from the next connection on, as [at NMX-C](nvlink.md#with-tls).
- **The files of the token and of the key** are for their owner alone: `chmod 600 ufm-token ufm.key`. Flightpath refuses them with
  exit code 4 if others can read or write them, unless you give `--insecure-files`.
- **Login**: each request has the header `Authorization: Basic TOKEN`, with exactly what is in the file. For clients that log in
  with a user and a password, put the Base64 of `user:password` into the file. There are no other users. A login by a client's
  certificate does not work, because infra-controller uses other paths for it. If infra-controller has a token, it accepts any
  certificate of the server.
- **The calls** are all under `/ufmRestV3/`. [ufm-api.json](../reference/ufm-api.json) is an OpenAPI document of them, with what
  each takes, gives and refuses. They tell the version, OpenSM's keys and the adapters' ports. They list, make, change and delete
  partitions.
- **Answers**: a change is answered once the file has it. The ports' tables follow. If the power goes during a call,
  the call gets no answer.
- **Refusals**: 404 for any other path or method, 400 for a value that a call does not know, and 503 for every change while OpenSM
  has power but does not run.
- **infra-controller gives a partition up** if flightpath refuses its QoS, even with a 503. Delete the partition there and make it
  again.
- **infra-controller calls this fabric insecure**, and it is right: every port is a full member of the default partition, and
  OpenSM has its default keys.

## Limits

- Partitions check the data of [cards](#cards-that-send-data), and nothing else. Otherwise a partition is only in the ports'
  tables.
- Of UFM's API there is only what [the document](../reference/ufm-api.json) has. Nothing was compared with a real UFM.
- ibsim holds 2048 nodes, of which 256 may be switches, and 13312 ports, with port 0 of each switch. Flightpath refuses a larger
  fabric at the start.
