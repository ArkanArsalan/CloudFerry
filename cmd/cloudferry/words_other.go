//go:build !windows

package main

import (
	"fmt"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Texts that name parts of the system; words_windows.go has the Windows ones.
const (
	usageService = `  service install|uninstall|refresh|status
                                   run in the background (systemd user service)`

	serviceUsageText = `Usage: cloudferry service <install|uninstall|refresh|status>

  install     write and start the systemd user service "cloudferry.service"
  uninstall   stop and remove it
  refresh     rewrite its unit file after an update; start and enable nothing
  status      show whether it is enabled and running

Logs: journalctl --user -u cloudferry -f
`

	textLinkFirst      = `Warning: no pair is linked yet, so nothing is synced. Run "cloudferry link <pair>", then "systemctl --user restart cloudferry".`
	textLogs           = "See the logs with: journalctl --user -u cloudferry -f\n"
	textUninstalled    = "The CloudFerry service is stopped and removed. Your files and config are untouched."
	textRefreshNothing = "Nothing to do: there is no cloudferry.service unit written by CloudFerry; any other unit file is left as it is."
	textStopToEmpty    = "cloudferry trash empty: stop cloudferry first (systemctl --user stop cloudferry, or Ctrl-C) \u2014 emptying the trash during a sync could remove files being moved there right now"

	textEncrypted        = "rclone config: encrypted (key in the Secret Service)"
	textNotEncrypted     = "rclone config: not encrypted (no keyring); it is a private 0600 file"
	textKeyStored        = "key: stored in the Secret Service and readable"
	textKeyMissing       = "key: missing although the keyring works; sign in again"
	textKeyLocked        = "key: the Secret Service is not usable; unlock your keyring"
	textKeyUnknown       = "key: cannot check the Secret Service"
	textCannotOpenConfig = "cannot open CloudFerry's encrypted rclone config (is the keyring unlocked?)"

	unlockThenCheck   = "Unlock your keyring, then check again"
	keyMissingText    = "CloudFerry's saved sign-in can no longer be opened because its key was removed from your keyring; sign in again. Nothing was changed."
	keyringLockedText = "your keyring is locked: unlock it (log in to the desktop session or unlock the Secret Service), then try again. Nothing was changed."

	logKeyNotCopied = "could not copy the rclone config key to its own keyring entry; the old entry keeps working"
	logNotEncrypted = "the rclone config is not encrypted (no keyring): it stays a private 0600 file"
	logKeyMissing   = "the key of the rclone config is missing from the keyring: the config was put aside"

	unmanagedNote = "Applies when CloudFerry runs as the background service"

	textAtLogin     = "at login"
	usageHomeFolder = "~/<folder>" // units.HomeName in the help
	usageDocuments  = "~/Documents"
	usageConfigFile = "~/.config/cloudferry/config.toml"

	exampleLocal   = `"~/Fedora Link"` // in the example config, as TOML
	textRestartRun = `restart "cloudferry run"`
	restartHow     = "" // follows "restart CloudFerry"
)

func textMakeFolder(path string) string { return "for example \"mkdir -p " + path + "\"" }

func textSignInAgain(pair string) string {
	return fmt.Sprintf("Open CloudFerry and choose \"Sign in again\" (or run \"cloudferry login %s\").", pair)
}

func textSetUpHome(pair string) string {
	return fmt.Sprintf("start CloudFerry (cloudferry run) and switch folders on with \"cloudferry folders home on %s <folder>\"", pair)
}

func textUseHomeFolders(pair string) string {
	return "use `cloudferry folders home on " + pair + " <folder>`"
}

// textLinkCompares leads from a damaged state file to what a new link does.
func textLinkCompares(pair string) string {
	return "run \"cloudferry link " + pair + "\": the link compares"
}

func textLinkFromApp(pair string) string { return "run cloudferry link " + pair }

func textConfirmDeletes(pair string) string {
	return "run `cloudferry sync --confirm-deletes " + pair + "`"
}

func textSeeStatus(pair string) string { return "See `cloudferry status " + pair + "`" }

func textRenewSignIn(pair string) string { return "Run `cloudferry login " + pair + "` to renew it" }

func keyringLocked() error { return fmt.Errorf("%w: %s", api.ErrKeyringLocked, keyringLockedText) }

func textInstalled(exe string) string {
	return "CloudFerry now runs as the systemd user service cloudferry.service (" + exe + " run).\nIt starts at login and restarts if it fails.\n"
}

func textRefreshed(exe string) string {
	return "Updated the unit file of cloudferry.service (" + exe + " run)."
}

// "cloudferry integration": the Nautilus extension.
const (
	integrationUsageText = `Usage: cloudferry integration <install|uninstall|status>

  install     add sync status emblems, a "Sync status" column and right-click actions to Nautilus
  uninstall   remove them (only files CloudFerry wrote)
  status      show whether the Nautilus extension is installed and up to date
`

	usageIntegration         = "Nautilus emblems, column and right-click actions"
	textIntegrationName      = "Nautilus extension"
	textIntegrationInstalled = "The CloudFerry Nautilus extension is installed. Next:"
	textIntegrationNote      = "CloudFerry does not install packages or restart Nautilus for you."
	textIntegrationRemoved   = `Run "nautilus -q" and open Nautilus again to unload it.`
)

func textExtensionHost(present bool) string {
	if present {
		return "nautilus-python: present"
	}
	return "nautilus-python: not found (sudo dnf install nautilus-python)"
}

func integrationExt() (platform.FileManagerExt, error) { return embeddedExt(), nil }
