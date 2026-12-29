#!/bin/bash
# Fetches the editor's npm packages (packages.txt) into build.nosync/editor/node_modules, without npm: each tarball
# straight from the registry, checked against its sha512 before it's unpacked. Run from anywhere:
#   tools/editor/fetch.sh && (cd tools/editor && go run .)
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
mods="$here/../../build.nosync/editor/node_modules"
rm -rf "$mods" && mkdir -p "$mods"
tmp=$(mktemp -d) && trap 'rm -rf "$tmp"' EXIT
grep -v '^#' "$here/packages.txt" | while read -r name version integrity; do
  [ -n "$name" ] || continue
  base=${name##*/}
  curl -fsSL -o "$tmp/$base.tgz" "https://registry.npmjs.org/$name/-/$base-$version.tgz"
  got="sha512-$(openssl dgst -sha512 -binary "$tmp/$base.tgz" | base64 | tr -d '\n')"
  if [ "$got" != "$integrity" ]; then echo "$name $version: checksum doesn't match" >&2; exit 1; fi
  mkdir -p "$mods/$name"
  tar -xzf "$tmp/$base.tgz" -C "$mods/$name" --strip-components 1
  echo "$name $version"
done
