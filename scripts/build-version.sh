#!/bin/sh
# Increment the internal build counter and print the resulting version.
# The first number is 1.0.60 (so the first generated build is 1.0.61).
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
file=${MULEZ_BUILD_FILE:-"$root/.build-version"}
build=60
if [ -f "$file" ]; then
  value=$(tr -d '[:space:]' < "$file" || true)
  case "$value" in
    1.0.*) build=${value##*.} ;;
  esac
  case "$build" in
    ''|*[!0-9]*) build=60 ;;
  esac
fi
next=$((build + 1))
printf '1.0.%s\n' "$next" > "$file"
printf '1.0.%s\n' "$next"
