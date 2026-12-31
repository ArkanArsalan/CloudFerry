//go:build !windows

package rclonecmd

// systemIgnores is empty: only Windows adds names to every filters file. The
// file must stay as it is elsewhere, or every linked pair would need a new link.
var systemIgnores []string
