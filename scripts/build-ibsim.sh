#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Builds ibsim and its library from the source at a commit, with the patches of third_party/ibsim.
# Usage: scripts/build-ibsim.sh DIRECTORY, which gets ibsim, libumad2sim.so and ibsim.licenses.
# It needs git, make, a C compiler, and libibmad and libibumad with their headers. CPPFLAGS and LDFLAGS say where these are, if
# they are not where the compiler looks. ibsim and its library are under the OpenIB.org BSD license, by the choice that each of
# their files gives. The tests of ibsim, some of which are under the GPL alone, are neither built nor kept.
set -euo pipefail
commit=db9c0e46bf23802e92cea5c72b5eea6d9075169a
source=${IBSIM_SOURCE:-https://github.com/linux-rdma/ibsim}
patches=$(cd "$(dirname "$0")/../third_party/ibsim" && pwd)
mkdir -p "$1"
out=$(cd "$1" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"

git init --quiet .
git fetch --quiet --depth 1 "$source" "$commit"
# What git fetched has the hash that was asked for, or it is another commit.
[[ $(git rev-parse FETCH_HEAD) == "$commit" ]]
git -c advice.detachedHead=false checkout --quiet FETCH_HEAD -- ibsim umad2sim include defs.mk
for p in "$patches"/*.patch; do
  patch --quiet --fuzz=0 --strip 1 < "$p"
done
for f in ibsim/*.[ch] umad2sim/*.[ch] include/*.h; do
  grep -q 'OpenIB.org BSD license below' "$f" || { echo "$f is not under the BSD license" >&2; exit 1; }
done
make --silent -C ibsim ibsim
make --silent -C umad2sim all
install -m 755 ibsim/ibsim umad2sim/libumad2sim.so "$out"
{
  echo "ibsim and libumad2sim.so, built from $source at $commit"
  echo "and changed by the flightpath project. Used under the OpenIB.org BSD license."
  echo
  cat ibsim/*.[ch] umad2sim/*.[ch] include/*.h | grep -ho 'Copyright (c).*' | sort -u
  echo
  sed -n '/Redistribution and use/,/^ \* SOFTWARE\.$/s/^ \* \{0,1\}//p' include/ibsim.h
} > "$out/ibsim.licenses"
