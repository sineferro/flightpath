# Flightpath in a container

A release has an image with flightpath, ibsim with [the patches](infiniband.md#ibsim-with-patches), OpenSM from Debian, and the
[QEMU](https://github.com/sineferro/qemu-build) that [devices](devices.md) run in. It is for Linux on amd64:

```sh
docker run --rm --volume /run/lab:/run/lab ghcr.io/sineferro/flightpath:vX.Y.Z infiniband \
  /run/lab/compute.yaml --dir /run/lab/run \
  --ibsim /usr/bin/ibsim --umad2sim /usr/lib/umad2sim/libumad2sim.so --opensm /usr/sbin/opensm
```

`vX.Y.Z` is the release. To try the newest, `latest` in its place is the image of the latest one. That name moves, so in a file
write a release, or better its digest, which `docker buildx imagetools inspect ghcr.io/sineferro/flightpath:vX.Y.Z` prints.
`gh attestation verify oci://ghcr.io/sineferro/flightpath:vX.Y.Z --repo sineferro/flightpath` says which workflow made it, and of
which commit. To build the image yourself, by [the Dockerfile](../../Dockerfile): `docker build --tag flightpath .`, or nerdctl.

- **Rights**: InfiniBand and NVLink need no extra rights and no device.
- **Devices**: QEMU is in `/opt/qemu` and on `PATH`, so `--qemu` is not needed. Give the container KVM by `--device /dev/kvm`,
  without which a guest takes ten or more times as long, and mount your images. Their disks are in `--dir`:

  ```sh
  docker run --rm --device /dev/kvm --sysctl net.unix.max_dgram_qlen=512 --volume /run/lab:/run/lab \
    ghcr.io/sineferro/flightpath:vX.Y.Z ethernet /run/lab/mgmt.yaml --dir /run/lab/run \
    --device 'mgmt-leaf-%n=/run/lab/sonic.yaml'
  ```

  The forwards to a device's management port are on the container's own 127.0.0.1, at ports that QEMU picks. `ssh`, SNMP and
  gNMI tools on your computer do not reach them with this command, and `--publish` cannot help. On Linux add `--network host`,
  which puts them, and all else that flightpath listens on, on your computer's loopback. Or run the tool in the container's
  network: give that container a `--name`, and the tool's `--network container:NAME`.
- **Files**: map every path that the command line names. Here `/run/lab` has the file of the network and the
  directory for `--dir`. If `--dir` is not in a volume, its token and partitions are gone with the container.
- **Ethernet over sockets**: add `--sysctl net.unix.max_dgram_qlen=512`, or [bursts of a guest are lost](ethernet.md#sockets), as
  a container has 10.
- **Diagnostic programs**: `iblinkinfo`, `perfquery` and the others of `infiniband-diags` are in the image. ibsim's sockets are in
  the network namespace of the container, so a program outside does not see the fabric. Run the program in a guest, or in the
  container by `docker exec`, with [the environment](infiniband.md#run-it) that the line on stdout has under `networks`.
- **The operator API** is on the loopback of the container. [More options](alone.md#in-a-container) let others reach it.
- **Test**: `make test-image` builds the image and runs a fabric with cards in it.

## If you give the image to others

You then have to give more with it:

| In the image | Licence | What goes with it |
|---|---|---|
| flightpath and the Go modules in it | Apache-2.0, BSD and similar | Their texts, in `/usr/share/doc/flightpath/copyright` |
| ibsim and its library, with the patches | OpenIB.org BSD | The copyright notices and the disclaimer, in `/usr/share/doc/ibsim/copyright` |
| QEMU and the libraries built into it | GPL-2.0, and those of the libraries | Their texts, in `/opt/qemu`, and the source: an archive of the [qemu-build](https://github.com/sineferro/qemu-build) release that the [Dockerfile](../../Dockerfile) names, or an offer of it |
| OpenSM, libibmad and libibumad from Debian | GPL-2 or OpenIB.org BSD, as you choose | The same, in `/usr/share/doc/PACKAGE/copyright` |
| The rest of Debian, for example glibc, bash and coreutils | GPL, LGPL and others | The source of exactly these versions, or an offer of it |

`dpkg-query -W -f '${source:Package} ${source:Version}\n'` lists the versions, and
[snapshot.debian.org](https://snapshot.debian.org) has their source. `scripts/debian-sources.sh` fetches it.

The source of the Debian packages of a release's image is beside the image, by the release's tag with `-source` after it, for as
long as the image is there. There is no `latest-source`: `docker run --rm ghcr.io/sineferro/flightpath:latest version` prints
the release.

```sh
docker create --name source ghcr.io/sineferro/flightpath:vX.Y.Z-source none
docker cp source:/source . && docker rm source
```
