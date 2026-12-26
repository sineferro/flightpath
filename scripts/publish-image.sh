#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# Builds an image of a release, and pushes it with the source of the Debian packages in it, which has to be where the image is.
# The image gets its name last of all, so there is none by that name whose source is missing or that does not start.
# Usage: scripts/publish-image.sh REPOSITORY VERSION, as ghcr.io/sineferro/flightpath v0.1.0. It prints REPOSITORY:VERSION@DIGEST.
# It needs docker with buildx, whose builder can push by digest, and a login to the registry. One of your own does too.
set -euo pipefail
shopt -s inherit_errexit
cd "$(dirname "$0")/.."
repository=$1 version=$2
url=https://github.com/sineferro/flightpath
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

push() { # push TITLE ARGUMENTS...: builds that, and prints the digest it has in the registry
  docker buildx build --platform linux/amd64 --provenance=false \
    --label "org.opencontainers.image.title=$1" \
    --label "org.opencontainers.image.source=$url" \
    --label "org.opencontainers.image.version=$version" \
    --label "org.opencontainers.image.revision=$(git rev-parse HEAD)" \
    --label "org.opencontainers.image.created=$(TZ=UTC git log -1 --date=format-local:%Y-%m-%dT%H:%M:%SZ --format=%cd)" \
    --output "type=image,name=$repository,push-by-digest=true,push=true" --metadata-file "$work/pushed.json" "${@:2}" >&2
  jq -er '."containerimage.digest"' "$work/pushed.json"
}

name() { # name TAG DIGEST
  # as it is and not within an index, which would have a digest that no attestation is of
  docker buildx imagetools create --prefer-index=false --tag "$repository:$1" "$repository@$2" >&2
  local got
  got=$(docker buildx imagetools inspect --format '{{json .Manifest}}' "$repository:$1" | jq -er .digest)
  [[ $got == "$2" ]] || { echo "publish-image.sh: $repository:$1 is $got, and $2 was pushed" >&2; exit 1; }
}

image=$(push flightpath --label "org.opencontainers.image.documentation=$url/blob/$version/docs/guides/container.md" .)
said=$(docker run --rm "$repository@$image" version)
[[ $said == "$version-$(git rev-parse HEAD | cut -c1-7)" ]] ||
  { echo "publish-image.sh: the image says that it is $said" >&2; exit 1; }

mkdir "$work/source"
docker run --rm --entrypoint cat "$repository@$image" /var/lib/dpkg/status > "$work/status"
scripts/debian-sources.sh "$work/source" < "$work/status" >&2
printf 'FROM scratch\nCOPY source /source\n' > "$work/Dockerfile"
source=$(push "source of the Debian packages in flightpath" "$work")

name "$version-source" "$source"
name "$version" "$image"
echo "$repository:$version@$image"
