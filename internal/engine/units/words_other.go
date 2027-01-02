//go:build !windows

package units

// HomeName is how a message names a folder of the home folder.
func HomeName(folder string) string { return "~/" + folder }
