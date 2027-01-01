package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The names of the setup's mutexes (packaging/windows/cloudferry.iss).
const (
	setupMutex      = "CloudFerry-setup"      // from its start to its end
	installingMutex = "CloudFerry-installing" // while it replaces the programs
)

var (
	// uninstallKey is the entry that the installer made for the user, named after
	// the AppId of cloudferry.iss. A variable for the tests, as the next one.
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\{1BA1DCFF-CA40-4B61-876E-119D89C709C3}_is1`
	// A virus scanner reads the whole file before the setup runs.
	setupStartLimit = 2 * time.Minute
)

// detectSetup decides for the Windows app (only is true for it): "inno" if it
// is the copy in the installer's fixed folder and the installer's uninstall
// entry names that folder. Any other copy gets the download page.
func detectSetup(appPath string) (kind Kind, only bool) {
	if !strings.EqualFold(filepath.Base(appPath), "cloudferry-app.exe") {
		return "", false
	}
	local := os.Getenv("LOCALAPPDATA")
	dir := filepath.Join(local, "Programs", "CloudFerry")
	if !filepath.IsAbs(local) || !sameDir(filepath.Dir(appPath), dir) {
		return "", true
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return "", true
	}
	defer k.Close()
	at, _, err := k.GetStringValue("InstallLocation")
	if err != nil || !sameDir(at, dir) {
		return "", true
	}
	return kindInno, true
}

// sameDir compares two folders as Windows does, short names and capitals aside.
func sameDir(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// Installing reports that a setup replaces the programs right now, so none of
// them may be started.
func Installing() bool { return mutexExists(installingMutex) }

func mutexExists(name string) bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(name))
	if err != nil {
		return errors.Is(err, windows.ERROR_ACCESS_DENIED) // it is there
	}
	_ = windows.CloseHandle(h)
	return true
}

// launchSetup starts the setup and returns once its own script runs, which is
// what creates setupMutex. ended receives when it ends. A setup is never ended
// from here.
func launchSetup(name string, args ...string) (<-chan error, error) {
	if mutexExists(setupMutex) {
		return nil, errors.New("CloudFerry Setup is already running")
	}
	cmd := exec.Command(name, args...)
	// Not the folder of the app, which the setup would keep in use, and not that
	// of the download, which the next start removes.
	cmd.Dir = filepath.Dir(filepath.Dir(name))
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for deadline := time.Now().Add(setupStartLimit); !mutexExists(setupMutex); time.Sleep(100 * time.Millisecond) {
		select {
		case err := <-ended:
			return nil, fmt.Errorf("the setup ended at its start: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("the setup did not run within %s", setupStartLimit)
		}
	}
	return ended, nil
}
