#!/bin/sh
# Builds dist/cloudferry-<version>.tar.gz: the committed tree (git archive HEAD)
# plus vendor/ for both Go modules and the pre-built frontend (app/frontend/dist),
# so an offline rpmbuild (COPR default) needs no network, no npm and no wails CLI.
# Usage: packaging/make-tarball.sh <version>
set -eu
ver=${1:?usage: make-tarball.sh <version>}
root=$(cd "$(dirname "$0")/.." && pwd)
name=cloudferry-$ver
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT

cd "$root"
git archive --prefix="$name/" HEAD | tar -x -C "$stage"
cd "$stage/$name"

# Go modules (the app module has its own go.mod and replaces the root one).
GOTOOLCHAIN=${GOTOOLCHAIN:-local} go mod vendor
(cd app && GOTOOLCHAIN=${GOTOOLCHAIN:-local} go mod vendor)

# Frontend: app/main.go embeds frontend/dist. Bindings are committed, so the
# wails CLI is not needed here.
(cd app/frontend && npm ci --no-audit --no-fund && npm run build)
rm -rf app/frontend/node_modules

mkdir -p "$root/dist"
tar -C "$stage" -czf "$root/dist/$name.tar.gz" "$name"
echo "dist/$name.tar.gz"
