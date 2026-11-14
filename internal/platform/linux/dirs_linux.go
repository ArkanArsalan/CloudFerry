package linux

import (
	"errors"
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

const appDirName = "cloudferry"

// Dirs resolves the CloudFerry directories from the XDG environment.
// getenv is normally os.Getenv. It is a pure function of getenv and does not
// create any directory. Per the XDG specification a relative value in an XDG
// variable is ignored and the default is used. HOME must be absolute.
func Dirs(getenv func(string) string) (platform.Dirs, error) {
	home := getenv("HOME")
	if home == "" {
		return platform.Dirs{}, errors.New("HOME is not set")
	}
	if !filepath.IsAbs(home) {
		return platform.Dirs{}, errors.New("HOME must be an absolute path, got " + home)
	}
	home = filepath.Clean(home)

	xdg := func(name, def string) string {
		if v := getenv(name); filepath.IsAbs(v) {
			return filepath.Join(v, appDirName)
		}
		return filepath.Join(home, def, appDirName)
	}

	d := platform.Dirs{
		Home:   home,
		Config: xdg("XDG_CONFIG_HOME", ".config"),
		State:  xdg("XDG_STATE_HOME", ".local/state"),
		Data:   xdg("XDG_DATA_HOME", ".local/share"),
	}
	if v := getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(v) {
		d.Runtime = filepath.Join(v, appDirName)
	} else {
		d.Runtime = filepath.Join(d.State, "run")
	}
	return d, nil
}
