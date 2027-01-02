#!/usr/bin/env bash
# SPDX-License-Identifier: Apache-2.0
#
# check-device.sh [CACHE_DIR]: runs the test of a device with a small Linux guest in a real QEMU. It fetches the kernel, the
# driver modules and BusyBox of Ubuntu 26.04 from a dated snapshot of the archive, and the project's QEMU build, each pinned
# by sha256, and builds the guest of them without root. What is in CACHE_DIR, local/device without one, is checked again and
# not fetched again. Nothing of it is kept in the repository.
#
#   FLIGHTPATH_QEMU=PATH   this qemu-system-x86_64, with qemu-img beside it or in PATH, instead of the fetched one
#   NOKVM=1                with /dev/kvm out of reach, in a user namespace, so that the guest is emulated
#
# To move a pin, take Filename and SHA256 from the snapshot's dists/*/main/binary-amd64/Packages.xz. Needs curl, sha256sum,
# ar, tar, zstd, xz, gzip, mformat and mcopy (mtools), and unshare for NOKVM.
set -euo pipefail
cd "$(dirname "$0")/.."

die() {
	echo "check-device.sh: $*" >&2
	exit 1
}

for tool in curl sha256sum ar tar zstd xz gzip mformat mcopy; do
	command -v "$tool" >/dev/null || die "missing tool: $tool"
done
mkdir -p "${1:-local/device}/downloads"
cache=$(cd "${1:-local/device}" && pwd -P)

snapshot=https://snapshot.ubuntu.com/ubuntu/20261215T000000Z/pool/main
release=7.0.0-48-generic
qemu_release=https://github.com/sineferro/qemu-build/releases/download/11.2.0-sineferro-6
qemu_archive=qemu-build-11.2.0-7af4558cf1dc-linux-x86_64.tar.xz
qemu_sha=b8722e74fc97c46e6e726ce08833eecc9549cfff0a37f915c6a6c588210d713b

# fetched URL SHA: the path of the download, checked.
fetched() {
	local file=$cache/downloads/${1##*/}
	[ -f "$file" ] || { curl -fsSL --retry 3 -o "$file.part" "$1" && mv "$file.part" "$file"; }
	echo "$2  $file" | sha256sum --quiet -c - >&2 || { rm -f "$file"; exit 1; }
	echo "$file"
}

# unpacked DIR DEB: the package's files in DIR, made anew.
unpacked() {
	local data
	rm -rf "$1"
	mkdir -p "$1/ar"
	(cd "$1/ar" && ar x "$2")
	for data in "$1"/ar/data.tar*; do tar -xf "$data" -C "$1"; done
}

if [ -z "${FLIGHTPATH_QEMU:-}" ]; then
	archive=$(fetched "$qemu_release/$qemu_archive" "$qemu_sha")
	rm -rf "$cache/qemu"
	mkdir "$cache/qemu"
	tar -xJf "$archive" -C "$cache/qemu" --strip-components=1
	FLIGHTPATH_QEMU=$cache/qemu/bin/qemu-system-x86_64
fi
"$FLIGHTPATH_QEMU" -version

image=$(fetched "$snapshot/l/linux-signed/linux-image-${release}_7.0.0-48.48_amd64.deb" \
	2dbea377706d1344c0bd9e98d094356e9698311bdc4d7b0aa457b42417e7d109)
modules=$(fetched "$snapshot/l/linux/linux-modules-${release}_7.0.0-48.48_amd64.deb" \
	0f87d62c2a7204e4e27e7b7f7a3915d39b920fc1fac145fc315564b2d3a0f39b)
busybox=$(fetched "$snapshot/b/busybox/busybox-static_1.37.0-7ubuntu1_amd64.deb" \
	fd605342f62268753076aa7d9321ff098b36ba53e47434145a9aedc28fd141a4)
unpacked "$cache/image" "$image"
unpacked "$cache/modules" "$modules"
unpacked "$cache/busybox" "$busybox"

guest=$cache/guest
root=$cache/root
rm -rf "$guest" "$root"
mkdir -p "$guest" "$root"/{bin,modules,proc,sys,dev,cidata,disk}
cp "$cache/image/boot/vmlinuz-$release" "$guest/vmlinuz"
cp "$cache/busybox/usr/bin/busybox" "$root/bin/"
cp internal/command/testdata/device/init "$root/init"
chmod 755 "$root/init" "$root/bin/busybox"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o "$root/bin/guestd" ./internal/command/testdata/device/guestd
# The drivers that the kernel does not have in itself, in the order that they load in. The number keeps it.
number=0
for module in net/llc/llc net/802/stp net/bridge/bridge fs/nls/nls_iso8859-1 drivers/usb/storage/usb-storage; do
	number=$((number + 1))
	found=("$cache"/modules/{,usr/}lib/modules/$release/kernel/$module.ko.zst)
	for file in "${found[@]}"; do
		[ ! -f "$file" ] || zstd -dqf "$file" -o "$root/modules/$number-${module##*/}.ko"
	done
	[ -f "$root/modules/$number-${module##*/}.ko" ] || die "no module $module"
done
(cd "$root" && find . | "$cache/busybox/usr/bin/busybox" cpio -o -H newc 2>/dev/null) | gzip -1 >"$guest/initrd.gz"
rm -rf "$cache/image" "$cache/modules" "$root"

[[ -z ${JSONDIR:-} ]] || { mkdir -p "$JSONDIR" && JSONDIR=$(cd "$JSONDIR" && pwd); }
# Where JSONDIR is set, the events of the tests go there too, as go test -json, for their times.
tests() {
  if [[ -z ${JSONDIR:-} ]]; then "${GO:-go}" test "$@"; return; fi
  "${GO:-go}" test -json "$@" | tee "$JSONDIR/device.json" | jq -j '.Output // empty'
}
run=(-count=1 -v -timeout 14m -run '^TestALinuxGuestAsADevice$' ./internal/command)
export FLIGHTPATH_QEMU FLIGHTPATH_GUEST=$guest JSONDIR
if [ -n "${NOKVM:-}" ]; then
	# A device node on a mount without devices cannot be opened.
	export -f tests
	exec unshare --user --map-root-user --mount bash -c \
		'set -o pipefail; mount --bind /dev/kvm /dev/kvm && mount -o remount,bind,nodev /dev/kvm && tests "$@"' bash "${run[@]}"
fi
tests "${run[@]}"
