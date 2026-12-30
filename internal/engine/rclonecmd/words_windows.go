package rclonecmd

// KeyUnavailableMessage is the reason shown for a config whose key cannot be read.
// The app matches this text: cloud.ts isKeyringError, tested in cloud.test.ts.
const KeyUnavailableMessage = "CloudFerry's rclone config is encrypted and its key could not be read from Windows Credential Manager: sign in to Windows on this PC, then it continues by itself. Nothing was changed or deleted"

// KeyMissingMessage is the reason shown when the key of the config was removed from Credential Manager.
const KeyMissingMessage = "CloudFerry's saved sign-in can no longer be opened because its key was removed from Windows Credential Manager. Sign in again to continue. Nothing was changed or deleted"
