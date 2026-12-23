#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

sdk=$(xcrun --sdk macosx --show-sdk-path)
export SDKROOT="$sdk"
export MACOSX_DEPLOYMENT_TARGET=14.0
export GOCACHE="${GOCACHE:-$PWD/build/go-cache}"
export CGO_ENABLED=1
export GOOS=darwin
export CC="$(xcrun -f clang)"

bin=build/PDMix
app="dist/PDMix.app"
resources=resources/macos
mkdir -p "$bin" "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$resources/Info.plist" "$app/Contents/Info.plist"

case "${1:-}" in
    --universal) platforms=(arm64 amd64) ;;
    "") case "$(uname -m)" in
        arm64) platforms=(arm64) ;;
        x86_64) platforms=(amd64) ;;
        *) printf '%s\n' "Unsupported Mac architecture" >&2; exit 1 ;;
    esac ;;
    *) printf '%s\n' "Usage: tools/build.sh [--universal]" >&2; exit 1 ;;
esac

executables=()
cli_executables=()
for platform in "${platforms[@]}"; do
    arch="$platform"
    if [[ "$platform" == amd64 ]]; then arch=x86_64; fi
    mkdir -p "$bin/$platform"
    GOARCH="$platform" CGO_CFLAGS="-arch $arch -isysroot $sdk" CGO_LDFLAGS="-arch $arch -isysroot $sdk" \
        go build -trimpath -buildmode=c-archive -o "$bin/$platform/libengine.a" ./cmd/bridge
    "$CC" -arch "$arch" -isysroot "$sdk" -mmacosx-version-min=14.0 -O2 -fobjc-arc \
        -Wall -Wextra -Wno-unused-parameter -I"$bin/$platform" macos/*.m "$bin/$platform/libengine.a" \
        -framework AppKit -framework UniformTypeIdentifiers -framework QuartzCore \
        -framework CoreGraphics -framework CoreFoundation -framework Security -lsqlite3 \
        -o "$bin/$platform/PDMix"
    executables+=("$bin/$platform/PDMix")
    GOARCH="$platform" CGO_CFLAGS="-arch $arch -isysroot $sdk" CGO_LDFLAGS="-arch $arch -isysroot $sdk" \
        go build -trimpath -o "$bin/$platform/pdmixctl" ./cmd/pdmixctl
    cli_executables+=("$bin/$platform/pdmixctl")
done

if [[ -L dist/pdmixctl ]]; then
    rm dist/pdmixctl
fi
if [[ ${#executables[@]} -gt 1 ]]; then
    xcrun lipo -create "${executables[@]}" -output "$app/Contents/MacOS/PDMix"
    xcrun lipo -create "${cli_executables[@]}" -output dist/pdmixctl
else
    cp "${executables[0]}" "$app/Contents/MacOS/PDMix"
    cp "${cli_executables[0]}" dist/pdmixctl
fi

if [[ -f "$resources/AppIcon.icns" ]]; then
    cp "$resources/AppIcon.icns" "$app/Contents/Resources/AppIcon.icns"
fi
codesign --force --sign - "$app"
codesign --force --sign - dist/pdmixctl
printf '%s\n' "$PWD/$app"
