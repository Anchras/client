#!/usr/bin/env bash
# Copyright (c) Tailscale Inc & contributors
# SPDX-License-Identifier: BSD-3-Clause
#
# Builds AnchrasEngine.xcframework: the node engine (anchras/cmd/anchras-engine)
# as a universal (arm64 + x86_64) static library with its C header and Swift
# module map, for the Anchras Mac app's NEPacketTunnelProvider extension. It
# also links and runs the C and Swift smoke checks against what it built.
#
# Runs on macOS with Xcode (clang, lipo, xcodebuild, swiftc). Nothing is
# signed: the app signs the extension that links this library.
#
# Usage: anchras/build-macos-engine.sh [out-dir]   (default: dist/macos)
set -euo pipefail

cd "$(dirname "$0")/.."
out="${1:-dist/macos}"
min_macos="${MACOSX_DEPLOYMENT_TARGET:-14.0}" # desktop/macos/Package.swift: .macOS(.v14)
src=anchras/cmd/anchras-engine

rm -rf "$out"
mkdir -p "$out/headers"
cp "$src/include/AnchrasEngine.h" "$src/include/module.modulemap" "$out/headers/"

eval "$(./build_dist.sh shellvars)"

for arch in arm64 amd64; do
	carch="$arch"
	[ "$arch" = amd64 ] && carch=x86_64
	mkdir -p "$out/$arch"
	CGO_ENABLED=1 GOOS=darwin GOARCH="$arch" \
		CC="clang -arch $carch -mmacosx-version-min=$min_macos" \
		CGO_CFLAGS="-mmacosx-version-min=$min_macos" \
		CGO_LDFLAGS="-mmacosx-version-min=$min_macos" \
		./build_dist.sh -buildmode=c-archive -o "$out/$arch/libanchrasengine.a" "./$src"
	# The C smoke check, linked for this architecture. It runs natively, and
	# x86_64 also under Rosetta where that is installed; arm64 cannot run on
	# an Intel Mac.
	clang -arch "$carch" -mmacosx-version-min="$min_macos" -I "$out/headers" \
		"$src/testdata/smoke.c" "$out/$arch/libanchrasengine.a" \
		-framework CoreFoundation -framework Security -framework IOKit -lresolv \
		-o "$out/$arch/smoke"
	if [ "$carch" = "$(uname -m)" ] ||
		{ [ "$carch" = x86_64 ] && arch -x86_64 /usr/bin/true 2>/dev/null; }; then
		arch "-$carch" "$out/$arch/smoke"
	else
		echo "skipping the $carch smoke run: no way to run $carch here"
	fi
done

mkdir -p "$out/universal"
lipo -create "$out/arm64/libanchrasengine.a" "$out/amd64/libanchrasengine.a" \
	-output "$out/universal/libanchrasengine.a"
lipo -info "$out/universal/libanchrasengine.a"

# The Swift side: import the module as the extension will.
swiftc -target "$(uname -m)-apple-macos$min_macos" -I "$out/headers" \
	"$src/testdata/Smoke.swift" -L "$out/universal" -lanchrasengine \
	-o "$out/universal/smoke-swift"
"$out/universal/smoke-swift"

xcodebuild -create-xcframework \
	-library "$out/universal/libanchrasengine.a" -headers "$out/headers" \
	-output "$out/AnchrasEngine.xcframework"

name="AnchrasEngine-${VERSION_LONG}.xcframework.zip"
(cd "$out" && ditto -c -k --sequesterRsrc --keepParent AnchrasEngine.xcframework "$name")
(cd "$out" && shasum -a 256 "$name" > "$name.sha256" && cat "$name.sha256")
echo "built $out/$name"
