#!/bin/bash
# Takes the README screenshots of the menu with made-up demo data (no AWS account involved), in English
# and Simplified Chinese. Needs a Debug build: (cd ui/macos && swift build). Writes docs/images/*.png.
# Only the menu's own window is captured, never the whole screen. SHOT_APPEARANCE=light|dark overrides the system one.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$WORK/home"

(cd "$ROOT" && go run ./tools/demostate "$WORK/demo.json")

BIN="$ROOT/ui/macos/.build/debug/SSMTunnel"
for lang in en zh-Hans; do
  suffix=$([[ $lang == en ]] && echo "" || echo ".zh-CN")
  for shot in "menu:" "connection-info:web-1/$( [[ $lang == en ]] && echo 'Connection Info' || echo '连接信息')"; do
    name=${shot%%:*} sub=${shot#*:}
    HOME="$WORK/home" SSMT_UI_LANG=$lang SSMT_UI_APPEARANCE="${SHOT_APPEARANCE:-}" SSMT_UI_DEMO="$WORK/demo.json" SSMT_UI_SELFTEST=@shot \
      SSMT_UI_SHOT_SUB="$sub" SSMT_UI_SHOT="$ROOT/docs/images/$name$suffix.png" \
      SSMT_PATH="$ROOT/build/SSM Tunnel.app/Contents/Helpers/ssmt" \
      perl -e 'alarm 60; exec @ARGV' "$BIN" >/dev/null
    echo "docs/images/$name$suffix.png"
  done
done
