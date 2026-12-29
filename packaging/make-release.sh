#!/usr/bin/env bash
# Builds the ready-to-install download for a GitHub release:
#   dist/cloudferry-<version>-linux-x86_64.tar.gz  and  dist/SHA256SUMS
# It works on any distribution with GTK 4 and WebKitGTK 6.0 and carries its own
# rclone (from packaging/fetch-rclone.sh, run first).
# Usage: packaging/make-release.sh <version>   (for example 1.0.0-rc1)
# Run through `make release VERSION=<version>`.
set -euo pipefail
ver="${1:?usage: packaging/make-release.sh <version>}"
cd "$(dirname "$0")/.."

[ -x dist/rclone/rclone ] || { echo "dist/rclone/rclone is missing: run packaging/fetch-rclone.sh first" >&2; exit 1; }

name="cloudferry-$ver-linux-x86_64"
stage="dist/release/$name"
rm -rf "dist/release"
mkdir -p "$stage/bin" "$stage/lib/cloudferry" "$stage/app/build/bin" "$stage/scripts" "$stage/packaging/desktop" "$stage/licenses"

install -m 0755 bin/cloudferry "$stage/bin/"
install -m 0755 dist/rclone/rclone "$stage/lib/cloudferry/"
install -m 0644 dist/rclone/COPYING "$stage/licenses/rclone-COPYING"
install -m 0755 app/build/bin/cloudferry-app "$stage/app/build/bin/"
install -m 0644 app/build/appicon.svg "$stage/app/build/"
install -m 0644 packaging/desktop/cloudferry-app.desktop packaging/desktop/cloudferry-autostart.desktop "$stage/packaging/desktop/"
install -m 0755 scripts/install.sh scripts/uninstall.sh "$stage/scripts/"
install -m 0644 LICENSE README.md packaging/rpm/THIRD-PARTY-LICENSES.md "$stage/"

cat >"$stage/install.sh" <<'EOF'
#!/usr/bin/env bash
# Installs CloudFerry for your user. Options: ./install.sh --help
exec "$(dirname "$0")/scripts/install.sh" "$@"
EOF
cat >"$stage/uninstall.sh" <<'EOF'
#!/usr/bin/env bash
# Removes the CloudFerry programs, menu entry and service. Your files stay.
exec "$(dirname "$0")/scripts/uninstall.sh" "$@"
EOF
chmod 0755 "$stage/install.sh" "$stage/uninstall.sh"

tar -C dist/release --owner=0 --group=0 -czf "dist/$name.tar.gz" "$name"
(cd dist && sha256sum "$name.tar.gz" >SHA256SUMS)
echo "dist/$name.tar.gz"
