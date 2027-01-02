package main

import (
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Texts that name parts of the system; words_other.go has the others.
const (
	usageService = `  service install|uninstall|refresh|status|stop
                                   start at sign-in to Windows; stop the daemon`

	serviceUsageText = `Usage: cloudferry service <install|uninstall|refresh|status|stop>

  install     start CloudFerry when you sign in to Windows
  uninstall   no longer start it at sign-in
  refresh     rewrite that entry after an update; switch nothing on
  status      show whether it starts at sign-in and whether it runs
  stop        stop the running daemon and wait until it has ended
`

	textLinkFirst      = `Warning: no pair is linked yet, so nothing is synced. Run "cloudferry link <pair>", then "cloudferry service stop", then open CloudFerry.`
	textLogs           = ""
	textUninstalled    = `CloudFerry no longer starts when you sign in to Windows; a running CloudFerry goes on until "cloudferry service stop". Your files and config are untouched.`
	textRefreshNothing = "Nothing to do: CloudFerry's start-at-sign-in entry is not there; any other entry is left as it is."
	textStopToEmpty    = `cloudferry trash empty: stop cloudferry first ("cloudferry service stop", or Ctrl-C) - emptying the trash during a sync could remove files being moved there right now`

	textEncrypted    = "rclone config: encrypted (key in Windows Credential Manager)"
	textNotEncrypted = "rclone config: not encrypted (no Windows Credential Manager); it is a private file"
	textKeyStored    = "key: stored in Windows Credential Manager and readable"
	textKeyMissing   = "key: missing from Windows Credential Manager; sign in again"
	textKeyLocked    = "key: Windows Credential Manager cannot be used; sign in to Windows on this PC"
	textKeyUnknown   = "key: cannot check Windows Credential Manager"
	// The app matches this text: cloud.ts isKeyringError, tested in cloud.test.ts.
	textCannotOpenConfig = "cannot open CloudFerry's encrypted rclone config (is its key in Windows Credential Manager?)"

	unlockThenCheck = "Sign in to Windows on this PC, then check again"
	// The app must not take this for a locked key: cloud.ts isKeyringError, tested in cloud.test.ts.
	keyMissingText = "CloudFerry's saved sign-in can no longer be opened because its key was removed from Windows Credential Manager; sign in again. Nothing was changed."
	// The app matches this text: cloud.ts isKeyringError, tested in cloud.test.ts.
	keyringLockedText = "Windows Credential Manager cannot be used: sign in to Windows on this PC, then try again. Nothing was changed."

	logKeyNotCopied = "could not copy the rclone config key to its own entry in Windows Credential Manager; the old entry keeps working"
	logNotEncrypted = "the rclone config is not encrypted (Windows Credential Manager cannot be used): it stays a private file"
	logKeyMissing   = "the key of the rclone config is missing from Windows Credential Manager: the config was put aside"

	unmanagedNote = "Applies when CloudFerry runs from its installed folder"

	textAtLogin     = "when you sign in"
	usageHomeFolder = `%USERPROFILE%\<folder>` // units.HomeName in the help
	usageDocuments  = `%USERPROFILE%\Documents`
	usageConfigFile = `%LOCALAPPDATA%\CloudFerry\config\config.toml`

	exampleLocal = `'~\Fedora Link'` // in the example config, as TOML: a backslash needs single quotes
	// restartHow follows "restart CloudFerry": opening the app again does not
	// restart the background program.
	restartHow     = " (sign out of Windows and in again)"
	textRestartRun = "restart CloudFerry" + restartHow
)

// What the app and the notifications say: their reader has no terminal open.

func textMakeFolder(string) string { return "for example in File Explorer" }

func textSignInAgain(string) string { return `Open CloudFerry and choose "Sign in again".` }

func textSetUpHome(string) string { return "open CloudFerry and switch folders on there" }

func textUseHomeFolders(string) string { return "switch its folders on in the CloudFerry app" }

// textLinkCompares leads from a damaged state file to what a new link does.
func textLinkCompares(pair string) string {
	return "type in PowerShell: " + engine.Program + " link " + pair + ". The link compares"
}

func textLinkFromApp(string) string { return "set it up in the CloudFerry app" }

func textConfirmDeletes(string) string { return "open CloudFerry to review and confirm it" }

func textSeeStatus(string) string { return "Open CloudFerry to see what to do" }

func textRenewSignIn(string) string { return "Open CloudFerry to see what to do" }

// lockedKey is api.ErrKeyringLocked without its words: Windows has no keyring,
// and the app shows Error() as it is.
type lockedKey struct{}

func (lockedKey) Error() string { return keyringLockedText }
func (lockedKey) Unwrap() error { return api.ErrKeyringLocked }

func keyringLocked() error { return lockedKey{} }

func textInstalled(string) string {
	return "CloudFerry now starts when you sign in to Windows. Open CloudFerry from the Start menu to run it now.\n"
}

func textRefreshed(string) string { return "Updated CloudFerry's start-at-sign-in entry." }

// "cloudferry integration": the entries of File Explorer's right-click menu.
const (
	integrationUsageText = `Usage: cloudferry integration <install|uninstall|status>

  install     add the CloudFerry right-click entries to File Explorer, in the synced folders
  uninstall   remove them (only entries CloudFerry wrote)
  status      show whether the entries are there and up to date
`

	usageIntegration         = "right-click entries in File Explorer"
	textIntegrationName      = "File Explorer menu"
	textIntegrationInstalled = "CloudFerry's right-click entries in File Explorer are set up. Next:"
	textIntegrationNote      = ""
	textIntegrationRemoved   = "File Explorer no longer shows them. CloudFerry adds them again when it starts or when the synced folders change."
)

// textExtensionHost: the menu needs nothing but File Explorer.
func textExtensionHost(bool) string { return "" }

// integrationExt is the synced folders of the config; none while there is no
// config yet.
func integrationExt() (platform.FileManagerExt, error) {
	env, _, err := platformEnv()
	if err != nil {
		return platform.FileManagerExt{}, err
	}
	cfg, err := config.LoadDaemon(filepath.Join(env.Dirs.Config, "config.toml"), env)
	if errors.Is(err, fs.ErrNotExist) {
		return platform.FileManagerExt{}, nil
	}
	if err != nil {
		return platform.FileManagerExt{}, err
	}
	folders, err := syncedFolders(&setup{env: env}, cfg.Pairs)
	return platform.FileManagerExt{Folders: folders}, err
}
