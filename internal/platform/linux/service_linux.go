package linux

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// ServiceName is the only systemd unit CloudFerry ever touches.
const ServiceName = "cloudferry.service"

// unitMarker starts the first line of a unit file written by CloudFerry. A
// unit file without it is never replaced or removed.
const unitMarker = "# Managed by CloudFerry"

// Service manages the systemd user unit cloudferry.service (FR-15) and the
// autostart entry of the app (FR-47).
type Service struct {
	UnitDir   string                               // directory holding the unit file
	Systemctl func(args ...string) ([]byte, error) // nil: run "systemctl --user <args>"
	Cgroup    func() ([]byte, error)               // nil: read /proc/self/cgroup

	AutostartDir       string                 // the user's autostart folder
	SystemAutostartDir string                 // empty: /etc/xdg/autostart
	App                func() (string, error) // nil: cloudferry-app next to this program; fs.ErrNotExist: none
}

// configHome is $XDG_CONFIG_HOME (default ~/.config).
func configHome(getenv func(string) string) (string, error) {
	if v := getenv("XDG_CONFIG_HOME"); filepath.IsAbs(v) {
		return filepath.Clean(v), nil
	}
	home := getenv("HOME")
	if home == "" || !filepath.IsAbs(home) {
		return "", errors.New("HOME is not set to an absolute path")
	}
	return filepath.Join(home, ".config"), nil
}

// UserUnitDir is $XDG_CONFIG_HOME/systemd/user (default ~/.config/systemd/user).
func UserUnitDir(getenv func(string) string) (string, error) {
	conf, err := configHome(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(conf, "systemd", "user"), nil
}

// NewService returns a Service for the current user.
func NewService(getenv func(string) string) (*Service, error) {
	conf, err := configHome(getenv)
	if err != nil {
		return nil, err
	}
	return &Service{
		UnitDir:            filepath.Join(conf, "systemd", "user"),
		AutostartDir:       filepath.Join(conf, "autostart"),
		SystemAutostartDir: systemAutostartDir,
	}, nil
}

func (s *Service) systemctl(args ...string) ([]byte, error) {
	if s.Systemctl != nil {
		return s.Systemctl(args...)
	}
	return exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
}

func (s *Service) unitPath() string { return filepath.Join(s.UnitDir, ServiceName) }

// quoteExec quotes a program path for ExecStart when it needs it: "%" and
// "$" are doubled, and a path with spaces or quotes is put in double quotes.
func quoteExec(p string) string {
	p = strings.NewReplacer("%", "%%", "$", "$$").Replace(p)
	if !strings.ContainsAny(p, " \t\"'\\") {
		return p
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(p) + `"`
}

// UnitText is the content of the unit file for the given binary.
func (s *Service) UnitText(binary string) string {
	return unitMarker + `. Changes are overwritten by "cloudferry service install".
[Unit]
Description=CloudFerry two-way cloud sync
Documentation=https://github.com/ArkanArsalan/CloudFerry
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=` + quoteExec(binary) + ` run
Restart=on-failure
RestartSec=30
TimeoutStopSec=45
KillMode=mixed

[Install]
WantedBy=default.target
`
}

// managed reports whether the file at path exists and carries the marker.
// A missing file is (false, nil).
func managed(path string) (exists, marked bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return true, bytes.HasPrefix(b, []byte(unitMarker)), nil
}

// Install writes the unit for binary, then enables and starts it. binary must
// be an absolute path to an existing executable.
func (s *Service) Install(binary string) error {
	if err := s.writeUnit(binary); err != nil {
		return err
	}
	return s.run([]string{"daemon-reload"}, []string{"enable", "--now", ServiceName})
}

// Refresh rewrites CloudFerry's own unit for binary and reloads systemd. It
// enables and starts nothing. Without a unit file of CloudFerry's own it does
// nothing and returns false: an update must not fail because of someone else's.
func (s *Service) Refresh(binary string) (bool, error) {
	path := s.unitPath()
	_, marked, err := managed(path)
	if err != nil {
		return false, fmt.Errorf("cannot read %s: %w", path, err)
	}
	if !marked {
		return false, nil
	}
	if err := s.writeUnit(binary); err != nil {
		return false, err
	}
	return true, s.run([]string{"daemon-reload"})
}

func (s *Service) run(commands ...[]string) error {
	for _, args := range commands {
		if out, err := s.systemctl(args...); err != nil {
			return fmt.Errorf("systemctl --user %s failed: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// writeUnit writes the unit for binary; a unit file that is not CloudFerry's is
// an error.
func (s *Service) writeUnit(binary string) error {
	if !filepath.IsAbs(binary) {
		return fmt.Errorf("the program path %q is not absolute", binary)
	}
	if strings.ContainsAny(binary, "\n\r\x00") {
		return errors.New("the program path contains a control character")
	}
	real, err := filepath.EvalSymlinks(binary)
	if err != nil {
		return fmt.Errorf("cannot find the program %s: %w", binary, err)
	}
	fi, err := os.Stat(real)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("%s is not an executable file", real)
	}
	path := s.unitPath()
	exists, marked, err := managed(path)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", path, err)
	}
	if exists && !marked {
		return fmt.Errorf("%s already exists and was not written by CloudFerry; not touching it", path)
	}
	return writeAtomic(path, []byte(s.UnitText(real)))
}

// Uninstall stops and disables the unit and removes its file. A unit file
// without the marker is left alone, and then nothing at all is done.
func (s *Service) Uninstall() error {
	path := s.unitPath()
	exists, marked, err := managed(path)
	if err != nil {
		return fmt.Errorf("cannot read %s: %w", path, err)
	}
	if exists && !marked {
		return fmt.Errorf("%s was not written by CloudFerry; not touching it", path)
	}
	out, err := s.systemctl("disable", "--now", ServiceName)
	if err != nil {
		low := strings.ToLower(string(out))
		if !strings.Contains(low, "not loaded") && !strings.Contains(low, "does not exist") && !strings.Contains(low, "no such file") {
			return fmt.Errorf("systemctl --user disable --now %s failed: %v: %s", ServiceName, err, strings.TrimSpace(string(out)))
		}
	}
	if exists {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	if out, err := s.systemctl("daemon-reload"); err != nil {
		return fmt.Errorf("systemctl --user daemon-reload failed: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Managed reports whether a cgroup of this process ends in the unit's name:
// true only when systemd started it as cloudferry.service.
func (s *Service) Managed() bool {
	read := s.Cgroup
	if read == nil {
		read = func() ([]byte, error) { return os.ReadFile("/proc/self/cgroup") }
	}
	b, err := read()
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		// "hierarchy:controllers:path" (one line on cgroup v2, many on v1).
		if f := strings.SplitN(l, ":", 3); len(f) == 3 && filepath.Base(f[2]) == ServiceName {
			return true
		}
	}
	return false
}

// SetEnabled enables or disables the unit. Never "--now": the running
// daemon stays as it is.
func (s *Service) SetEnabled(on bool) error {
	verb := "disable"
	if on {
		verb = "enable"
	}
	if out, err := s.systemctl(verb, ServiceName); err != nil {
		return fmt.Errorf("systemctl --user %s %s failed: %v: %s", verb, ServiceName, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// IsEnabled reports whether the unit starts at login.
func (s *Service) IsEnabled() (bool, error) {
	// is-enabled exits non-zero for "disabled"; the word it prints is the answer.
	out, err := s.systemctl("is-enabled", ServiceName)
	switch word, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); word {
	case "enabled", "enabled-runtime":
		return true, nil
	case "disabled", "static", "indirect", "linked", "linked-runtime", "masked", "masked-runtime", "generated", "transient", "alias":
		return false, nil
	default:
		return false, fmt.Errorf("systemctl --user is-enabled %s failed: %v: %s", ServiceName, err, word)
	}
}

// Status summarises the unit in a few lines.
func (s *Service) Status() (string, error) {
	// is-enabled and is-active exit non-zero for "disabled"/"inactive"; their
	// output is still the answer.
	word := func(verb string) string {
		out, _ := s.systemctl(verb, ServiceName)
		if w := strings.TrimSpace(string(out)); w != "" {
			return strings.SplitN(w, "\n", 2)[0]
		}
		return "unknown"
	}
	enabled, active := word("is-enabled"), word("is-active")
	res := fmt.Sprintf("enabled: %s\nactive:  %s\n", enabled, active)
	out, err := s.systemctl("show", "-p", "MainPID,ActiveEnterTimestamp", ServiceName)
	if err != nil {
		return res, nil // the two words above are enough
	}
	for _, l := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		switch {
		case ok && k == "MainPID" && v != "" && v != "0":
			res += "main PID: " + v + "\n"
		case ok && k == "ActiveEnterTimestamp" && v != "":
			res += "running since: " + v + "\n"
		}
	}
	return res, nil
}
