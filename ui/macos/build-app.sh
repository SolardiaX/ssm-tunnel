#!/bin/bash
# 组装 SSM Tunnel.app（设计文档 5.2「打包」）：
#   Contents/MacOS/SSMTunnel                界面
#   Contents/Helpers/ssmt                   core（Go）
#   Contents/Helpers/session-manager-plugin 随 app 打包的 plugin，保留 AWS 自己的签名
# 用法：ui/macos/build-app.sh [输出目录]   环境变量：BUNDLE_ID、VERSION、REPO_URL、UNIVERSAL=1
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
OUT=${1:-$ROOT/build}
BUNDLE_ID=${BUNDLE_ID:-org.ssm-tunnel.app}
VERSION=${VERSION:-$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)}
# 版本号（"关于"里显示）：打在 tag 上时是 tag（去掉 v）；tag 之后的开发构建用最近的 tag；没有 tag 时是 0.0.0。
# CFBundleVersion 用提交数（单调递增），commit 另外记一个键，不再和版本号重复。
SHORT_VERSION=$(sed -nE 's/^v?([0-9]+\.[0-9]+(\.[0-9]+)?).*/\1/p' <<<"$VERSION")
SHORT_VERSION=${SHORT_VERSION:-0.0.0}
BUILD_NUMBER=$(git -C "$ROOT" rev-list --count HEAD 2>/dev/null || echo 0)
COMMIT=$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)
[[ -n "$(git -C "$ROOT" status --porcelain 2>/dev/null)" ]] && COMMIT="$COMMIT-dirty"
# 项目主页（"关于"里的链接）：不写死，发布时由 CI 传入；为空时不显示链接。
REPO_URL=${REPO_URL:-}
export DEVELOPER_DIR=${DEVELOPER_DIR:-/Applications/Xcode.app/Contents/Developer}
APP="$OUT/SSM Tunnel.app"

echo "== core（Go）"
GOARGS=(-ldflags "-X ssm-tunnel/internal/cli.Version=$VERSION")
mkdir -p "$OUT"
# core 写剪贴板（4.11）用 cgo 调 NSPasteboard：交叉编译另一个架构时 Go 默认关掉 cgo，这里必须显式打开。
export CGO_ENABLED=1
if [[ "${UNIVERSAL:-}" == 1 ]]; then
  (cd "$ROOT" && GOARCH=arm64 CC="clang -arch arm64" go build "${GOARGS[@]}" -o "$OUT/.app-ssmt-arm64" ./cmd/ssmt \
              && GOARCH=amd64 CC="clang -arch x86_64" go build "${GOARGS[@]}" -o "$OUT/.app-ssmt-amd64" ./cmd/ssmt)
  lipo -create -output "$OUT/.app-ssmt" "$OUT/.app-ssmt-arm64" "$OUT/.app-ssmt-amd64" && rm "$OUT/.app-ssmt-arm64" "$OUT/.app-ssmt-amd64"
  SWIFTARCH=(--arch arm64 --arch x86_64)
else
  (cd "$ROOT" && go build "${GOARGS[@]}" -o "$OUT/.app-ssmt" ./cmd/ssmt)
  SWIFTARCH=()
fi

echo "== 界面（Swift）"
(cd "$ROOT/ui/macos" && swift build -c release ${SWIFTARCH[@]+"${SWIFTARCH[@]}"})
BIN=$(cd "$ROOT/ui/macos" && swift build -c release ${SWIFTARCH[@]+"${SWIFTARCH[@]}"} --show-bin-path)

echo "== 组装 $APP"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Resources/session-manager-plugin"
cp "$BIN/SSMTunnel" "$APP/Contents/MacOS/SSMTunnel"
# 图标由 tools/gen-icon.swift 生成后提交在仓库里；改图案时重新生成。
cp "$ROOT/ui/macos/Resources/AppIcon.icns" "$APP/Contents/Resources/AppIcon.icns"
# 用临时文件名编译再移进 app 包，不动 make build 产出的命令行版 build/ssmt。
mv "$OUT/.app-ssmt" "$APP/Contents/Helpers/ssmt"

PLUGIN="$ROOT/third_party/session-manager-plugin/session-manager-plugin"
if [[ ! -x "$PLUGIN" && "${FETCH_PLUGIN:-1}" == 1 ]]; then
  echo "== 下载锁定版本的 plugin"
  "$ROOT/tools/fetch-plugin.sh" || echo "注意：下载 plugin 失败"
fi
if [[ ! -x "$PLUGIN" ]]; then
  PLUGIN=$(command -v session-manager-plugin || true)
  [[ -n "$PLUGIN" ]] && echo "注意：third_party 里没有锁定版本的 plugin，开发构建先用本机安装的 $PLUGIN"
fi
if [[ -n "$PLUGIN" ]]; then
  cp "$(python3 -I -c 'import os,sys; print(os.path.realpath(sys.argv[1]))' "$PLUGIN")" "$APP/Contents/Helpers/session-manager-plugin"
  # 许可证文件放 Resources：Helpers 只能放可执行代码，放了普通文件会破坏签名的封装。
  for f in NOTICE LICENSE THIRD-PARTY; do
    [[ -f "$(dirname "$PLUGIN")/$f" ]] && cp "$(dirname "$PLUGIN")/$f" "$APP/Contents/Resources/session-manager-plugin/$f" || true
  done
else
  echo "注意：找不到 session-manager-plugin，app 启动后会在菜单顶部提示"
fi

cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>$BUNDLE_ID</string>
  <key>CFBundleName</key><string>SSM Tunnel</string>
  <key>CFBundleDisplayName</key><string>SSM Tunnel</string>
  <key>CFBundleIconFile</key><string>AppIcon</string>
  <key>CFBundleExecutable</key><string>SSMTunnel</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$SHORT_VERSION</string>
  <key>CFBundleVersion</key><string>$BUILD_NUMBER</string>
  <key>SSMTVersion</key><string>$VERSION</string>
  <key>SSMTCommit</key><string>$COMMIT</string>
  <key>SSMTRepoURL</key><string>$REPO_URL</string>
  <key>NSHumanReadableCopyright</key><string>© ssm-tunnel contributors</string>
  <key>LSMinimumSystemVersion</key><string>13.0</string>
  <key>LSUIElement</key><true/>
  <key>CFBundleDevelopmentRegion</key><string>zh_CN</string>
</dict>
</plist>
PLIST

echo "== 签名（ad-hoc；正式分发要换成 Developer ID 并公证）"
codesign --force --sign - --options runtime "$APP/Contents/Helpers/ssmt"
codesign --force --sign - --options runtime "$APP"
codesign --verify --strict --deep "$APP"   # 失败时 set -e 让脚本直接退出
echo "签名校验通过"
echo "$APP"
