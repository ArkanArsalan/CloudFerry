package config

import (
	"path/filepath"
	"regexp"
	"strings"
)

// The tests write local paths in the Unix form. On Windows these helpers turn
// them into paths of that system, so that every folder rule is tested there too.

// native is p as a path of this system: /home/u is C:\home\u.
func native(p string) string {
	if strings.HasPrefix(p, "/") {
		return "C:" + filepath.FromSlash(p)
	}
	return p
}

// A local path setting whose value starts with a slash.
var unixSetting = regexp.MustCompile(`((?:local|rclone_config)\s*=\s*["'])/`)

// nativeTOML is a config text with the local paths of this system.
func nativeTOML(s string) []byte { return []byte(unixSetting.ReplaceAllString(s, "${1}C:/")) }

// unix turns the paths of this system in s back into the Unix form.
func unix(s string) string { return strings.ReplaceAll(filepath.ToSlash(s), "C:/", "/") }

// canDenyRead reports whether a file mode can take read access away.
const canDenyRead = false
