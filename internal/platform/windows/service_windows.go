package windows

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

const (
	runName = "CloudFerry" // the value in the Run key and in StartupApproved
	appExe  = "cloudferry-app.exe"

	currentVersion = `Software\Microsoft\Windows\CurrentVersion`
)

// Service is starting CloudFerry at sign-in (FR-42, FR-47): one value in the
// user's Run key starts the app in the tray, and the app starts the daemon. So
// the service and the tray icon are one switch here. Only the installed copy
// writes, and a value of the same name that is not its own is left alone.
type Service struct {
	Root       registry.Key
	Base       string                 // the CurrentVersion key below Root
	InstallDir string                 // where the installer puts the programs
	Self       func() (string, error) // nil: os.Executable
}

var _ platform.ServiceManager = (*Service)(nil)

// NewService returns the Service of the current user.
func NewService(getenv func(string) string) (*Service, error) {
	local := getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		return nil, fmt.Errorf("LOCALAPPDATA must be an absolute path, got %q", local)
	}
	return &Service{Root: registry.CURRENT_USER, Base: currentVersion, InstallDir: filepath.Join(local, "Programs", "CloudFerry")}, nil
}

func (s *Service) runKey() string      { return s.Base + `\Run` }
func (s *Service) approvedKey() string { return s.Base + `\Explorer\StartupApproved\Run` }

func (s *Service) command() string {
	return `"` + filepath.Join(s.InstallDir, appExe) + `" --background`
}

// sameDir compares two folders as Windows does, short names and capitals aside.
func sameDir(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// Managed reports whether this program is the installed copy. Only that one
// may follow the start-at-sign-in switch: a test copy runs from elsewhere.
func (s *Service) Managed() bool {
	self := s.Self
	if self == nil {
		self = os.Executable
	}
	exe, err := self()
	return err == nil && sameDir(filepath.Dir(exe), s.InstallDir)
}

func (s *Service) mayWrite() error {
	if s.Managed() {
		return nil
	}
	return fmt.Errorf("this copy of CloudFerry is not the installed one (%s): it does not change starting at sign-in", s.InstallDir)
}

// entry says whether the Run value exists, and whether it is CloudFerry's.
func (s *Service) entry() (exists, ours bool, err error) {
	k, err := registry.OpenKey(s.Root, s.runKey(), registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(runName)
	switch {
	case errors.Is(err, registry.ErrNotExist):
		return false, false, nil
	case errors.Is(err, registry.ErrUnexpectedType):
		return true, false, nil
	case err != nil:
		return false, false, err
	}
	return true, strings.EqualFold(v, s.command()), nil
}

// switchedOff reports whether the entry is switched off in Windows' own
// startup settings: an odd first byte in StartupApproved.
func (s *Service) switchedOff() (bool, error) {
	k, err := registry.OpenKey(s.Root, s.approvedKey(), registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	b, _, err := k.GetBinaryValue(runName)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return len(b) > 0 && b[0]&1 == 1, nil
}

// remove deletes the value of CloudFerry's name below path, if there is one.
func (s *Service) remove(path string) error {
	k, err := registry.OpenKey(s.Root, path, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	if err := k.DeleteValue(runName); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}

func (s *Service) write() error {
	k, _, err := registry.CreateKey(s.Root, s.runKey(), registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(runName, s.command())
}

var errForeign = errors.New(`another program's entry named "CloudFerry" starts at sign-in; not touching it`)

// enable writes the entry. A new one starts switched on in Windows' settings
// too; one that is there keeps what the user chose there, unless approve.
func (s *Service) enable(approve bool) error {
	if err := s.mayWrite(); err != nil {
		return err
	}
	app := filepath.Join(s.InstallDir, appExe)
	if fi, err := os.Stat(app); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("the CloudFerry app is missing: %s", app)
	}
	exists, ours, err := s.entry()
	if err != nil {
		return err
	}
	if exists && !ours {
		return errForeign
	}
	if !exists || approve {
		if err := s.remove(s.approvedKey()); err != nil {
			return err
		}
	}
	return s.write()
}

// disable removes CloudFerry's entry; anything else stays.
func (s *Service) disable() error {
	if err := s.mayWrite(); err != nil {
		return err
	}
	_, ours, err := s.entry()
	if err != nil || !ours {
		return err
	}
	return s.remove(s.runKey())
}

// SetEnabled implements platform.ServiceManager. The daemon calls it at every
// start, so it does not undo "off" in Windows' startup settings.
func (s *Service) SetEnabled(on bool) error {
	if on {
		return s.enable(false)
	}
	return s.disable()
}

// SetTrayAutostart is the switch the user flips: on also lifts "off" in
// Windows' startup settings.
func (s *Service) SetTrayAutostart(on bool) error {
	if on {
		return s.enable(true)
	}
	return s.disable()
}

// Install switches starting at sign-in on for the daemon program binary; the
// app lies beside it. It starts nothing.
func (s *Service) Install(binary string) error {
	if strings.ContainsAny(binary, "\n\r\x00") || !filepath.IsAbs(binary) || !sameDir(filepath.Dir(binary), s.InstallDir) {
		return fmt.Errorf("%q is not a program in the installed folder %s", binary, s.InstallDir)
	}
	return s.enable(true)
}

// Uninstall removes the entry and what Windows' startup settings hold about it.
func (s *Service) Uninstall() error {
	if err := s.mayWrite(); err != nil {
		return err
	}
	exists, ours, err := s.entry()
	if err != nil {
		return err
	}
	if exists && !ours {
		return errForeign
	}
	if err := s.remove(s.runKey()); err != nil {
		return err
	}
	return s.remove(s.approvedKey())
}

// RemoveTrayAutostart removes CloudFerry's entry, as SetEnabled(false) does.
func (s *Service) RemoveTrayAutostart() error { return s.disable() }

// Refresh rewrites CloudFerry's own entry. It never adds one, so it never
// switches starting at sign-in on.
func (s *Service) Refresh(string) (bool, error) {
	if !s.Managed() {
		return false, nil
	}
	_, ours, err := s.entry()
	if err != nil || !ours {
		return false, err
	}
	return true, s.write()
}

// IsEnabled reports whether CloudFerry starts at sign-in.
func (s *Service) IsEnabled() (bool, error) {
	_, ours, err := s.entry()
	if err != nil || !ours {
		return false, err
	}
	off, err := s.switchedOff()
	return !off && err == nil, err
}

// Status says in one line whether CloudFerry starts at sign-in.
func (s *Service) Status() (string, error) {
	exists, ours, err := s.entry()
	if err != nil {
		return "", err
	}
	off, err := s.switchedOff()
	if err != nil {
		return "", err
	}
	word := "off"
	switch {
	case exists && !ours:
		word = "off (another program's entry is named CloudFerry)"
	case ours && off:
		word = "off (switched off in Windows' startup settings)"
	case ours:
		word = "on"
	}
	return "start at sign-in: " + word + "\n", nil
}
