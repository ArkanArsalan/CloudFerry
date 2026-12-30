//go:build !windows

package rclonecmd

// KeyUnavailableMessage is the reason shown for a config whose key cannot be read.
const KeyUnavailableMessage = "CloudFerry's rclone config is encrypted and its key could not be read: unlock your keyring (log in to the desktop session or unlock the Secret Service), then it continues by itself. Nothing was changed or deleted"

// KeyMissingMessage is the reason shown when the key of the config was removed from a working keyring.
const KeyMissingMessage = "CloudFerry's saved sign-in can no longer be opened because its key was removed from your keyring. Sign in again to continue. Nothing was changed or deleted"
