# Flightpath in a container

A release has an image with flightpath, ibsim with [the patches](infiniband.md#ibsim-with-patches), and OpenSM from Debian. It
is for Linux on amd64:

```sh
docker run --rm --volume /run/lab:/run/lab ghcr.io/sineferro/flightpath:vX.Y.Z infiniband \
  /run/lab/compute.yaml --dir /run/lab/run \
  --ibsim /usr/bin/ibsim --umad2sim /usr/lib/umad2sim/libumad2sim.so --opensm /usr/sbin/opensm
```

`vX.Y.Z` is the release. There is no tag `latest`, so always give one. The file
`IMAGES.txt` of a release has the digest. To build the image yourself, by [the Dockerfile](../../Dockerfile): `docker build --tag
flightpath .`, or nerdctl.

- **Rights**: InfiniBand and NVLink need no extra rights and no device.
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
| OpenSM, libibmad and libibumad from Debian | GPL-2 or OpenIB.org BSD, as you choose | The same, in `/usr/share/doc/PACKAGE/copyright` |
| The rest of Debian, for example glibc, bash and coreutils | GPL, LGPL and others | The source of exactly these versions, or an offer of it |

`dpkg-query -W -f '${source:Package} ${source:Version}\n'` lists the versions, and
[snapshot.debian.org](https://snapshot.debian.org) has their source. `scripts/debian-sources.sh` fetches it.

For the image of a release it is beside the image, by the same name with `-source` after the tag, for as long as the image is
there:

```sh
docker create --name source ghcr.io/sineferro/flightpath:vX.Y.Z-source none
docker cp source:/source . && docker rm source
```
