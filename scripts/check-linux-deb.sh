#!/usr/bin/env bash
set -euo pipefail

deb=$1
arch=$2
test "$(dpkg-deb -f "$deb" Architecture)" = "$arch"
test "$(dpkg-deb -f "$deb" Package)" = godesk
dpkg-deb --fsys-tarfile "$deb" | tar -xOf - ./usr/share/applications/com.godesk.desktop.desktop |
    awk '/^Name=GoDesk$/ { name = 1 } /^Exec=GoDesk %U$/ { exec = 1 } END { exit !(name && exec) }'
require_field() {
    local field=$1 package
    shift
    local dependencies
    dependencies=$(dpkg-deb -f "$deb" "$field" | tr -d ' ')
    for package; do
        if [[ ",$dependencies," != *",$package,"* ]]; then
            printf 'Missing %s package %s in %s\n' "$field" "$package" "$deb" >&2
            return 1
        fi
    done
}
require_field Depends libx11-6 libxext6 libxtst6 libxfixes3 \
    libgstreamer1.0-0 gstreamer1.0-plugins-base gstreamer1.0-plugins-good \
    gstreamer1.0-plugins-bad gstreamer1.0-gtk3 gstreamer1.0-gl
require_field Recommends gstreamer1.0-plugins-ugly gstreamer1.0-libav gstreamer1.0-vaapi
