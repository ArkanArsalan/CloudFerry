package update

// CloudFerry for Windows updates with its own installer (spec #13): the app
// starts the downloaded setup and ends, the setup replaces the programs and
// starts the app again (packaging/windows/cloudferry.iss).

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	kindInno     Kind = "inno" // installed by CloudFerry's own Windows installer
	expectedName      = "expected-version"
	notStarted        = "The installer could not be started."

	// Written and removed by the setup while it replaces the programs.
	pendingName = "update.pending"
	stillStarts = "The installer has not started yet. It may still start later and close CloudFerry."
)

// errSetupSlow: the setup was started and did not show itself in time.
var errSetupSlow = errors.New("the setup did not run")

var setupArgs = []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/UPDATE=1"}

// Interrupted reports that the setup began to replace the programs in dir and
// did not finish, so that they may be of two versions: its marker is still there,
// or cannot be looked for.
func Interrupted(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, pendingName))
	return !errors.Is(err, fs.ErrNotExist)
}

func (u *Updater) expectedFile() string { return filepath.Join(u.o.CacheDir, expectedName) }

func (u *Updater) forgetExpected() {
	if err := os.Remove(u.expectedFile()); err != nil && !os.IsNotExist(err) {
		log.Printf("forget the expected version: %v", err)
	}
}

// startSetup stores the version that must run after the restart, then starts
// the setup. ended receives when the setup ends.
func (u *Updater) startSetup(file string, want Version) (ended <-chan error, err error) {
	if err := os.WriteFile(u.expectedFile(), []byte(want.String()), 0o600); err != nil {
		return nil, failure{cannotSave, err}
	}
	ended, err = u.o.Launch(file, setupArgs...)
	if errors.Is(err, errSetupSlow) {
		// It lives and may still install: the next start compares the version.
		return nil, failure{stillStarts, err}
	}
	if err != nil {
		u.forgetExpected()
		return nil, failure{notStarted, err}
	}
	return ended, nil
}

// handOver ends the app for the setup. It comes back only if this app still
// runs when the setup has ended, and then the setup has failed.
func (u *Updater) handOver(version string, ended <-chan error) {
	u.change(func(s *State) { s.Phase = PhaseRestarting })
	u.o.Relaunch(version)
	err := <-ended
	log.Printf("update to %s: the setup ended and this app still runs: %v", version, err)
	u.forgetExpected()
	u.removeOldDownloads()
	u.finish(PhaseFailed, notInstalled)
}

// afterSetup runs at the start of the app. It compares the running version with
// the one that the last setup was to install, and removes that download.
func (u *Updater) afterSetup() {
	if dirs := u.oldDownloads(); len(dirs) > 0 {
		go removeLater(dirs, 10*time.Second, os.RemoveAll)
	}
	b, err := os.ReadFile(u.expectedFile())
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("read the expected version: %v", err)
		}
		return
	}
	u.forgetExpected() // it is said once
	want, ok := ParseVersion(strings.TrimSpace(string(b)))
	if !ok {
		return
	}
	if got, ok := ParseVersion(u.o.Current); ok && got == want {
		return
	}
	log.Printf("update to %s: %s This is %q.", want, notInstalled, u.o.Current)
	u.state.Phase, u.state.Version, u.state.Error = PhaseFailed, want.String(), notInstalled
	u.state.PageURL = repoReleases + "tag/v" + want.String()
	u.first = 0 // "Try again" needs the release
}

// removeLater removes each path and tries again with those that are in use: the
// setup that started this app may still run from one.
func removeLater(paths []string, wait time.Duration, remove func(string) error) {
	for range 30 {
		paths = slices.DeleteFunc(paths, func(p string) bool { return remove(p) == nil })
		if len(paths) == 0 {
			return
		}
		time.Sleep(wait)
	}
	log.Printf("remove old downloads: still in use: %q", paths)
}
