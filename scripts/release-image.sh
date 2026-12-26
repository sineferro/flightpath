#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Builds the image of a release from the release's own program, checks that it starts, and fetches the source of the Debian
# packages in it, which has to be where the image is. Only if it is given REPOSITORY it pushes them then: the source first, as
# REPOSITORY:VERSION-source, so that there is no image whose source is missing, and then the image, as REPOSITORY:VERSION. What it
# pushes is what it checked, and not built again: the packages that Debian has may be others an hour later.
# Usage: scripts/release-image.sh VERSION PROGRAMS [REPOSITORY], as v0.1.0 local/dist ghcr.io/sineferro/flightpath, where PROGRAMS
# has flightpath-linux-amd64 and LICENSES.txt of the release.
# It needs docker, whose builder has to be BuildKit, and to push a login to the registry.
set -euo pipefail
shopt -s inherit_errexit
version=$1 programs=$(realpath "$2") repository=${3:-}
cd "$(dirname "$0")/.."
url=https://github.com/sineferro/flightpath
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

build() { # build NAME TITLE ARGUMENTS...
  docker build --platform linux/amd64 --provenance=false --tag "$1" \
    --label "org.opencontainers.image.title=$2" \
    --label "org.opencontainers.image.source=$url" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
    --label "org.opencontainers.image.created=$(TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)" \
    "${@:3}" >&2
}

# It takes the place of the stage flightpath of the Dockerfile, which would compile another.
mkdir -p "$work/programs/out" "$work/source/source"
install -m 0755 "$programs/flightpath-linux-amd64" "$work/programs/out/flightpath"
install -m 0644 "$programs/LICENSES.txt" "$work/programs/out/flightpath.licenses"
image=${repository:-flightpath}:$version
build "$image" flightpath --label "org.opencontainers.image.documentation=$url/blob/$version/docs/guides/container.md" \
  --build-context "flightpath=$work/programs" .
said=$(docker run --rm "$image" version)
[[ $said == "$version-$(git rev-parse HEAD | cut -c1-7)" ]] ||
  { echo "release-image.sh: the image says that it is $said" >&2; exit 1; }

docker run --rm --entrypoint cat "$image" /var/lib/dpkg/status > "$work/status"
scripts/debian-sources.sh "$work/source/source" < "$work/status" >&2
printf 'FROM scratch\nCOPY source /source\n' > "$work/source/Dockerfile"
build "$image-source" "source of the Debian packages in flightpath" "$work/source"

if [[ -n $repository ]]; then
  # Also over one that is there: it is of a run that failed before its image was pushed, which may have had other packages.
  docker push "$image-source" >&2
  docker push "$image" >&2
fi
