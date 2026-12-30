#!/bin/bash
# Builds build.nosync/Cahier.mcpb, the Cahier extension for Claude Desktop on a Mac: this manifest, the app's icon,
# and cahier itself for Apple silicon and Intel in one binary, which Claude Desktop runs as `cahier mcp`
# (mcpbridge.go). Opening the file in Finder installs it; Claude Desktop asks for Cahier's address and the access key.
# Run from anywhere: tools/mcpb/build.sh
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
out="$repo/build.nosync/mcpb"
rm -rf "$out" && mkdir -p "$out/server"
cd "$repo"
for arch in arm64 amd64; do
  CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags='-s -w' -o "$out/cahier-$arch" .
done
lipo -create -output "$out/server/cahier" "$out/cahier-arm64" "$out/cahier-amd64"
rm "$out/cahier-arm64" "$out/cahier-amd64"
codesign --force --sign - "$out/server/cahier" # ad hoc, as Go signs a single-architecture build
cp "$here/manifest.json" "$out/manifest.json"
cp web/static/icon-512.png "$out/icon.png"
rm -f "$repo/build.nosync/Cahier.mcpb"
(cd "$out" && zip -qrX "$repo/build.nosync/Cahier.mcpb" manifest.json icon.png server)
echo "build.nosync/Cahier.mcpb: $(wc -c <"$repo/build.nosync/Cahier.mcpb" | tr -d ' ') bytes"
