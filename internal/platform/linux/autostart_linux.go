package linux

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The tray icon at login (FR-47): an XDG autostart entry. The packages install
// one for everybody; a file of the same name in the user's folder overrides it.
const autostartName = "io.github.arkanarsalan.cloudferry.desktop"

const systemAutostartDir = "/etc/xdg/autostart"

const autostartHeader = `[Desktop Entry]
Type=Application
Name=CloudFerry
`

// SetTrayAutostart switches the tray icon at login on or off for this user.
func (s *Service) SetTrayAutostart(on bool) error {
	path, err := s.autostartPath()
	if err != nil {
		return err
	}
	if !on {
		return writeAtomic(path, []byte(autostartHeader+"Hidden=true\n"))
	}
	system := s.SystemAutostartDir
	if system == "" {
		system = systemAutostartDir
	}
	_, err = os.Stat(filepath.Join(system, autostartName))
	if err == nil {
		return s.RemoveTrayAutostart() // the installed entry does the job
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	find := s.App
	if find == nil {
		find = appBesideSelf
	}
	app, err := find()
	if errors.Is(err, fs.ErrNotExist) {
		return s.RemoveTrayAutostart() // nothing to start
	}
	if err != nil {
		return err
	}
	text, err := autostartText(app)
	if err != nil {
		return err
	}
	return writeAtomic(path, []byte(text))
}

// RemoveTrayAutostart removes the user's entry. A missing one is no error.
func (s *Service) RemoveTrayAutostart() error {
	path, err := s.autostartPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Service) autostartPath() (string, error) {
	if !filepath.IsAbs(s.AutostartDir) {
		return "", errors.New("the autostart folder is not known")
	}
	return filepath.Join(s.AutostartDir, autostartName), nil
}

// appBesideSelf is cloudferry-app in the folder of the running program.
func appBesideSelf() (string, error) {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return "", err
	}
	app := filepath.Join(filepath.Dir(exe), "cloudferry-app")
	if _, err := os.Stat(app); err != nil {
		return "", err
	}
	return app, nil
}

// autostartText is the entry that starts app hidden in the tray. The escaping
// follows the Desktop Entry Specification: Exec quotes the argument ("%%" is a
// literal percent), then every value doubles its backslashes.
// scripts/install.sh writes the same text.
func autostartText(app string) (string, error) {
	if strings.ContainsAny(app, "\n\r\x00") {
		return "", errors.New("the app path contains a control character")
	}
	value := strings.NewReplacer(`\`, `\\`)
	quoted := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`, `%`, `%%`).Replace(app) + `"`
	// GNOME (GLib) and systemd look the program up before they read "%%" as
	// "%", so such a path is given to env, which they find.
	run := ""
	if strings.Contains(app, "%") {
		run = "env "
	}
	return autostartHeader + `Comment=Shows the CloudFerry tray icon
Icon=cloudferry
Terminal=false
X-GNOME-Autostart-enabled=true
Exec=` + run + value.Replace(quoted) + ` --background
TryExec=` + value.Replace(app) + "\n", nil
}
