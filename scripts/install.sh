#!/usr/bin/env bash
# Installs CloudFerry for the current user, from a source checkout or an unpacked
# release download (ready-built, no build tools needed). No sudo needed
# (except for --deps). Safe to run again. See docs/INSTALL.md.
set -euo pipefail

usage() {
	cat <<'USAGE'
Usage: scripts/install.sh [options]

Builds CloudFerry and installs it for your user (no root needed).

  --deps          install missing packages with sudo dnf (shows the command first)
  --nautilus      also install the Nautilus emblems and right-click menu
  --no-nautilus   do not install them, and do not ask
  --no-service    do not set up and start the background service
  --skip-build    use the binaries already built in bin/ and app/build/bin/
  --dry-run       show what would be done; change nothing
  -h, --help      show this help

Installs to: ~/.local/bin (cloudferry, cloudferry-app), the app menu entry and icon
under ~/.local/share, and the per-user systemd service.
USAGE
}

DEPS=0 NAUTILUS=ask SERVICE=1 BUILD=1 DRY=0
for a in "$@"; do
	case "$a" in
	--deps) DEPS=1 ;;
	--nautilus) NAUTILUS=yes ;;
	--no-nautilus) NAUTILUS=no ;;
	--no-service) SERVICE=0 ;;
	--skip-build) BUILD=0 ;;
	--dry-run) DRY=1 ;;
	-h | --help) usage; exit 0 ;;
	*) echo "Unknown option: $a" >&2; usage >&2; exit 2 ;;
	esac
done

say() { printf '%s\n' "$*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
run() { if [ "$DRY" = 1 ]; then say "[dry-run] $*"; else "$@"; fi; }

[ "$(id -u)" -ne 0 ] || die "do not run this as root. It installs for your own user."

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
# A release download has the programs ready-built and no source: nothing to build.
if [ ! -f go.mod ] && [ -x bin/cloudferry ] && [ -x app/build/bin/cloudferry-app ]; then
	BUILD=0
fi
{ [ -f go.mod ] || [ "$BUILD" = 0 ]; } || die "run this from a CloudFerry source checkout or an unpacked release download."

BIN="$HOME/.local/bin"
DATA="${XDG_DATA_HOME:-$HOME/.local/share}"
APPS="$DATA/applications"
ICONS="$DATA/icons/hicolor/scalable/apps"

# --- Fedora and required tools ---
if [ -r /etc/os-release ] && ! grep -qiE '^ID(_LIKE)?=.*fedora' /etc/os-release; then
	say "Warning: this is not Fedora. CloudFerry is only tested on Fedora (GNOME)."
fi

missing=()
if [ "$BUILD" = 1 ]; then
	command -v go >/dev/null || missing+=(golang)
	command -v node >/dev/null || missing+=(nodejs)
	command -v npm >/dev/null || missing+=(npm)
fi
command -v rclone >/dev/null || missing+=(rclone)
if [ "${#missing[@]}" -gt 0 ]; then
	cmd="sudo dnf install ${missing[*]}"
	if [ "$DEPS" = 1 ]; then
		say "Missing: ${missing[*]}. Running: $cmd"
		run $cmd
	else
		say "Missing: ${missing[*]}"
		say "Install them with:  $cmd"
		say "(or run this script again with --deps)"
		[ "$DRY" = 1 ] || exit 1
	fi
fi
if command -v rclone >/dev/null; then
	rv="$(rclone version 2>/dev/null | sed -n '1s/[^0-9]*\([0-9][0-9]*\.[0-9][0-9]*\).*/\1/p')"
	if [ -n "$rv" ] && [ "$(printf '%s\n1.69\n' "$rv" | sort -V | head -n1)" != "1.69" ]; then
		die "rclone $rv is too old; CloudFerry needs 1.69 or newer."
	fi
fi
if [ ! -e /usr/lib64/libgtk-4.so.1 ] && [ ! -e /usr/lib/libgtk-4.so.1 ]; then
	say "Note: the app also needs GTK 4 and WebKitGTK 6.0:  sudo dnf install gtk4 webkitgtk6.0"
fi

# --- build ---
if [ "$BUILD" = 1 ]; then
	if command -v go >/dev/null; then
		PATH="$(go env GOPATH)/bin:$PATH"
		export PATH
	fi
	if ! command -v wails3 >/dev/null; then
		say "Installing the Wails build tool (make app-deps)..."
		run make app-deps
		[ "$DRY" = 1 ] || command -v wails3 >/dev/null || die "wails3 was installed but is not on PATH."
	fi
	say "Building (this takes a few minutes the first time)..."
	run make build app
fi
if [ "$DRY" != 1 ]; then
	[ -x bin/cloudferry ] || die "bin/cloudferry is missing; run without --skip-build."
	[ -x app/build/bin/cloudferry-app ] || die "app/build/bin/cloudferry-app is missing; run without --skip-build."
fi

# --- install files ---
say "Installing into $BIN and $DATA ..."
run mkdir -p "$BIN" "$APPS" "$ICONS"
run install -m 0755 bin/cloudferry "$BIN/cloudferry"
run install -m 0755 app/build/bin/cloudferry-app "$BIN/cloudferry-app"
run install -m 0644 app/build/appicon.svg "$ICONS/cloudferry.svg"
# The menu entry gets the full path, because the desktop may not have ~/.local/bin on its PATH.
if [ "$DRY" = 1 ]; then
	say "[dry-run] write $APPS/cloudferry-app.desktop (Exec=$BIN/cloudferry-app)"
else
	sed "s|^Exec=.*|Exec=$BIN/cloudferry-app|" packaging/desktop/cloudferry-app.desktop >"$APPS/cloudferry-app.desktop"
	chmod 0644 "$APPS/cloudferry-app.desktop"
	if command -v update-desktop-database >/dev/null; then update-desktop-database "$APPS" 2>/dev/null || true; fi
	if command -v gtk-update-icon-cache >/dev/null; then gtk-update-icon-cache -q -t "$DATA/icons/hicolor" 2>/dev/null || true; fi
fi

# --- background service (the unit uses the path of the binary it is run from) ---
if [ "$SERVICE" = 1 ]; then
	say "Setting up the background service..."
	run "$BIN/cloudferry" service install
else
	say "Skipped the background service (--no-service). Later: $BIN/cloudferry service install"
fi

# --- Nautilus ---
have_np=0
if python3 -c 'import gi; gi.require_version("Nautilus", "4.1")' >/dev/null 2>&1; then have_np=1; fi
if [ "$NAUTILUS" = ask ]; then
	if [ "$have_np" = 1 ] && [ -t 0 ] && [ "$DRY" != 1 ]; then
		read -r -p "Add emblems and a right-click menu to Files (Nautilus)? [y/N] " ans
		case "$ans" in y | Y | yes) NAUTILUS=yes ;; *) NAUTILUS=no ;; esac
	else
		NAUTILUS=no
		say "Nautilus integration skipped. For emblems and the right-click menu:"
		say "  sudo dnf install nautilus-python && scripts/install.sh --nautilus --skip-build"
	fi
fi
if [ "$NAUTILUS" = yes ]; then
	[ "$have_np" = 1 ] || say "Warning: nautilus-python was not found (sudo dnf install nautilus-python); installing the extension anyway."
	run "$BIN/cloudferry" integration install
	say "Restart Files once to load it:  nautilus -q"
fi

case ":$PATH:" in *":$BIN:"*) ;; *) say "Note: $BIN is not on your PATH. Add it to use the cloudferry command in a terminal." ;; esac
say ""
say "Done. Open \"CloudFerry\" from the app menu to connect iCloud."
