#!/usr/bin/env bash
set -euo pipefail

# tan v0.4.0 supports linux.depends. Add the optional codec dependencies to
# the generated control file before validating and uploading the package.
deb=$1
tmp=$(mktemp -d "$(dirname "$deb")/.deb.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
dpkg-deb --raw-extract "$deb" "$tmp/tree"
sed -i '/^Recommends:/d; /^Depends:/a Recommends: gstreamer1.0-plugins-ugly, gstreamer1.0-libav, gstreamer1.0-vaapi' "$tmp/tree/DEBIAN/control"
dpkg-deb --root-owner-group --build "$tmp/tree" "$tmp/out.deb"
mv "$tmp/out.deb" "$deb"
