#!/usr/bin/env bash
# Removes what scripts/install.sh installed. Never touches your synced folders.
set -euo pipefail

usage() {
	cat <<'USAGE'
Usage: scripts/uninstall.sh [options]

Stops the background service and removes the programs, menu entry, icon and the
Nautilus extension that scripts/install.sh installed. Your synced files, settings
and trash stay.

  --purge-settings   also delete CloudFerry's settings, state and TRASH (asks first).
                     The synced folders themselves are never deleted.
  --dry-run          show what would be done; change nothing
  -h, --help         show this help
USAGE
}

PURGE=0 DRY=0
for a in "$@"; do
	case "$a" in
	--purge-settings) PURGE=1 ;;
	--dry-run) DRY=1 ;;
	-h | --help) usage; exit 0 ;;
	*) echo "Unknown option: $a" >&2; usage >&2; exit 2 ;;
	esac
done

say() { printf '%s\n' "$*"; }
die() { printf 'Error: %s\n' "$*" >&2; exit 1; }
run() { if [ "$DRY" = 1 ]; then say "[dry-run] $*"; else "$@"; fi; }

[ "$(id -u)" -ne 0 ] || die "do not run this as root."

BIN="$HOME/.local/bin"
DATA="${XDG_DATA_HOME:-$HOME/.local/share}"
CONF="${XDG_CONFIG_HOME:-$HOME/.config}"
STATE="${XDG_STATE_HOME:-$HOME/.local/state}"
# The autostart entry's folder: a relative XDG_CONFIG_HOME is ignored, as CloudFerry does.
case "${XDG_CONFIG_HOME:-}" in /*) AUTOSTART="$XDG_CONFIG_HOME/autostart" ;; *) AUTOSTART="$HOME/.config/autostart" ;; esac

if [ -x "$BIN/cloudferry" ]; then
	say "Stopping the service and removing the Nautilus extension..."
	run "$BIN/cloudferry" service uninstall || say "(service uninstall reported a problem; continuing)"
	run "$BIN/cloudferry" integration uninstall || say "(integration uninstall reported a problem; continuing)"
else
	say "$BIN/cloudferry not found; skipping service and Nautilus clean-up."
fi

say "Removing programs, menu entry, autostart entry and icon..."
run rm -f "$BIN/cloudferry" "$BIN/cloudferry-app" \
	"$DATA/applications/cloudferry-app.desktop" \
	"$AUTOSTART/io.github.arkanarsalan.cloudferry.desktop" \
	"$DATA/icons/hicolor/scalable/apps/cloudferry.svg"
# The rclone that came with a release download (only CloudFerry's own copy).
run rm -f "$HOME/.local/lib/cloudferry/rclone"
[ "$DRY" = 1 ] || rmdir "$HOME/.local/lib/cloudferry" 2>/dev/null || true
if [ "$DRY" != 1 ]; then
	if command -v update-desktop-database >/dev/null; then update-desktop-database "$DATA/applications" 2>/dev/null || true; fi
	if command -v gtk-update-icon-cache >/dev/null; then gtk-update-icon-cache -q -t "$DATA/icons/hicolor" 2>/dev/null || true; fi
fi

if [ "$PURGE" = 1 ]; then
	dirs=("$CONF/cloudferry" "$STATE/cloudferry" "$DATA/cloudferry" "$DATA/cloudferry-app")
	say ""
	say "--purge-settings will delete these folders (if they exist):"
	for d in "${dirs[@]}"; do if [ -e "$d" ]; then say "  $d"; fi; done
	say "This includes CloudFerry's trash ($DATA/cloudferry/trash): the only copy of files"
	say "that sync removed on this computer. Your synced folders are NOT touched."
	if [ "$DRY" = 1 ]; then
		say "[dry-run] would ask for confirmation"
	else
		[ -t 0 ] || die "--purge-settings needs a terminal to ask for confirmation."
		read -r -p 'Type "delete" to continue: ' ans
		if [ "$ans" = delete ]; then
			for d in "${dirs[@]}"; do rm -rf -- "$d"; done
			if command -v secret-tool >/dev/null && command -v sha256sum >/dev/null; then
				# Only the key of THIS config file (same name as rclonecmd.KeyNameFor): other
				# installs on this desktop keep theirs.
				conf_hash=$(printf '%s' "${CONF%/}/cloudferry/rclone.conf" | sha256sum | cut -c1-16)
				secret-tool clear application cloudferry kind "rclone-config-key-$conf_hash" 2>/dev/null || true
			fi
			say "Settings, state, trash and this install's keyring entry are deleted."
			say "The old shared entry (older versions) is not touched; to remove it by hand:"
			say "  secret-tool clear application cloudferry kind rclone-config-key"
		else
			say "Cancelled; settings were kept."
		fi
	fi
else
	say "Kept: settings ($CONF/cloudferry), state, trash and your synced files."
fi
say "Done."
