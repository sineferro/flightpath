#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Builds and vets the parliament at DIR on the flightpath that this script lies in, by a workspace outside of both, and runs the
# tests of its packages that import flightpath, so that a change here that breaks parliament shows here. A package none of whose
# tests ran, as each was skipped, fails: it would show nothing. Those on real programs are skipped and listed.
# Usage: scripts/check-parliament.sh DIR. It needs jq.
set -euo pipefail
shopt -s inherit_errexit
[[ $# == 1 ]] || { echo "usage: check-parliament.sh DIR" >&2; exit 2; }
flightpath=$(cd "$(dirname "$0")/.." && pwd -P)
[[ -z ${JSONDIR:-} ]] || { mkdir -p "$JSONDIR" && JSONDIR=$(cd "$JSONDIR" && pwd); }
cd "$1"
[[ $(GOWORK=off go list -m) == github.com/sineferro/parliament ]] ||
  { echo "check-parliament.sh: $1 is no parliament" >&2; exit 2; }

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GOWORK=$work/go.work
(cd "$work" && go work init "$flightpath" "$OLDPWD")
go build ./...
go vet ./...
packages=$(go list -f '{{.ImportPath}} {{join .Imports " "}} {{join .TestImports " "}} {{join .XTestImports " "}}' ./... |
  awk '/ github\.com\/sineferro\/flightpath\// { print $1 }')
[[ -n $packages ]] || { echo "check-parliament.sh: nothing there imports flightpath" >&2; exit 1; }
# shellcheck disable=SC2086 # one word for each package
go test -count=1 -timeout 10m -json $packages > "$work/ran" || failed=$?
[[ -z ${JSONDIR:-} ]] || cp "$work/ran" "$JSONDIR/parliament.json"
jq -j '.Output // empty' "$work/ran" | grep -v -e '^=== ' -e '^ *--- PASS' -e '^PASS$' || true
[[ -z ${failed-} ]] || exit "$failed"
idle=$(jq -rs --arg all "$packages" '
  ($all | split("\n")) - (map(select(.Action == "pass" and .Test != null) | .Package) | unique) | .[]' "$work/ran")
[[ -z $idle ]] || { echo "check-parliament.sh: no test ran in $idle" >&2; exit 1; }
