#!/usr/bin/env bash
# Copyright (c) Tailscale Inc & contributors
# SPDX-License-Identifier: BSD-3-Clause
#
# Builds the anchras-node Linux packages (deb, rpm, tgz) for one GOARCH:
# the daemon (cmd/tailscaled) and the CLI (cmd/tailscale) from this tree,
# with the layout in anchras/packaging. Nothing is signed.
#
# Usage: anchras/build-linux-packages.sh <amd64|arm64> [out-dir]
set -euo pipefail

cd "$(dirname "$0")/.."
arch="${1:?usage: $0 <amd64|arm64> [out-dir]}"
out="${2:-dist/linux}"

eval "$(./build_dist.sh shellvars)"
# Package version: upstream's release plus the fork commit, so a qualified
# rebase or a new Anchras patch is a newer package.
pkgver="${VERSION_SHORT}+anchras.${VERSION_GIT_HASH:0:9}"

bin="$out/bin/$arch"
mkdir -p "$bin"
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" ./build_dist.sh -o "$bin/anchras-node" ./cmd/tailscaled
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" ./build_dist.sh -o "$bin/cli" ./cmd/tailscale

go run ./anchras/cmd/mkpkg -arch "$arch" -version "$pkgver" \
	-daemon "$bin/anchras-node" -cli "$bin/cli" -out "$out"
