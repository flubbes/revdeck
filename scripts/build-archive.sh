#!/usr/bin/env bash
# Builds the release archive for one platform, e.g. `scripts/build-archive.sh darwin amd64`. Linux archives
# have to be built on a machine of their own kind, both macOS ones on an ARM Mac.
set -euo pipefail
cd "$(dirname "$0")/.."

case "$1_$2" in
  darwin_arm64) target=arm64-apple-darwin ;;
  darwin_amd64) target=x86_64-apple-darwin ;;
  linux_arm64) target=aarch64-unknown-linux-gnu ;;
  linux_amd64) target=x86_64-unknown-linux-gnu ;;
  *) echo "usage: $0 darwin|linux amd64|arm64" >&2; exit 2 ;;
esac
version=$(sed -n 's/.*VERSION: str = "\(.*\)".*/\1/p' src/cli.blood)
test -n "$version"

# Blood's compact relocations need glibc 2.36. Without them 2.34 is enough, for example on Ubuntu 22.04.
export BLOOD_NO_RELR=1

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
# Without BLOOD_CPU the program needs the processor of the build machine. Not --frozen: `blood pkg fetch`
# only gets AWS-LC for this machine, so the other macOS build downloads its own, checked against its hash.
BLOOD_CPU=generic blood build --release --target "$target" -o "$stage/revdeck"
scripts/third-party-notices.sh > "$stage/THIRD_PARTY_NOTICES"
cp README.md CHANGELOG.md LICENSE "$stage"
mkdir -p dist
COPYFILE_DISABLE=1 tar -czf "dist/revdeck_${version}_$1_$2.tar.gz" -C "$stage" README.md CHANGELOG.md LICENSE THIRD_PARTY_NOTICES revdeck
