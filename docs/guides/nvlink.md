# NVLink

An NVLink domain is a group of GPUs, mostly of one rack, that NVLink switches join. A program can divide the domain into
partitions, and only the GPUs of one partition reach each other. NMX-C is the gRPC interface for that. `flightpath nvlink` serves
a part of NMX-C for one domain.

## Run it

A file says how the domain is cabled. This is `rack.yaml`, with four trays of two GPUs, where each GPU has a link to each of two
switches:

```yaml
apiVersion: flightpath/v0
kind: Network
technology: NVLink
lanes: 2
adapters: # GPU 0 and GPU 1 of a tray, each with a port to either switch
  - {rail: 1, plane: 1}
  - {rail: 1, plane: 2}
  - {rail: 2, plane: 1}
  - {rail: 2, plane: 2}
hosts:
  "tray-{1..4}": {}
switches:
  "rack-switch-1": {level: 1, plane: 1, ports: 8, hosts: 8}
  "rack-switch-2": {level: 1, plane: 2, ports: 8, hosts: 8}
cables:
  - {a: "tray-{1..4}/gpu0-nvlink0", b: "rack-switch-1/p{1..4}"}
  - {a: "tray-{1..4}/gpu0-nvlink1", b: "rack-switch-2/p{1..4}"}
  - {a: "tray-{1..4}/gpu1-nvlink0", b: "rack-switch-1/p{5..8}"}
  - {a: "tray-{1..4}/gpu1-nvlink1", b: "rack-switch-2/p{5..8}"}
```
```sh
flightpath nvlink rack.yaml --dir nvl --bmcs bmcs.json --nmxc-listen 127.0.0.1:9370
```

Once the domain is up, it prints a line of JSON: the address of the operator API, the file of its token, and the address of NMX-C
under `networks`. It runs until SIGINT, SIGTERM or SIGHUP. [Flightpath by itself](alone.md) says what the line has, how to pull
cables, switch power and take snapshots with the API, and what `--dir` keeps. [cli.md](../reference/cli.md) has all options, and
[exit-codes.md](../reference/exit-codes.md) has the exit codes.

- **Names** are [those of the file](../reference/network-file.md#names). `tray-1/gpu0-nvlink0` is the first port of the GPU with
  rail 1, and `rack-switch-1/p1` the first of a switch.
- **`--primary`** is the primary switch, which has the NMX controller. Without it that is the first switch that has a cable.
- **`flightpath serve`** takes the same options, and runs an Ethernet and an InfiniBand of the same trays beside the domain.

### The file of the BMCs

The ids of GPUs are read from the BMCs of their trays by Redfish. `--bmcs` names a JSON file of flightpath's own format: a list of
enclosures, each with its `name` and its `bmcs`. A BMC has `redfish`, which is its `host:port`, and `user` and `password`. Other
keys are passed over, so the file `inventory` that parliament writes in its run directory can be given as it is:

```json
[
  {"name": "tray-1", "bmcs": [{"redfish": "192.0.2.11:443", "user": "admin", "password": "example-password-1"}]},
  {"name": "tray-2", "bmcs": [{"redfish": "192.0.2.12:443", "user": "admin", "password": "example-password-1"}]}
]
```

The file has logins, so `chmod 600 bmcs.json`: flightpath refuses it with exit code 4 if others can read or write it, unless
you give `--insecure-files`.

The names are those of the hosts in the network's file. Flightpath passes over other keys, and other enclosures. It reads the file
again before each read of a BMC, so you can replace it while flightpath runs. If the file is broken, the log says so, and
flightpath reads it again a moment later. It does the same if others can read the new one. The BMCs may be simulated, as those of
[tyto](https://github.com/sineferro/tyto) are.

**Without `--bmcs` a domain is of little use.** NMX-C then lists every GPU with the id 0 and an unknown health, whatever its
cables are, and no partition can have one. What works is the domain itself, the power of its primary switch, and the fault
`api-down`.

## What it serves

- The UUID of the domain
- The health of its GPUs and compute nodes
- Its partitions. A client can make, change and delete them, with the fabric ids of GPUs

[nmxc.md](../reference/nmxc.md) lists the calls and what each answer contains. Subscriptions, the topology and the lists of
connections are among the calls that are not implemented.

If flightpath refuses a request, the header of the answer has a return code. Flightpath refuses a member that it does not act on
as not supported. Examples are a partition's name in place of its id, or a GPU's location in place of its fabric id.
[nmxc.md](../reference/nmxc.md) names the two members that it ignores.

NMX-C listens only while the primary switch has power. Without power the port is closed and connections break.

**Choose a port of your own where power is switched**, or where many programs run. By default, `127.0.0.1:0`, the system picks
one, and it stays the same for the run. But another program may get it while nothing listens: before the network has started, and
while the switch is dark. The network then fails with `address already in use`. The system gives any program a port out of a
range, on Linux 32768 to 60999 if nobody changed it (`net.ipv4.ip_local_port_range`), so take one outside of it, for example
`--nmxc-listen 127.0.0.1:9370`.

## Where its data comes from

Flightpath itself owns the partitions and the UUID of the domain. They are in `partitions.json`, in the directory of the network
in `--dir`. The file has a format number, and flightpath refuses another format. All the rest is read:

- **Links and power** are what the operator API made of them. Flightpath works out the health at each request.
- **A plug in another port** is a link that is down, and the log says so once. Flightpath ignores the `loss` and `delay` of a
  cable here.
- **Which port is whose** follows from the port's name. For example, `tray-3/gpu0-nvlink1` belongs to GPU 0 of `tray-3`.
- **A GPU's fabric id** is `Oem.Nvidia.MNNVLinkTopology.IBGUID` of its Processor in Redfish, which has the Id `GPU_0` for GPU 0.
  Flightpath reads the BMCs in the background: at its start, and each time that the power of an enclosure comes back. So after
  you swap a GPU, turn the power of its enclosure off and on in flightpath. Inside parliament that is not needed: there
  flightpath also reads a BMC again when a part of the enclosure was swapped, got other numbers or was restored. If a read fails
  or has no id, flightpath tries again, first after 1 s and then after longer pauses, of 10 s at most. It keeps the ids that it
  has.

A request never waits for a BMC. Until flightpath knows the id of a GPU, the list has that GPU with the id 0 and an unknown
health. The health of its compute node is then unknown too. You cannot put such a GPU into a partition yet, so ask again later.

## With TLS

Without a certificate NMX-C is plain text, and flightpath then accepts only a loopback address. For any other address give it a
certificate:

- **`--nmxc-cert` and `--nmxc-key`** are the certificate of NMX-C and its key.
- **`--nmxc-client-ca`** makes clients show a certificate too. NMX-C has no other login: without it whoever reaches the port can
  change the partitions. Flightpath takes every certificate that a CA in this file has signed. It does not look at the name in it.

All three are PEM files. Flightpath reads them once, at the start. If one is missing, broken or expired, flightpath ends with an
error that names it.

These commands make a CA, a certificate for NMX-C and one for a client, with OpenSSL 3. Put the name or address that your clients
use into `subjectAltName`:

```sh
new() { openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -noenc -days 30 "$@"; }
leaf() { new -CA ca.crt -CAkey ca.key -addext basicConstraints=critical,CA:FALSE "$@"; }
new -subj /CN=example-ca -keyout ca.key -out ca.crt
leaf -subj /CN=nmxc -addext subjectAltName=DNS:nmxc.example,IP:127.0.0.1 -addext extendedKeyUsage=serverAuth \
  -keyout nmxc.key -out nmxc.crt
leaf -subj /CN=client -addext extendedKeyUsage=clientAuth -keyout client.key -out client.crt
chmod 600 ca.key nmxc.key client.key # flightpath refuses a key that others can read
```

Add these options to `flightpath nvlink`:

```
  --nmxc-listen 0.0.0.0:9370 --nmxc-cert nmxc.crt --nmxc-key nmxc.key --nmxc-client-ca ca.crt
```

Then call it from the same directory with [grpcurl](https://github.com/fullstorydev/grpcurl). `flightpath/` is a clone of this
repository:

```sh
grpcurl -cacert ca.crt -cert client.crt -key client.key -import-path flightpath/internal/nmxc/pb -proto nmx_c.proto \
  127.0.0.1:9370 nmx_c.NMX_Controller/GetGpuInfoList
```

A renewed certificate, key or CA is used from the next connection on, without a restart: replace the files, each in one step.
Where the new ones cannot be used, as a key that others can read, the last good ones stay and the log says so. A connection that
is open keeps the certificate that it began with.

### infra-controller as the client

NVIDIA's [infra-controller](https://github.com/dsx-ai-factory/infra-controller) calls `https://` at the address of the switch. The
port is 9370 or its `nmx_c_endpoint_port`. It uses plain text only if it has `allow_insecure` and no certificate of its own.

| Option of infra-controller | Here |
|---|---|
| `nmx_c_tls_ca_cert_path` | `ca.crt` |
| `nmx_c_tls_client_cert_path`, `nmx_c_tls_client_key_path` | `client.crt`, `client.key`. You need them if you use `--nmxc-client-ca` |
| `nmx_c_tls_authority` | A `subjectAltName` in the certificate of NMX-C. Without this option it is the address that infra-controller calls |

The certificate of NMX-C may not be a CA itself. infra-controller looks for a certificate that expires soon, and asks the Rack
Management Service to replace it. Flightpath does not have that service.

## Partitions and snapshots

A change is done once `partitions.json` has it, and then the client has its answer. If the disk does not take it, flightpath
refuses the change with `NMX_ST_NMX_CONTROLLER_DB_ERROR`, and nothing changes. If the client goes away, the switch loses power or
flightpath ends during a change, the change may be done or not.

- **The next run with the same `--dir`** has the same partitions and the same UUID.
- **A file that is broken**, has another format, or has more multicast groups than `--multicast-groups` allows ends flightpath at
  the start with an error. So does the file of another domain. The error names both.
- **[A snapshot](alone.md#a-snapshot-and-a-subnet-manager-that-crashes)** of the operator API has the partitions and the UUID. If
  you take it after the answer to a change, it has the change. A change waits while a snapshot or a restore is under way.

A client sees this of a restore:

- NMX-C does not tell the client, because flightpath does not serve subscriptions. The lists have the partitions of the snapshot
  once the restore is answered.
- A connection stays open, unless the primary switch has no power in the snapshot.
- After the restore, flightpath may give an id again that it gave after the snapshot, to another partition.
