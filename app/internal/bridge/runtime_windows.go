package bridge

import "path/filepath"

// RuntimeDir is the directory that holds the daemon socket. It copies the rule
// of internal/platform/windows (which this module does not vendor):
// $XDG_RUNTIME_DIR\cloudferry, else $XDG_STATE_HOME\cloudferry\run, else
// %LOCALAPPDATA%\CloudFerry\run. Without any of them it is "": the daemon does
// not start then either. Keep both in sync (docs/API.md).
func RuntimeDir(getenv func(string) string, _ string) string {
	if v := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(v) {
		return filepath.Join(v, "cloudferry")
	}
	if v := getenv("XDG_STATE_HOME"); filepath.IsAbs(v) {
		return filepath.Join(v, "cloudferry", "run")
	}
	if v := getenv("LOCALAPPDATA"); filepath.IsAbs(v) {
		return filepath.Join(v, "CloudFerry", "run")
	}
	return ""
}

// StateDir is where the app keeps its log files: the daemon's state folder,
// by the same rule as the daemon's; "" without one.
func StateDir(getenv func(string) string) string {
	if v := getenv("XDG_STATE_HOME"); filepath.IsAbs(v) {
		return filepath.Join(v, "cloudferry")
	}
	if v := getenv("LOCALAPPDATA"); filepath.IsAbs(v) {
		return filepath.Join(v, "CloudFerry", "state")
	}
	return ""
}
