#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Builds the image, and has it run a fabric with cards. It needs BuildKit, by docker or nerdctl.
# Usage: scripts/test-image.sh [NAME], flightpath:test if there is none.
set -euo pipefail
cd "$(dirname "$0")/.."
[[ -z ${JSONDIR:-} ]] || { mkdir -p "$JSONDIR" && JSONDIR=$(cd "$JSONDIR" && pwd); }
# Where JSONDIR is set, the events of the tests go there too, as go test -json, for their times.
tests() {
  if [[ -z ${JSONDIR:-} ]]; then "${GO:-go}" test "$@"; return; fi
  "${GO:-go}" test -json "$@" | tee "$JSONDIR/test-image.json" | jq -j '.Output // empty'
}
containers=${CONTAINERS:-$(command -v docker || command -v nerdctl)}
image=${1:-flightpath:test}
"$containers" build --tag "$image" .
FLIGHTPATH_CONTAINERS=$containers FLIGHTPATH_IMAGE=$image tests -count=1 -run '^TestImage' -v ./internal/command
