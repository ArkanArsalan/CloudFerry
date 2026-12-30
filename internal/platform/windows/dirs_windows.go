package windows

import (
	"fmt"
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

const (
	appDirName = "CloudFerry" // under %LOCALAPPDATA%
	xdgDirName = "cloudferry" // under an XDG variable, as on Linux
	maxSocket  = 107          // sun_path holds 108 bytes, the last one is NUL
)

// Dirs resolves the CloudFerry directories: below %LOCALAPPDATA%\CloudFerry,
// or below an absolute XDG variable as on Linux, so that tests and the test
// copy stay apart. It is a pure function of getenv and creates nothing.
func Dirs(getenv func(string) string) (platform.Dirs, error) {
	home, local := getenv("USERPROFILE"), getenv("LOCALAPPDATA")
	for _, v := range []struct{ name, value string }{{"USERPROFILE", home}, {"LOCALAPPDATA", local}} {
		if !filepath.IsAbs(v.value) {
			return platform.Dirs{}, fmt.Errorf("%s must be an absolute path, got %q", v.name, v.value)
		}
	}
	base := filepath.Join(local, appDirName)
	xdg := func(name, sub string) string {
		if v := getenv(name); filepath.IsAbs(v) {
			return filepath.Join(v, xdgDirName)
		}
		return filepath.Join(base, sub)
	}
	d := platform.Dirs{
		Home:   filepath.Clean(home),
		Config: xdg("XDG_CONFIG_HOME", "config"),
		State:  xdg("XDG_STATE_HOME", "state"),
		Data:   xdg("XDG_DATA_HOME", "data"),
	}
	switch v := getenv("XDG_RUNTIME_DIR"); {
	case filepath.IsAbs(v):
		d.Runtime = filepath.Join(v, xdgDirName)
	case filepath.IsAbs(getenv("XDG_STATE_HOME")):
		d.Runtime = filepath.Join(d.State, "run")
	default:
		d.Runtime = filepath.Join(base, "run")
	}
	if socket := api.SocketPath(d.Runtime); len(socket) > maxSocket {
		return platform.Dirs{}, fmt.Errorf("the path of CloudFerry's socket is %d bytes long, Windows allows %d: %s (set XDG_RUNTIME_DIR to a folder with a shorter path)", len(socket), maxSocket, socket)
	}
	return d, nil
}
