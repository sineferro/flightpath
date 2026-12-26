#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Has a card of the cuckoo at DIR at the other end of a cable of this flightpath, by the Unix sockets that both have: the card has
# a link, has none while the cable is out, and has it again. The datagrams of an InfiniBand port have to be the same on both
# sides, and each side's own tests hold it to its file. It needs no virtual machine, and no driver looks at the card.
# Usage: scripts/check-cuckoo.sh DIR. It needs curl and jq.
set -euo pipefail
[[ $# == 1 ]] || { echo "usage: check-cuckoo.sh DIR" >&2; exit 2; }
flightpath=$(cd "$(dirname "$0")/.." && pwd -P)
cuckoo=$(cd "$1" && pwd -P)
[[ $(cd "$cuckoo" && GOWORK=off go list -m) == github.com/sineferro/cuckoo ]] ||
  { echo "check-cuckoo.sh: $1 is no cuckoo" >&2; exit 2; }
diff "$flightpath/internal/infiniband/wire/testdata/datagrams.txt" "$cuckoo/internal/infiniband/testdata/datagrams.txt"
echo "the datagrams of an InfiniBand port are the same on both sides"

work=$(mktemp -d)
pids=()
finish() {
  if [[ ${#pids[@]} != 0 ]]; then kill "${pids[@]}" 2> /dev/null || true; fi
  wait
  rm -rf "$work"
}
trap finish EXIT
(cd "$flightpath" && go build -o "$work/flightpath" .)
(cd "$cuckoo" && go build -o "$work/cuckoo" ./cmd/cuckoo)
cd "$work"
./flightpath make net --hosts 2 --technology "Ethernet 25" > net.yaml
mkfifo ready
./flightpath ethernet net.yaml --dir run --listen "unix:$work/api" --sockets "host-1/eth0=$work/cable" > ready &
pids+=($!)
read -r -t 60 _ < ready
./cuckoo serve --card "$cuckoo/examples/connectx-7-ethernet.yaml" --flash flash --socket card --listen "unix:$work/control" \
  --wire cable.vm --peer cable.sw > ready &
pids+=($!)
read -r -t 60 _ < ready

cable() { # cable OUT
  curl -sSf -o /dev/null --unix-socket api -H "Authorization: Bearer $(cat run/token)" http://flightpath/v0/facts/path \
    -d '{"path": "host-1/eth0", "out": '"$1"'}'
}
link_is() { # link_is CONNECTED
  local status
  for _ in {1..100}; do
    status=$(curl -sSf --unix-socket control http://cuckoo/v0/status)
    if [[ $(jq .port.connected <<< "$status") == "$1" ]]; then return; fi
    sleep 0.1
  done
  echo "check-cuckoo.sh: the card never says that its cable has its other end: $1. It says $(jq -c .port <<< "$status")" >&2
  return 1
}
link_is true
cable true
link_is false
cable false
link_is true
echo "a card has a link while its cable is in, and none while it is out"
