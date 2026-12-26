# Flightpath with ibsim and OpenSM, for InfiniBand too. docs/guides/container.md says how it is run, and what whoever gives it
# away has to offer with it. scripts/test-image.sh builds and tries it.
FROM golang:1.27-trixie AS flightpath
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -o /out/flightpath \
  -ldflags "-X github.com/sineferro/flightpath/program.stamped=$(scripts/version.sh)" . \
  && scripts/licenses.sh . > /out/flightpath.licenses

FROM debian:13-slim AS ibsim
RUN apt-get update && apt-get install --yes --no-install-recommends \
  ca-certificates gcc git libc6-dev libibmad-dev libibumad-dev make patch
COPY scripts/build-ibsim.sh /src/scripts/
COPY third_party/ibsim /src/third_party/ibsim
RUN /src/scripts/build-ibsim.sh /out

FROM debian:13-slim
RUN apt-get update && apt-get install --yes --no-install-recommends libibmad5 opensm && rm -rf /var/lib/apt/lists/*
COPY --from=ibsim /out/ibsim /usr/bin/
COPY --from=ibsim /out/libumad2sim.so /usr/lib/umad2sim/
COPY --from=ibsim /out/ibsim.licenses /usr/share/doc/ibsim/copyright
COPY --from=flightpath /out/flightpath /usr/bin/
COPY --from=flightpath /out/flightpath.licenses /usr/share/doc/flightpath/copyright
ENTRYPOINT ["/usr/bin/flightpath"]
