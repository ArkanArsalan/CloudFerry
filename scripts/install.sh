#!/usr/bin/env bash
# Installs CloudFerry for the current user, from a source checkout or an unpacked
# release download (ready-built, no build tools needed). No sudo needed
# (except for --deps). Safe to run again. See docs/INSTALL.md.
set -euo pipefail

usage() {
	cat <<'USAGE'
Usage: scripts/install.sh [options]

Builds CloudFerry and installs it for your user (no root needed).

  --deps          install missing packages with sudo (dnf, apt, pacman or zypper;
                  shows the command first)
  --nautilus      also install the Nautilus emblems and right-click menu
  --no-nautilus   do not install them, and do not ask
  --no-service    do not set up and start the background service
  --skip-build    use the binaries already built in bin/ and app/build/bin/
  --dry-run       show what would be done; change nothing
  -h, --help      show this help

Installs to: ~/.local/bin (cloudferry, cloudferry-app), ~/.local/lib/cloudferry
(the rclone that comes with a release download), the app menu entry and icon
under ~/.local/share, the tray icon at login (~/.config/autostart) and the
per-user systemd service.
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
LIB="$HOME/.local/lib/cloudferry"
DATA="${XDG_DATA_HOME:-$HOME/.local/share}"
APPS="$DATA/applications"
ICONS="$DATA/icons/hicolor/scalable/apps"

# --- distro and required tools ---
# Package names per package manager: build tools, rclone, GTK 4 + WebKitGTK 6.0, nautilus-python.
PM="" GO_PKG="" NODE_PKGS="" RCLONE_PKG="" GUI_PKGS="" NP_PKG=""
if command -v dnf >/dev/null; then
	PM="sudo dnf install" GO_PKG=golang NODE_PKGS="nodejs npm" RCLONE_PKG=rclone GUI_PKGS="gtk4 webkitgtk6.0" NP_PKG=nautilus-python
elif command -v apt-get >/dev/null; then
	PM="sudo apt install" GO_PKG=golang-go NODE_PKGS="nodejs npm" RCLONE_PKG="" GUI_PKGS="libgtk-4-1 libwebkitgtk-6.0-4" NP_PKG=python3-nautilus
elif command -v pacman >/dev/null; then
	PM="sudo pacman -S --needed" GO_PKG=go NODE_PKGS="nodejs npm" RCLONE_PKG=rclone GUI_PKGS="gtk4 webkitgtk-6.0" NP_PKG=python-nautilus
elif command -v zypper >/dev/null; then
	PM="sudo zypper install" GO_PKG=go NODE_PKGS="nodejs npm" RCLONE_PKG=rclone GUI_PKGS="libgtk-4-1 libwebkitgtk-6_0-4" NP_PKG=python3-nautilus
fi

# A release download carries a tested rclone in lib/cloudferry/; then no system rclone is needed.
BUNDLED_RCLONE=0
[ -x lib/cloudferry/rclone ] && BUNDLED_RCLONE=1

has_lib() { { ldconfig -p 2>/dev/null || /sbin/ldconfig -p 2>/dev/null; } | grep -q "$1"; }

missing=()
if [ "$BUILD" = 1 ]; then
	command -v go >/dev/null || missing+=($GO_PKG)
	command -v node >/dev/null || missing+=($NODE_PKGS)
fi
if [ "$BUNDLED_RCLONE" = 0 ] && ! command -v rclone >/dev/null; then
	[ -n "$RCLONE_PKG" ] || die "rclone is missing. Install rclone 1.69 or newer from https://rclone.org/install/ (your distribution's package is too old), or use a release download, which includes it."
	missing+=($RCLONE_PKG)
fi
has_lib libgtk-4.so.1 && has_lib libwebkitgtk-6.0.so.4 || missing+=($GUI_PKGS)
if [ "${#missing[@]}" -gt 0 ]; then
	[ -n "$PM" ] || die "missing: rclone, GTK 4 or WebKitGTK 6.0. Install them with your package manager and run this again."
	cmd="$PM ${missing[*]}"
	if [ "$DEPS" = 1 ]; then
		say "Missing: ${missing[*]}. Running: $cmd"
		run $cmd
	elif [ "${CLOUDFERRY_UPDATE:-}" = 1 ]; then
		# The app shows the last line of a failed update, so it has to say it all.
		say "Missing: ${missing[*]}. Install them with: $cmd"
		[ "$DRY" = 1 ] || exit 1
	else
		say "Missing: ${missing[*]}"
		say "Install them with:  $cmd"
		say "(or run this script again with --deps)"
		[ "$DRY" = 1 ] || exit 1
	fi
fi
if [ "$BUNDLED_RCLONE" = 0 ] && command -v rclone >/dev/null; then
	rv="$(rclone version 2>/dev/null | sed -n '1s/[^0-9]*\([0-9][0-9]*\.[0-9][0-9]*\).*/\1/p')"
	if [ -n "$rv" ] && [ "$(printf '%s\n1.69\n' "$rv" | sort -V | head -n1)" != "1.69" ]; then
		die "rclone $rv is too old; CloudFerry needs 1.69 or newer (https://rclone.org/install/)."
	fi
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
run install -m 0755 app/build/bin/cloudferry-app "$BIN/cloudferry-app"
if [ "$BUNDLED_RCLONE" = 1 ]; then
	# cloudferry looks for ../lib/cloudferry/rclone next to itself before the PATH.
	run mkdir -p "$LIB"
	run install -m 0755 lib/cloudferry/rclone "$LIB/rclone"
fi
# The last of the programs: the app reads its version to tell whether an update is installed.
run install -m 0755 bin/cloudferry "$BIN/cloudferry"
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

# --- tray icon at login ---
# Written only when there is no entry yet (yours or the package's), and never on
# an update: an entry you removed stays removed. "service install" below sets it
# again together with the start-at-login setting. The text is the one the daemon
# writes (internal/platform/linux/autostart_linux.go).
ENTRY=io.github.arkanarsalan.cloudferry.desktop
AUTOSTART="${XDG_CONFIG_HOME:-}"
case "$AUTOSTART" in /*) ;; *) AUTOSTART="$HOME/.config" ;; esac
AUTOSTART="$AUTOSTART/autostart"

# Replaces the entry in one step, so that no partial file stays.
write_entry() {
	local exec_path try_path run_with tmp
	# Desktop Entry escaping: quote the Exec argument, then double the backslashes.
	exec_path="$(printf '%s' "$BIN/cloudferry-app" | sed -e 's/\\/\\\\\\\\/g' -e 's/["`$]/\\\\&/g' -e 's/%/%%/g')" || return 1
	try_path="$(printf '%s' "$BIN/cloudferry-app" | sed -e 's/\\/\\\\/g')" || return 1
	# A "%" path goes through env: the desktop cannot find it as the program.
	run_with=""
	case "$BIN" in *%*) run_with="env " ;; esac
	mkdir -p "$AUTOSTART" || return 1
	tmp="$(mktemp "$AUTOSTART/.cloudferry.XXXXXX")" || return 1
	if grep -v -e '^Exec=' -e '^TryExec=' packaging/desktop/cloudferry-autostart.desktop >"$tmp" &&
		printf 'Exec=%s"%s" --background\nTryExec=%s\n' "$run_with" "$exec_path" "$try_path" >>"$tmp" &&
		chmod 0644 "$tmp" && mv -f "$tmp" "$AUTOSTART/$ENTRY"; then
		return 0
	fi
	rm -f "$tmp"
	return 1
}

if [ "${CLOUDFERRY_UPDATE:-}" != 1 ] && [ ! -e "$AUTOSTART/$ENTRY" ] && [ ! -e "/etc/xdg/autostart/$ENTRY" ]; then
	if [ "$DRY" = 1 ]; then
		say "[dry-run] write $AUTOSTART/$ENTRY (Exec=$BIN/cloudferry-app --background)"
	else
		write_entry || say "Warning: could not write $AUTOSTART/$ENTRY; the tray icon will not start at login."
	fi
fi

# --- background service (the unit uses the path of the binary it is run from) ---
if [ "$SERVICE" = 1 ]; then
	say "Setting up the background service..."
	if [ "${CLOUDFERRY_UPDATE:-}" = 1 ]; then
		# An update keeps the start-at-login choice and starts nothing.
		run "$BIN/cloudferry" service refresh
	else
		run "$BIN/cloudferry" service install
	fi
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
		say "  ${PM:-install} ${NP_PKG:-nautilus-python}, then run this script again with --nautilus"
	fi
fi
if [ "$NAUTILUS" = yes ]; then
	[ "$have_np" = 1 ] || say "Warning: nautilus-python was not found (${PM:-install} ${NP_PKG:-nautilus-python}); installing the extension anyway."
	run "$BIN/cloudferry" integration install
	say "Restart Files once to load it:  nautilus -q"
fi

case ":$PATH:" in *":$BIN:"*) ;; *) say "Note: $BIN is not on your PATH. Add it to use the cloudferry command in a terminal." ;; esac
say ""
say "Done. Open \"CloudFerry\" from the app menu to connect iCloud."
