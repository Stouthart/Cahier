#!/bin/bash
# Writes web/static/licenses.txt, built into Cahier and served at /static/licenses.txt: the license of everything in
# it that isn't Cahier's own: Go, the Go modules it links, the editor's npm packages and the icons. Run it when one of
# them changes, after tools/editor/fetch.sh (the npm packages' licenses come from there). Run from anywhere.
set -euo pipefail
cd "$(dirname "$0")/.."
mods=build.nosync/editor/node_modules
out=web/static/licenses.txt

# licenses are the license and notice files in a package's folder, one a line: some have more than one, for what they
# hold of others.
licenses() { find "$1" -maxdepth 1 -type f \( -iname 'licen[cs]e*' -o -iname 'copying*' -o -iname 'notice*' \) | sort; }

section() { # name, its files, one a line
  [ -n "$2" ] || { echo "$1: no license file" >&2; exit 1; }
  printf '\n\n==== %s\n' "$1"
  while IFS= read -r f; do
    printf '\n' && cat "$f"
  done <<<"$2"
}

goroot=$(go env GOROOT)
{
  echo "Cahier is under the MIT License: see LICENSE in its source. It contains the software below, each under its own"
  echo "license, as follows."
  section "Go $(go env GOVERSION | sed 's/^go//')" "$(ls "$goroot/LICENSE" "$goroot/../LICENSE" 2>/dev/null | head -1)"
  go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . | sort -u |
    while read -r path version dir; do section "$path $version" "$(licenses "$dir")"; done
  grep -v '^#' tools/editor/packages.txt | while read -r name version _; do
    [ -n "$name" ] || continue
    [ -d "$mods/$name" ] || { echo "$name: not fetched; run tools/editor/fetch.sh" >&2; exit 1; }
    section "$name $version (npm)" "$(licenses "$mods/$name")"
  done
  section "Material Icons, Copyright Google LLC" tools/apache-2.0.txt
} >"$out.tmp"
mv "$out.tmp" "$out"
echo "$out: $(grep -c '^==== ' "$out") licenses"
