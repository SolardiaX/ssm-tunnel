#!/bin/bash
# 下载并校验随 app 打包的 session-manager-plugin（锁定版本，设计文档 5.2「打包」）。
#   版本：third_party/session-manager-plugin/VERSION（直接启动的参数格式只在这个版本上实测过，见 4.5）
#   校验：1) 下载包的 SHA-256 必须和 SHA256SUMS 一致；2) 二进制必须是 Amazon 的 Developer ID 签名
#         （Team ID 94KV3E626L）且 codesign 严格校验通过；3) 包里的 VERSION 必须一致
#   产物：third_party/session-manager-plugin/ 下的通用二进制（arm64 + x86_64）和 NOTICE、LICENSE、THIRD-PARTY
# 用法：tools/fetch-plugin.sh [--pin]
#   --pin：SHA256SUMS 里还没有这个版本时，校验签名通过后把哈希记下来（之后提交进仓库）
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

fetch() { # <arch 目录名> <本地名>
  local remote=$1 name=$2 zip="$TMP/$2.zip"
  echo "== 下载 $VERSION/$remote"
  curl -fsS --max-time 300 -o "$zip" "$BASE/$remote/sessionmanager-bundle.zip"
  local got; got=$(shasum -a 256 "$zip" | awk '{print $1}')
  local key="$VERSION/$remote/sessionmanager-bundle.zip"
  local want; want=$(awk -v k="$key" '$2 == k {print $1}' "$SUMS")
  mkdir -p "$TMP/$name"
  (cd "$TMP/$name" && unzip -q "$zip")
  local bundle="$TMP/$name/sessionmanager-bundle"
  [[ "$(tr -d '[:space:]' < "$bundle/VERSION")" == "$VERSION" ]] || { echo "包里的版本号不是 $VERSION"; exit 1; }
  local bin="$bundle/bin/session-manager-plugin"
  codesign --verify --strict "$bin"
  local team; team=$(codesign -dv "$bin" 2>&1 | awk -F= '/^TeamIdentifier=/{print $2}')
  [[ "$team" == "$TEAM_ID" ]] || { echo "签名者是 ${team}，不是 Amazon（${TEAM_ID}）"; exit 1; }
  if [[ -z "$want" ]]; then
    if [[ "$PIN" != "--pin" ]]; then
      echo "SHA256SUMS 里没有 ${key}。确认来源可信后用 --pin 记下哈希（签名已校验：Team ID ${team}）"; exit 1
    fi
    echo "$got  $key" >> "$SUMS"
    echo "   已记下哈希 $got"
  elif [[ "$got" != "$want" ]]; then
    echo "哈希不一致：$key 期望 ${want}，实际 $got"; exit 1
  else
    echo "   哈希一致，签名者 Amazon（${team}）"
  fi
}

fetch mac_arm64 arm64
fetch mac x86_64

echo "== 合成通用二进制"
lipo -create -output "$TMP/session-manager-plugin" \
  "$TMP/arm64/sessionmanager-bundle/bin/session-manager-plugin" \
  "$TMP/x86_64/sessionmanager-bundle/bin/session-manager-plugin"
codesign --verify --strict "$TMP/session-manager-plugin"   # 每个架构保留各自原有的签名
install -m 0755 "$TMP/session-manager-plugin" "$DIR/session-manager-plugin"
for f in NOTICE LICENSE THIRD-PARTY; do
  install -m 0644 "$TMP/arm64/sessionmanager-bundle/$f" "$DIR/$f"
done
sort -o "$SUMS" "$SUMS"
echo "== 完成：$DIR/session-manager-plugin（$(lipo -archs "$DIR/session-manager-plugin")，${VERSION}）"
