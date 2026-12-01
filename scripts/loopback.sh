#!/bin/bash
# Loopback measurement on one Mac: the animation window keeps the screen
# changing, kkdesk -host shares the screen, kkdesk -connect 127.0.0.1 views it
# (view-only). Usage: scripts/loopback.sh <outdir> [seconds] [extra host flags...]
# KKDESK_EXCLUDE_SELF=0 keeps kkdesk windows in the capture (no SCK
# exclusion filter, as in a session from another machine; see host.go).
# DECODE_ONLY=1 decodes without creating the viewer window.
# STATIC=1 skips the animation. KKDESK_BIN and ANIM_BIN can reuse builds.
set -euo pipefail
out=${1:?outdir}; secs=${2:-60}; shift 2 || true
root=$(cd "$(dirname "$0")/.." && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
bin=$out/bin
cd "$root"
if [[ -z ${KKDESK_BIN:-} || ( ${STATIC:-0} != 1 && -z ${ANIM_BIN:-} ) ]]; then
	mkdir -p "$bin"
fi
kkdesk=${KKDESK_BIN:-$bin/kkdesk}
if [[ -z ${KKDESK_BIN:-} ]]; then
	CGO_ENABLED=1 go build -o "$kkdesk" .
fi
export TANGO_LAUNCH_BACKGROUND=1
cleanup() {
	for pid in ${view:-} ${host:-} ${anim:-}; do kill "$pid" 2>/dev/null || true; done
	wait 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [[ ${STATIC:-0} != 1 ]]; then
	anim_bin=${ANIM_BIN:-$bin/anim}
	if [[ -z ${ANIM_BIN:-} ]]; then
		CGO_ENABLED=1 go build -o "$anim_bin" ./scripts/anim
	fi
	"$anim_bin" ${ANIM_ARGS:-} >"$out/anim.out" 2>&1 & anim=$!
	sleep 2
fi
port=${PORT:-21918}
KKDESK_CONFIG_DIR="$out/host-config" "$kkdesk" -host -autoaccept -password 123456 -listen "127.0.0.1:$port" -log "$out/host.jsonl" "$@" >"$out/host.out" 2>&1 & host=$!
for _ in $(seq 1 100); do
	grep -q 'host listening' "$out/host.out" && break
	kill -0 "$host" 2>/dev/null || break
	sleep 0.05
done
grep -q 'host listening' "$out/host.out" || { cat "$out/host.out" >&2; exit 1; }
view_flags=()
if [[ ${DECODE_ONLY:-0} == 1 ]]; then
	view_flags+=(-decode-only)
fi
KKDESK_CONFIG_DIR="$out/view-config" "$kkdesk" -connect "127.0.0.1:$port" -password 123456 -view-only ${view_flags[@]+"${view_flags[@]}"} -log "$out/view.jsonl" >"$out/view.out" 2>&1 & view=$!
printf '%s %s\n' "$host" "$view" >"$out/pids.txt"
sleep "$secs"
cleanup
trap - EXIT
go run ./scripts/summary "$out/host.jsonl" "$out/view.jsonl" | tee "$out/summary.txt"
