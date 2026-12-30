package rclonecmd

import "strings"

// envName is the name of an environment variable as buildEnv compares it:
// Windows takes no notice of capitals ("Path", "rclone_config").
func envName(name string) string { return strings.ToUpper(name) }

// systemVars are what Windows and rclone on it need to find the system, the
// user's profile and the temporary folder.
var systemVars = map[string]bool{"SYSTEMROOT": true, "USERPROFILE": true, "APPDATA": true,
	"LOCALAPPDATA": true, "TEMP": true, "TMP": true}
