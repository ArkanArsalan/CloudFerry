#!/usr/bin/env bash
# Development run of the desktop app with its OWN daemon, so it can run next to the
# installed app and never touches your real folders or iCloud (see Makefile: app-dev).
# Everything lives in .dev-sandbox/ (HOME, config, data, socket). It starts empty:
# no folders are linked, so the app shows the first-run setup. Delete .dev-sandbox/
# to start over.
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
sb="$root/.dev-sandbox"
mkdir -p "$sb/home" "$sb/config" "$sb/state" "$sb/data" "$sb/run/cloudferry" "$root/bin"
chmod 700 "$sb/run" "$sb/run/cloudferry"

# Built with your normal environment, run with the sandbox one.
(cd "$root" && CGO_ENABLED=0 go build -o bin/cloudferry-dev ./cmd/cloudferry)

sock="$sb/run/cloudferry/daemon.sock"
rm -f "$sock"
env -i PATH="$PATH" HOME="$sb/home" XDG_CONFIG_HOME="$sb/config" XDG_STATE_HOME="$sb/state" \
  XDG_DATA_HOME="$sb/data" XDG_RUNTIME_DIR="$sb/run" "$root/bin/cloudferry-dev" run &
daemon=$!
mkdir -p "$root/app/frontend/dist" && touch "$root/app/frontend/dist/.keep"
(cd "$root/app/frontend" && exec npm run dev -- --port 9246 --strictPort) &
vite=$!
trap 'kill $daemon $vite 2>/dev/null || true' EXIT

for _ in $(seq 1 50); do [ -S "$sock" ] && break; sleep 0.2; done
[ -S "$sock" ] || { echo "sandbox daemon did not start" >&2; exit 1; }

cd "$root/app"
CLOUDFERRY_APP_DEV=1 CLOUDFERRY_APP_RUNTIME_DIR="$sb/run/cloudferry" \
  FRONTEND_DEVSERVER_URL=http://127.0.0.1:9246 CGO_ENABLED=0 go run -tags purego .
