#!/usr/bin/env bash
set -euo pipefail

project=$1
build=$(cd "$2" && pwd)
mkdir -p "$3"
output=$(cd "$3" && pwd)
shift 3

# Tan uses the product name for both desktop branding and release filenames.
# Generate the signed URLs with the lowercase release name.
config=$(mktemp -d)
windows_exe="$build/windows-amd64/GoDesk.exe"
release_exe="$build/windows-amd64/godesk.exe"
linked=false
cleanup() {
    if "$linked"; then rm -f "$release_exe"; fi
    rm -rf "$config"
}
trap cleanup EXIT

jq '.name = "godesk"' "$project/tan.json" > "$config/tan.json"
if [[ -f "$windows_exe" && ! "$windows_exe" -ef "$release_exe" ]]; then
    ln "$windows_exe" "$release_exe"
    linked=true
fi

tan release-manifest -C "$config" -build "$build" -o "$output" -windows exe -linux dir "$@"
