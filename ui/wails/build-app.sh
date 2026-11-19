#!/bin/bash
# 组装 Wails 原型的 app 包（结构和 ui/macos/build-app.sh 相同）：
#   Contents/MacOS/SSMTunnelWails          界面（Wails v3）
#   Contents/Helpers/ssmt                  core（Go）
#   Contents/Helpers/session-manager-plugin 保留 AWS 自己的签名
# 不用 wails3 的签名命令：它用 codesign --deep，会把 plugin 重签成我们的身份。
# 用法：ui/wails/build-app.sh [输出目录]
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
OUT=${1:-$ROOT/build}
APP="$OUT/SSM Tunnel (Wails).app"
VERSION=${VERSION:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}
export CGO_ENABLED=1 MACOSX_DEPLOYMENT_TARGET=13.0
export CGO_CFLAGS=-mmacosx-version-min=13.0 CGO_LDFLAGS=-mmacosx-version-min=13.0

rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Resources/session-manager-plugin"
echo "== 界面（Wails）"
(cd "$ROOT/ui/wails" && go build -tags production -trimpath -ldflags "-s -w" -o "$APP/Contents/MacOS/SSMTunnelWails" .)
echo "== core"
(cd "$ROOT" && go build -trimpath -ldflags "-X ssm-tunnel/internal/cli.Version=$VERSION" -o "$APP/Contents/Helpers/ssmt" ./cmd/ssmt)

PLUGIN="$ROOT/third_party/session-manager-plugin/session-manager-plugin"
[[ -x "$PLUGIN" ]] || "$ROOT/tools/fetch-plugin.sh"
cp "$PLUGIN" "$APP/Contents/Helpers/session-manager-plugin"
for f in NOTICE LICENSE THIRD-PARTY; do
  [[ -f "$(dirname "$PLUGIN")/$f" ]] && cp "$(dirname "$PLUGIN")/$f" "$APP/Contents/Resources/session-manager-plugin/" || true
done
cp "$ROOT/ui/macos/Resources/AppIcon.icns" "$APP/Contents/Resources/AppIcon.icns"

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>io.github.solardiax.ssm-tunnel.wails</string>
  <key>CFBundleName</key><string>SSM Tunnel (Wails)</string>
  <key>CFBundleExecutable</key><string>SSMTunnelWails</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$VERSION</string>
  <key>CFBundleVersion</key><string>$VERSION</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>LSUIElement</key><true/>
</dict>
</plist>
PLIST

echo "== 签名（ad-hoc；不用 --deep，plugin 保留 Amazon 的签名）"
codesign --force --sign - --options runtime "$APP/Contents/Helpers/ssmt"
codesign --force --sign - --options runtime "$APP/Contents/MacOS/SSMTunnelWails"
codesign --force --sign - --options runtime "$APP"
codesign --verify --strict --deep "$APP"
TEAM=$(codesign -dvv "$APP/Contents/Helpers/session-manager-plugin" 2>&1 | sed -n 's/^TeamIdentifier=//p')
[[ "$TEAM" == 94KV3E626L ]] || { echo "plugin 的签名被改了：TeamIdentifier=${TEAM}"; exit 1; }
echo "plugin 签名完好（TeamIdentifier=${TEAM}）"
echo "$APP"
