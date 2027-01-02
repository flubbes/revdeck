#!/usr/bin/env bash
# Prints the licenses of everything that is compiled into the program: Blood with its packages, and
# AWS-LC. Needs the packages of `blood pkg fetch`.
set -euo pipefail
cd "$(dirname "$0")/.."

section() { # NAME FILE...
  printf '%s\n%s\n' "================================================================================" "$1"
  shift
  for file; do
    printf '%s\n\n' "--------------------------------------------------------------------------------"
    cat "$file"
    echo
  done
}

# A package from elsewhere would need its own license here.
if grep 'url: ' package.lock | grep -v '"https://github.com/anomalyco/blood.git"' >&2; then
  echo "unknown license" >&2
  exit 1
fi
blood=$(dirname "$(realpath "$(command -v blood)")")
awslc=$(find "${XDG_CACHE_HOME:-$HOME/.cache}/blood/v1/pkgs/native" -path '*/licenses/LICENSE.aws-lc' | head -n 1)
test -n "$awslc"

echo "Revdeck release binaries include the following third-party software."
echo
section "Blood and its packages" "$blood/LICENSE" "$blood/THIRD-PARTY-NOTICES.md" "$blood/UNICODE-LICENSE.txt"
section "AWS-LC" "$(dirname "$awslc")"/*
