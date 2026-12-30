//go:build !windows

package bridge

import "path/filepath"

// RuntimeDir is the directory that holds the daemon socket. It copies the
// 10-line rule of internal/platform/linux (which an outside module cannot
// import): $XDG_RUNTIME_DIR/cloudferry, else <state>/run with
// state = $XDG_STATE_HOME/cloudferry or ~/.local/state/cloudferry.
// Keep both in sync (docs/API.md).
func RuntimeDir(getenv func(string) string, home string) string {
	const app = "cloudferry"
	if v := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(v) {
		return filepath.Join(v, app)
	}
	state := filepath.Join(home, ".local/state", app)
	if v := getenv("XDG_STATE_HOME"); filepath.IsAbs(v) {
		state = filepath.Join(v, app)
	}
	return filepath.Join(state, "run")
}
