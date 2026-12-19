#!/usr/bin/env bash
# Prints the license texts of Go and every module compiled into the release
# binaries. Fails when a module ships no license file.
set -euo pipefail
cd "$(dirname "$0")/.."

notices() { # NAME DIR
  local files
  files=$(find "$2" -maxdepth 1 -type f \( -iname 'LICEN[CS]E*' -o -iname 'COPYING*' -o -iname 'NOTICE*' -o -iname 'PATENTS*' \) | LC_ALL=C sort)
  if ! grep -qiE '/(LICEN[CS]E|COPYING)' <<<"$files"; then
    echo "no license file for $1 in $2" >&2
    return 1
  fi
  printf '%s\n%s\n' "================================================================================" "$1"
  while IFS= read -r file; do
    printf '%s\n\n' "--------------------------------------------------------------------------------"
    cat "$file"
    echo
  done <<<"$files"
}

# Homebrew keeps Go's LICENSE next to GOROOT instead of inside it.
goroot=$(go env GOROOT)
[[ -f $goroot/LICENSE ]] || goroot=$(dirname "$goroot")

modules=$(for os in darwin linux; do
  GOOS=$os CGO_ENABLED=0 go list -deps \
    -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{"\t"}}{{.Dir}}{{end}}{{end}}' ./cmd/revdeck
done | LC_ALL=C sort -u)

echo "Revdeck release binaries include the following third-party software."
echo
notices "Go standard library and runtime $(go env GOVERSION)" "$goroot"
while IFS=$'\t' read -r name dir; do
  notices "$name" "$dir"
done <<<"$modules"
