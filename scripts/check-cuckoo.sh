#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Has cards of the cuckoo at DIR at the other end of cables of this flightpath, so that a change here that breaks cuckoo shows
# here. The test is cuckoo's own, scripts/check-flightpath.sh, and its header lists what it needs: curl and jq, and for an
# InfiniBand card a real ibsim and OpenSM, without which it says NOT RUN of that one.
# Usage: scripts/check-cuckoo.sh DIR.
set -euo pipefail
[[ $# == 1 ]] || { echo "usage: check-cuckoo.sh DIR" >&2; exit 2; }
flightpath=$(cd "$(dirname "$0")/.." && pwd -P)
cuckoo=$(cd "$1" && pwd -P)
[[ $(cd "$cuckoo" && GOWORK=off go list -m) == github.com/sineferro/cuckoo ]] ||
  { echo "check-cuckoo.sh: $1 is no cuckoo" >&2; exit 2; }
exec "$cuckoo/scripts/check-flightpath.sh" "$flightpath"
