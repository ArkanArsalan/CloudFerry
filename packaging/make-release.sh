#!/usr/bin/env bash
# Builds the ready-to-install download for a GitHub release:
#   dist/cloudferry-<version>-linux-x86_64.tar.gz  and  dist/SHA256SUMS
# Usage: packaging/make-release.sh <version>   (for example 1.0.0-rc1)
# Run through `make release VERSION=<version>`.
set -euo pipefail
ver="${1:?usage: packaging/make-release.sh <version>}"
cd "$(dirname "$0")/.."

name="cloudferry-$ver-linux-x86_64"
stage="dist/release/$name"
rm -rf "dist/release"
mkdir -p "$stage/bin" "$stage/app/build/bin" "$stage/scripts" "$stage/packaging/desktop"

install -m 0755 bin/cloudferry "$stage/bin/"
install -m 0755 app/build/bin/cloudferry-app "$stage/app/build/bin/"
install -m 0644 app/build/appicon.svg "$stage/app/build/"
install -m 0644 packaging/desktop/cloudferry-app.desktop "$stage/packaging/desktop/"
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
