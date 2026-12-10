#!/bin/bash
# Takes the README screenshots of the menu with made-up demo data (no core, no AWS account involved), in English
# and Simplified Chinese, from a test build of the tray app (-tags vivahead). Writes docs/images/*.png.
# Only the menu's own window is captured, never the whole screen. SHOT_APPEARANCE=light|dark overrides the system one.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/home"

(cd "$ROOT" && go run ./tools/demostate "$WORK/demo.json")
(cd "$ROOT/ui" && go build -tags vivahead -o "$WORK/ui" . 2>/dev/null)

for lang in en zh-Hans; do
  suffix=$([[ $lang == en ]] && echo "" || echo ".zh-CN")
  for shot in "menu:" "connection-info:web-1/$( [[ $lang == en ]] && echo 'Connection Info' || echo '连接信息')"; do
    name=${shot%%:*} sub=${shot#*:} out="$ROOT/docs/images/$name$suffix.png"
    rm -f "$out"
    # A menu that opens before the app has settled is sometimes missed: try again.
    for try in 1 2 3; do
      [[ -f "$out" ]] && break
      HOME="$WORK/home" SSMT_UI_PREFS="$WORK/prefs.json" SSMT_UI_LANG=$lang SSMT_UI_APPEARANCE="${SHOT_APPEARANCE:-}" \
        SSMT_UI_RESOURCES="$ROOT/ui/Resources" SSMT_UI_DEMO="$WORK/demo.json" SSMT_UI_OPEN=shot \
        SSMT_UI_SHOT_SUB="$sub" SSMT_UI_SHOT="$out" perl -e 'alarm 60; exec @ARGV' "$WORK/ui" >/dev/null 2>&1 || true
    done
    [[ -f "$out" ]] || { echo "no screenshot: $out" >&2; exit 1; }
    echo "docs/images/$name$suffix.png"
  done
done
