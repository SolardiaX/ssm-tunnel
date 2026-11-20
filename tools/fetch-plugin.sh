#!/bin/bash
# Download and verify the session-manager-plugin bundled with the app (pinned version, design doc 5.2 "Packaging").
#   Version: third_party/session-manager-plugin/VERSION (the direct-launch argument format was only tested on this version, see 4.5)
#   Checks: 1) the download's SHA-256 must match SHA256SUMS; 2) the binary must carry Amazon's Developer ID signature
#           (Team ID 94KV3E626L) and pass strict codesign verification; 3) the VERSION in the bundle must match
#   Output: universal binary (arm64 + x86_64) plus NOTICE, LICENSE, THIRD-PARTY under third_party/session-manager-plugin/
# Usage: tools/fetch-plugin.sh [--pin]
#   --pin: if SHA256SUMS has no entry for this version yet, record the hash after the signature check passes (then commit it)
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
DIR="$ROOT/third_party/session-manager-plugin"
VERSION=$(tr -d '[:space:]' < "$DIR/VERSION")
SUMS="$DIR/SHA256SUMS"
TEAM_ID=94KV3E626L
BASE="https://s3.amazonaws.com/session-manager-downloads/plugin/$VERSION"
PIN=${1:-}

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT
touch "$SUMS"

fetch() { # <arch dir name> <local name>
  local remote=$1 name=$2 zip="$TMP/$2.zip"
  echo "== Downloading $VERSION/$remote"
  curl -fsS --max-time 300 -o "$zip" "$BASE/$remote/sessionmanager-bundle.zip"
  local got; got=$(shasum -a 256 "$zip" | awk '{print $1}')
  local key="$VERSION/$remote/sessionmanager-bundle.zip"
  local want; want=$(awk -v k="$key" '$2 == k {print $1}' "$SUMS")
  mkdir -p "$TMP/$name"
  (cd "$TMP/$name" && unzip -q "$zip")
  local bundle="$TMP/$name/sessionmanager-bundle"
  [[ "$(tr -d '[:space:]' < "$bundle/VERSION")" == "$VERSION" ]] || { echo "bundle version is not $VERSION"; exit 1; }
  local bin="$bundle/bin/session-manager-plugin"
  codesign --verify --strict "$bin"
  local team; team=$(codesign -dv "$bin" 2>&1 | awk -F= '/^TeamIdentifier=/{print $2}')
  [[ "$team" == "$TEAM_ID" ]] || { echo "signed by ${team}, not Amazon (${TEAM_ID})"; exit 1; }
  if [[ -z "$want" ]]; then
    if [[ "$PIN" != "--pin" ]]; then
      echo "${key} is not in SHA256SUMS. Once you trust the source, record the hash with --pin (signature verified: Team ID ${team})"; exit 1
    fi
    echo "$got  $key" >> "$SUMS"
    echo "   recorded hash $got"
  elif [[ "$got" != "$want" ]]; then
    echo "hash mismatch: $key expected ${want}, got $got"; exit 1
  else
    echo "   hash matches, signed by Amazon (${team})"
  fi
}

fetch mac_arm64 arm64
fetch mac x86_64

echo "== Creating universal binary"
lipo -create -output "$TMP/session-manager-plugin" \
  "$TMP/arm64/sessionmanager-bundle/bin/session-manager-plugin" \
  "$TMP/x86_64/sessionmanager-bundle/bin/session-manager-plugin"
codesign --verify --strict "$TMP/session-manager-plugin"   # each architecture keeps its own original signature
install -m 0755 "$TMP/session-manager-plugin" "$DIR/session-manager-plugin"
for f in NOTICE LICENSE THIRD-PARTY; do
  install -m 0644 "$TMP/arm64/sessionmanager-bundle/$f" "$DIR/$f"
done
sort -o "$SUMS" "$SUMS"
echo "== Done: $DIR/session-manager-plugin ($(lipo -archs "$DIR/session-manager-plugin"), ${VERSION})"
