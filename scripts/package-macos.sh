#!/bin/bash
# Make a drag-to-install disk image from the same signed app used by updates.
set -euo pipefail

app=$1
image=$2
work=$(mktemp -d)
mounted=
cleanup() {
    if [ -n "$mounted" ]; then
        hdiutil detach "$mounted" >/dev/null || hdiutil detach -force "$mounted" >/dev/null || return
    fi
    rm -rf "$work"
}
trap cleanup EXIT

stage="$work/stage"
mount="$work/mount"
mkdir "$stage" "$mount"
ditto "$app" "$stage/GoDesk.app"
ln -s /Applications "$stage/Applications"
hdiutil create -volname GoDesk -srcfolder "$stage" -fs HFS+ -format UDZO "$image"
codesign --force --sign - "$image"
codesign --verify --strict "$image"
hdiutil attach -readonly -nobrowse -mountpoint "$mount" "$image"
mounted="$mount"
test "$(readlink "$mount/Applications")" = /Applications
codesign --verify --deep --strict "$mount/GoDesk.app"
for plist in LaunchAgents/com.godesk.lockscreen.agent.plist LaunchDaemons/com.godesk.lockscreen.daemon.plist; do
    cmp "$app/Contents/Library/$plist" "$mount/GoDesk.app/Contents/Library/$plist"
done
cmp "$app/Contents/MacOS/GoDesk" "$mount/GoDesk.app/Contents/MacOS/GoDesk"
