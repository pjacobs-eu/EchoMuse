#!/bin/sh
# Build dropbearmulti for the rescue mode: static, the password SSH the
# firmware opens when both volume buttons are held (internal/rescue). Unlike
# init's tinysshd (key-only, emOS /sbin), this is embedded in the firmware and
# started by it, so it ships for every device and needs no emOS update.
#
# Run inside an Alpine container of the TARGET arch, exactly as build-tinyssh.sh
# and build-busybox.sh are, and for the same reasons — static against musl (so
# it runs on the Echo's bionic kernel with no libc at runtime), a native build
# under the distro's own toolchain:
#
#   aarch64 (rook):            docker run --platform linux/arm64 ... alpine
#   armv7  (biscuit/radar/dot3): docker run --platform linux/arm/v7 ... alpine
#   ./build-dropbear.sh [output dir]
#
# WHY DROPBEAR, and why not tinysshd. Rescue is deliberately reachable with a
# published password (root / "rescue"), so a plain `ssh root@<ip>` works with
# nothing set up. tinysshd has no password code at all (that smaller surface is
# exactly why init keeps it for the NORMAL key-only SSH); dropbear does password
# auth. The two postures stay apart: tinysshd for the hardened everyday way in,
# dropbear only for the transient rescue. A static musl dropbear carries musl's
# own crypt, so the baked SHA-512 password hash (internal/rescue/sshd.go)
# verifies on the device regardless of bionic — proven off-device against this
# exact binary, see docs/history/device.md.
#
# dropbear is under a permissive (MIT-style) licence; the pin below records what
# it was built from.
set -e

OUT=${1:-$(cd "$(dirname "$0")" && pwd)}

ARCH=$(uname -m)
case "$ARCH" in
    aarch64) GOARCH=arm64 ;;
    armv7l)  GOARCH=arm ;;
    *)
        echo "build-dropbear.sh must run in an aarch64 or armv7 container" >&2
        echo "(uname -m says $ARCH). See the header and emos/tools/build-tinyssh.sh." >&2
        exit 1 ;;
esac

# PINNED by sha512. 2022.83 is the current release; move the pin and the value
# together, never one alone.
DB_VER=2022.83
DB_SHA512=c63afa615d64b0c8c5e739c758eb8ae277ecc36a4223b766bf562702de69910904cbc3ea98d22989df478ae419e1f81057fe1ee09616c80cb859f58f44175422

apk add --no-cache build-base linux-headers >/dev/null

DB_TARBALL=$PWD/dropbear-$DB_VER.tar.bz2
if [ ! -f "$DB_TARBALL" ]; then
    echo "fetching dropbear $DB_VER"
    wget -q -O "$DB_TARBALL" \
        "https://matt.ucc.asn.au/dropbear/releases/dropbear-$DB_VER.tar.bz2"
fi
echo "$DB_SHA512  $DB_TARBALL" | sha512sum -c - >/dev/null || {
    echo "dropbear tarball does not match its pin -- refusing" >&2
    exit 1; }
# Always from a fresh tree: this script builds more than one arch into the same
# directory, and a reused tree mixes one arch's object files into the other's
# link ("file format not recognized").
rm -rf "dropbear-$DB_VER"
tar xjf "$DB_TARBALL"
cd "dropbear-$DB_VER"

# Password auth is dropbear's default (kept); zlib is dropped so nothing dynamic
# is pulled in. One multi-call binary (MULTI=1), like busybox and tinysshd, so
# dropbearkey — which the firmware runs to make the host key — is the same file.
./configure --disable-zlib >/dev/null 2>&1
make PROGRAMS="dropbear dropbearkey" MULTI=1 LDFLAGS="-static" >/dev/null

# ---- Verification. Each check is something that fails SILENTLY on hardware.
readelf -l dropbearmulti | grep -q INTERP && {
    echo "dropbearmulti is dynamically linked -- refusing" >&2; exit 1; }
readelf -h dropbearmulti | grep -q "Type:.*EXEC" || {
    echo "dropbearmulti is not ET_EXEC -- refusing" >&2; exit 1; }
case "$ARCH" in
    aarch64) readelf -h dropbearmulti | grep -q "Machine:.*AArch64" || {
        echo "dropbearmulti is not an AArch64 binary -- refusing" >&2; exit 1; } ;;
    armv7l)  readelf -h dropbearmulti | grep -q "Machine:.*ARM" || {
        echo "dropbearmulti is not an ARM binary -- refusing" >&2; exit 1; } ;;
esac

# The multi-call dispatch and key generation work here, under the same build,
# before they have to on an Echo: the firmware runs this file as dropbearkey.
k=$(mktemp -d)
ln -s "$PWD/dropbearmulti" "$k/dropbearkey"
"$k/dropbearkey" -t ed25519 -f "$k/hostkey" >/dev/null 2>&1
[ -s "$k/hostkey" ] || {
    echo "dropbearkey made no host key -- refusing" >&2; exit 1; }
rm -rf "$k"

mkdir -p "$OUT"
install -m 0755 dropbearmulti "$OUT/dropbearmulti-$GOARCH"
echo
printf 'built into %s: dropbearmulti-%s %d bytes  %s...\n' "$OUT" "$GOARCH" \
    "$(stat -c%s "$OUT/dropbearmulti-$GOARCH")" \
    "$(sha256sum "$OUT/dropbearmulti-$GOARCH" | cut -c1-16)"
