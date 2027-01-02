# Flightpath

<img src="docs/flightpath.svg" alt="" width="150" align="right">

[![ci][ci badge]][ci] [![integration][integration badge]][integration]
[![Belfry Nightly][nightly badge]][nightly] [![release][release badge]][releases]

[ci badge]: https://github.com/sineferro/flightpath/actions/workflows/ci.yml/badge.svg?branch=main
[ci]: https://github.com/sineferro/flightpath/actions/workflows/ci.yml?query=branch%3Amain
[integration badge]: https://github.com/sineferro/flightpath/actions/workflows/integration.yml/badge.svg?branch=main
[integration]: https://github.com/sineferro/flightpath/actions/workflows/integration.yml?query=branch%3Amain
[nightly badge]: https://github.com/sineferro/belfry/actions/workflows/nightly.yml/badge.svg?branch=main
[nightly]: https://github.com/sineferro/belfry/actions/workflows/nightly.yml?query=branch%3Amain
[release badge]: https://img.shields.io/github/v/release/sineferro/flightpath
[releases]: https://github.com/sineferro/flightpath/releases

Flightpath runs the networks between simulated machines: Ethernet, InfiniBand and NVLink. You say which port is cabled to which.
Flightpath then carries what goes over the cables, and answers the tools that manage such networks. You can pull a cable, switch a
machine off, or have a part of a network fail, and see what your software does.

Use it to test software that manages or uses such networks, without the hardware, and to check a cable plan before anything is
bought. It is before v1, and its API, files and packages may change. It does not simulate speed or congestion: a cable is as fast
as your computer.

| Network | What flightpath runs | Guide |
|---|---|---|
| Ethernet | All switches, in one process or [a process for each pod](docs/guides/split.md). Virtual machines and programs plug in, and switches can be [your own images in QEMU](docs/guides/devices.md) | [ethernet.md](docs/guides/ethernet.md) |
| InfiniBand | A simulated fabric (ibsim) with a real subnet manager (OpenSM), and a part of the REST API of UFM, NVIDIA's fabric manager | [infiniband.md](docs/guides/infiniband.md) |
| NVLink | A part of NMX-C, the gRPC interface through which programs partition the GPUs of a rack | [nvlink.md](docs/guides/nvlink.md) |

Nothing here has been compared with real hardware or its software. [Stand-ins](docs/stand-ins.md) lists what flightpath assumes.

## Get it

To build it you need Go 1.27, git, and Linux, macOS or a BSD. InfiniBand needs Linux.

```sh
git clone --depth 1 https://github.com/sineferro/flightpath && cd flightpath && go build -o bin/ . && PATH=$PWD/bin:$PATH
```

InfiniBand also needs ibsim and OpenSM. [Its guide](docs/guides/infiniband.md#ibsim-with-patches) says how to get them.

If [the list of releases](https://github.com/sineferro/flightpath/releases) has one, you need not build: each has the program for
Linux, macOS and FreeBSD, and [an image](docs/guides/container.md) with all that InfiniBand and devices need.

## Run it

This checks a cable plan in which two cables are swapped, and names the two:

```sh
flightpath report examples/networks/swapped.yaml
```

This makes an Ethernet of eight hosts and runs it. Then it pulls a cable, and asks what changed:

```sh
flightpath make mgmt --hosts 8 --technology "Ethernet 25" > mgmt.yaml
flightpath ethernet mgmt.yaml --dir try --listen 127.0.0.1:8440 > ready.json &
until [ -s ready.json ]; do kill -0 $! || break; sleep 1; done
api() { curl -s -H "Authorization: Bearer $(cat try/token)" "http://127.0.0.1:8440/v0/$1" ${2:+-d "$2"}; }
# The API pulls paths. Here each cable is one path, named by its a end.
api facts/path '{"path": "host-2/eth0", "out": true}'
api 'changes?after=0'
kill $!
```

The last answer has the cable that is out, and the link that is down because of it (here without `run` and the times):

```
{"changes":[{"seq":1,"kind":"fact","key":"path/host-2/eth0","value":"out"},
            {"seq":2,"kind":"fact","key":"link/host-2/eth0","value":"down"}],"seq":2,"whole":true}
```

`flightpath ethernet`, `flightpath infiniband` and `flightpath nvlink` each run one network from its file, and `flightpath serve`
runs several at once. [Flightpath by itself](docs/guides/alone.md) goes on from here. It sends frames, crashes a subnet manager
and restores a snapshot.

## Where this fits

- **By itself** it runs from the file of a network, and needs no other project of this family. InfiniBand needs ibsim and OpenSM.
- **Above it** is [parliament](https://github.com/sineferro/parliament). It runs many simulated machines as one site, and has
  flightpath's networks inside, over the cables and the power that it holds. To try networks and machines together, begin there.
- **It works with** [cuckoo](https://github.com/sineferro/cuckoo), a simulated network card for a virtual machine: flightpath is
  the switch at the other end of its cable. [tyto](https://github.com/sineferro/tyto) simulates the machines, each from the data
  in a [roost](https://github.com/sineferro/roost). [belfry](https://github.com/sineferro/belfry) has labs that use all of them.

## Use it for more

- [Make a network](docs/guides/cabling.md) from a few numbers, with every cable: `flightpath make`.
- [See what a network is worth](docs/guides/fabric-report.md), and how far it is from its plan: `flightpath report`.
- [Run the networks inside a Go program](docs/guides/embed.md). Try `go run ./examples/embed`.
- [Run it in a container](docs/guides/container.md).

## Read

- Concepts: [what the words mean](docs/concepts.md), [how flightpath is put together](docs/architecture.md), [design
  decisions](docs/design-decisions.md), [how it works, and why this way](docs/implementation-notes.md),
  [security](docs/security.md), [bounds](docs/bounds.md), [stand-ins](docs/stand-ins.md).
- The mathematics: [every figure, its source and its test](docs/math/figures.md), [trees and any fabric](docs/math/topology.md),
  [rails](docs/math/rails.md), [dragonflies](docs/math/dragonfly.md), [routes and deadlocks](docs/math/routes.md),
  [predictions that a measurement can refute](docs/math/predictions.md), [sources](docs/math/sources.md).
- References: [commands](docs/reference/cli.md), [the file of a network](docs/reference/network-file.md),
  [exit codes](docs/reference/exit-codes.md), [NMX-C](docs/reference/nmxc.md),
  [what a driver of the API can rely on](docs/reference/contract.md),
  [how a card keeps to a limit](docs/reference/credits.md), [glossary](docs/reference/glossary.md).
- Contributing: [CONTRIBUTING.md](CONTRIBUTING.md), [how it is laid out and tested](docs/development.md).

## License

Flightpath is under Apache-2.0, see [LICENSE](LICENSE). Two parts of the source are the work of others, and [NOTICE](NOTICE) names
them:

- [nmx_c.proto](internal/nmxc/pb/nmx_c.proto) defines the NMX-C protocol. It is NVIDIA's, under Apache-2.0, and unchanged from
  [infra-controller](https://github.com/dsx-ai-factory/infra-controller/blob/f60d90dd2919ad1d1efcaedddae1baeb2ca993dd/crates/rpc/proto/nmx_c.proto).
- The [patches to ibsim](third-party/ibsim) contain lines of ibsim. ibsim gives a choice between the GPL and the OpenIB.org BSD
  license. Flightpath chose the latter, and [its text](third-party/ibsim/LICENSE) is beside the patches.

The shapes of UFM's calls were read in infra-controller. No code was taken from there.

Flightpath is not a product of NVIDIA. NVIDIA has no part in it and does not endorse it. The names NVLink, NMX and UFM appear here
because they name the interfaces that clients use.
