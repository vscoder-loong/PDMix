#!/bin/bash
# 把 dist/PDMix.app 打包成可分发的 dmg 安装包
#
# 用法:
#   tools/build.sh && tools/package-dmg.sh          # 本机架构
#   tools/build.sh --universal && tools/package-dmg.sh
#
# 正式分发（需要 Apple Developer ID）:
#   SIGN_IDENTITY="Developer ID Application: Your Name (TEAMID)" \
#   NOTARY_PROFILE="notary-profile" \
#   tools/package-dmg.sh
set -euo pipefail
cd "$(dirname "$0")/.."

APP_NAME="PDMix"
APP="dist/${APP_NAME}.app"
PLIST="resources/macos/Info.plist"
STAGE="build/dmg-stage"

if [[ ! -d "$APP" ]]; then
    printf '未找到 %s，请先运行 tools/build.sh\n' "$APP" >&2
    exit 1
fi

VERSION=$(/usr/libexec/PlistBuddy -c "Print :CFBundleShortVersionString" "$PLIST" 2>/dev/null || echo "1.0")
DMG="dist/${APP_NAME}-${VERSION}.dmg"

# --- 1. 正式签名（可选，ad-hoc 签名不需要这一步）---
if [[ -n "${SIGN_IDENTITY:-}" ]]; then
    printf '使用证书签名: %s\n' "$SIGN_IDENTITY"
    codesign --force --options runtime --timestamp \
        --sign "$SIGN_IDENTITY" "$APP"
    codesign --verify --deep --strict --verbose=2 "$APP"
fi

# --- 2. 准备 dmg 内容：app + 指向 /Applications 的快捷方式 ---
rm -rf "$STAGE"
mkdir -p "$STAGE"
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"

# --- 3. 生成压缩只读镜像 ---
# macOS 26+ 的 diskutil 已接管该功能，hdiutil create 被标记为弃用
rm -f "$DMG"
if diskutil image create from --help >/dev/null 2>&1; then
    diskutil image create from \
        --volumeName "$APP_NAME" \
        --format UDZO \
        "$STAGE" "$DMG" >/dev/null
else
    hdiutil create \
        -volname "$APP_NAME" \
        -srcfolder "$STAGE" \
        -ov -format UDZO -fs HFS+ \
        "$DMG" >/dev/null
fi

# --- 4. 签名 dmg 并公证（可选）---
if [[ -n "${SIGN_IDENTITY:-}" ]]; then
    codesign --force --sign "$SIGN_IDENTITY" --timestamp "$DMG"
    if [[ -n "${NOTARY_PROFILE:-}" ]]; then
        printf '提交公证，请稍候...\n'
        xcrun notarytool submit "$DMG" --keychain-profile "$NOTARY_PROFILE" --wait
        xcrun stapler staple "$DMG"
    fi
fi

rm -rf "$STAGE"
printf '已生成: %s\n' "$PWD/$DMG"
printf '大小: %s\n' "$(du -h "$DMG" | cut -f1)"
