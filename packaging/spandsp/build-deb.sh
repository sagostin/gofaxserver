#!/usr/bin/env bash
# Build libspandsp4 .debs with the fax page-header fix (freeswitch/spandsp#129).
#
#   packaging/spandsp/build-deb.sh [output-dir]      # default: ./dist
#
# Used by examples/freeswitch/Dockerfile and for Debian host installs.
# Build on the same Debian release and architecture you will install on.
# Needs: git build-essential debhelper dh-autoreconf autotools-dev doxygen
#        docbook-xsl xsltproc libtiff-dev libjpeg-dev
set -euo pipefail

SPANDSP_REPO=${SPANDSP_REPO:-https://github.com/freeswitch/spandsp}
SPANDSP_COMMIT=${SPANDSP_COMMIT:-8a1ca58291c9d8bd2f5adf1f86f1e2d56f7b3b0d} # tag v3.1.2
# Sorts above SignalWire's own 3.1.2-* builds.
DEB_VERSION=${DEB_VERSION:-3.1.2+gofax1-1}

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
mkdir -p "${1:-dist}"
out=$(cd "${1:-dist}" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

git clone -q "$SPANDSP_REPO" "$work/spandsp"
cd "$work/spandsp"
git checkout -q "$SPANDSP_COMMIT"
git apply "$here/129-fax-header-width.patch"

{
    printf 'spandsp (%s) unstable; urgency=medium\n\n' "$DEB_VERSION"
    printf '  * Fix stretched/truncated fax page header (freeswitch/spandsp#129).\n\n'
    printf ' -- gofaxserver <noreply@localhost>  %s\n\n' "$(date -R)"
    cat debian/changelog
} > debian/changelog.new
mv debian/changelog.new debian/changelog

dpkg-buildpackage -b -us -uc

# Refuse to hand out a library that still truncates the header.
gcc -w -Isrc "$here/header-test.c" src/.libs/libspandsp.a -ltiff -ljpeg -lm -o "$work/header-test"
(cd "$work" && ./header-test)

# -dev is only needed to compile FreeSWITCH from source.
cp "$work"/libspandsp4_*.deb "$work"/libspandsp4-dev_*.deb "$out/"
ls -l "$out"/libspandsp4*.deb
