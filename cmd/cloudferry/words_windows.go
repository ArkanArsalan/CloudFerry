package main

import "github.com/ArkanArsalan/CloudFerry/api"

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
)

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
