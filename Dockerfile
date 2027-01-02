# Flightpath with ibsim and OpenSM, for InfiniBand too, and a QEMU for devices. docs/guides/container.md says how it is run, and
# what whoever gives it away has to offer with it. scripts/test-image.sh builds and tries it.
FROM golang:1.27-trixie AS flightpath
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN version=$(scripts/version.sh) \
  && CGO_ENABLED=0 go build -trimpath -o /out/flightpath -ldflags "-X main.stamped=$version" . \
  && go tool release licenses . > /out/flightpath.licenses

FROM debian:13-slim AS ibsim
RUN apt-get update && apt-get install --yes --no-install-recommends \
  ca-certificates gcc git libc6-dev libibmad-dev libibumad-dev make patch
COPY scripts/build-ibsim.sh /src/scripts/
COPY third-party/ibsim /src/third-party/ibsim
RUN /src/scripts/build-ibsim.sh /out

# QEMU's build is Debian 13 too, and has QEMU in /opt/qemu, on PATH.
FROM ghcr.io/sineferro/qemu-build:11.2.0-sineferro-6@sha256:99ba25c0e611857e7ba4fdbfbfea87b3ae1999e533b8cf129b6430ea92de99ff
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates libibmad5 opensm && rm -rf /var/lib/apt/lists/*
COPY --from=ibsim /out/ibsim /usr/bin/
COPY --from=ibsim /out/libumad2sim.so /usr/lib/umad2sim/
COPY --from=ibsim /out/ibsim.licenses /usr/share/doc/ibsim/copyright
COPY --from=flightpath /out/flightpath /usr/bin/
COPY --from=flightpath /out/flightpath.licenses /usr/share/doc/flightpath/copyright
ENTRYPOINT ["/usr/bin/flightpath"]
