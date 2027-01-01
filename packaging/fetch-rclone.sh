#!/usr/bin/env bash
# Downloads the rclone that ships inside the release packages (D-063) and checks it
# against rclone's published SHA256SUMS. Writes dist/rclone/rclone (rclone.exe for
# windows) and dist/rclone/COPYING.
# Usage: packaging/fetch-rclone.sh [version] [linux|windows]
# (default: the version CI tests with, for linux)
set -euo pipefail
ver="${1:-${CF_RCLONE_PIN:-1.75.2}}"
os="${2:-linux}"
case "$os" in
  linux) exe=rclone ;;
  windows) exe=rclone.exe ;;
  *) echo "unknown system: $os" >&2; exit 1 ;;
esac
cd "$(dirname "$0")/.."
out="dist/rclone"
zip="rclone-v$ver-$os-amd64.zip"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

curl -fsSL -o "$tmp/$zip" "https://downloads.rclone.org/v$ver/$zip"
curl -fsSL -o "$tmp/SHA256SUMS" "https://downloads.rclone.org/v$ver/SHA256SUMS"
want="$(awk -v f="$zip" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")"
[ -n "$want" ] || { echo "no checksum for $zip in SHA256SUMS" >&2; exit 1; }
echo "$want  $tmp/$zip" | sha256sum -c --quiet -

# Git for Windows has no unzip; 7-Zip is there on GitHub's machines.
if [ "$os" = windows ]; then
  (cd "$tmp" && 7z x -bd "$zip" >/dev/null)
else
  unzip -q "$tmp/$zip" -d "$tmp"
fi
rm -rf "$out" && mkdir -p "$out"
install -m 0755 "$tmp/rclone-v$ver-$os-amd64/$exe" "$out/$exe"
curl -fsSL -o "$out/COPYING" "https://raw.githubusercontent.com/rclone/rclone/v$ver/COPYING"
"$out/$exe" version | head -1
