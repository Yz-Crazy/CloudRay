#!/bin/bash
# 文件职责：用 macOS 原生工具构建指定架构的 CloudRay.app，并保留可执行权限打包。
set -euo pipefail
cd "$(dirname "$0")/../.."

arch=${1:?请指定 amd64 或 arm64}
tag=${2:-dev}
case "$arch" in
  amd64) macho_arch=x86_64 ;;
  arm64) macho_arch=arm64 ;;
  *) echo "不支持的 Mac 架构：$arch" >&2; exit 1 ;;
esac

# 附件保留标签原文，应用的版本字段只接受数字版本。
version=0.0.0
if [[ ! "$tag" =~ ^(dev|v[0-9A-Za-z._+-]+)$ ]]; then
  echo "无效的构建标签：$tag" >&2
  exit 1
elif [[ "$tag" =~ ^v([0-9]+\.[0-9]+\.[0-9]+)([-+].*)?$ ]]; then
  version=${BASH_REMATCH[1]}
fi

# 每次构建独立组装应用，避免混入其他架构或上一次的文件。
mkdir -p dist
stage=$(mktemp -d dist/package.XXXXXX)
trap 'rm -rf "$stage"' EXIT
app="$stage/CloudRay.app"
contents="$app/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources"

sdk_path=$(xcrun --sdk macosx --show-sdk-path)
SDKROOT="$sdk_path" CC=clang CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" \
  go build -trimpath -o "$contents/MacOS/CloudRay" .
lipo "$contents/MacOS/CloudRay" -verify_arch "$macho_arch"

# 用系统工具解包验证图标，避免文件头损坏但内嵌 PNG 仍能单独解码。
cp assets/icon.icns "$contents/Resources/CloudRay.icns"
iconutil -c iconset -o "$stage/CloudRay.iconset" "$contents/Resources/CloudRay.icns"

# 应用标识与 main.go 中的 Fyne 标识保持一致。
plist="$contents/Info.plist"
plutil -create xml1 "$plist"
plutil -insert CFBundleIdentifier -string io.cloudray.desktop "$plist"
plutil -insert CFBundleName -string CloudRay "$plist"
plutil -insert CFBundleExecutable -string CloudRay "$plist"
plutil -insert CFBundlePackageType -string APPL "$plist"
plutil -insert CFBundleIconFile -string CloudRay.icns "$plist"
plutil -insert CFBundleShortVersionString -string "$version" "$plist"
plutil -insert CFBundleVersion -string "$version" "$plist"
plutil -insert NSHighResolutionCapable -bool YES "$plist"
plutil -lint "$plist"

# 保留顶层 .app 目录，成功后再替换目标 ZIP。
archive="CloudRay-${tag}-macos-${arch}.zip"
ditto -c -k --keepParent --norsrc "$app" "$stage/$archive"
mv "$stage/$archive" "dist/$archive"
echo "已生成 dist/$archive"
