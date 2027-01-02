package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const setupName = "CloudFerry-Setup-1.2.0.exe"

// launch is one start of the setup program by the updater.
type launch struct {
	name     string
	args     []string
	body     string // what the file held then
	expected string // what the expected-version file held then
}

// innoFixture is a fixture for the Windows copy that the installer made, with a
// fake start of the setup: nothing runs.
type innoFixture struct {
	*fixture
	launched []launch
	ended    chan error // sending is the setup ending while the app still runs
	fails    error      // the setup cannot be started
}

func newInnoFixture(t *testing.T) *innoFixture {
	t.Helper()
	f := &innoFixture{fixture: newFixture(t, "inno"), ended: make(chan error)}
	f.publish(setupName, f.body)
	f.u.o.Launch = func(name string, args ...string) (<-chan error, error) {
		body, _ := os.ReadFile(name)
		expected, _ := os.ReadFile(filepath.Join(f.cache, "expected-version"))
		f.mu.Lock()
		defer f.mu.Unlock()
		f.launched = append(f.launched, launch{name, args, string(body), string(expected)})
		return f.ended, f.fails
	}
	return f
}

func (f *innoFixture) launches() []launch {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.launched)
}

func TestInnoUpdate(t *testing.T) {
	f := newInnoFixture(t)
	f.busy = true
	f.start()
	f.waitFor(PhaseWaiting) // as on Linux, running work is waited for
	if l := f.launches(); len(l) != 0 {
		t.Fatalf("started while busy: %+v", l)
	}
	f.set(func() { f.busy = false })
	if v := f.waitRelaunch(); v != "1.2.0" {
		t.Errorf("relaunch of %q", v)
	}
	l := f.launches()
	if len(l) != 1 {
		t.Fatalf("launches: %+v", l)
	}
	if filepath.Base(l[0].name) != setupName || filepath.Dir(filepath.Dir(l[0].name)) != f.cache {
		t.Errorf("started %q", l[0].name)
	}
	if want := []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/UPDATE=1"}; !slices.Equal(l[0].args, want) {
		t.Errorf("arguments %q", l[0].args)
	}
	if l[0].body != string(f.body) || l[0].expected != "1.2.0" {
		t.Errorf("at the start the file held %q, the expected version %q", l[0].body, l[0].expected)
	}
	// No systemctl, no command at all: the setup replaces and starts.
	if c := f.commands(); len(c) != 0 {
		t.Errorf("commands %q", c)
	}
	// The setup still needs its file.
	if _, err := os.Stat(l[0].name); err != nil {
		t.Errorf("the setup was removed under its feet: %v", err)
	}
	want := []Phase{PhaseAvailable, PhaseDownloading, PhaseWaiting, PhaseInstalling, PhaseRestarting}
	if got := f.phases(); !slices.Equal(got, want) {
		t.Errorf("phases = %v, want %v", got, want)
	}
}

// The app quits only when the setup runs. A setup that does not start leaves
// the app as it is.
func TestInnoSetupDoesNotStart(t *testing.T) {
	f := newInnoFixture(t)
	f.fails = errors.New("blocked")
	f.start()
	if s := f.waitFor(PhaseFailed); s.Error != "The installer could not be started." {
		t.Errorf("error = %q", s.Error)
	}
	if len(f.relaunch) != 0 {
		t.Error("the app was told to quit")
	}
	if left := f.files(); len(left) != 0 {
		t.Errorf("left: %q", left)
	}
}

// A setup that did not show itself in time still lives and may run later: say
// so, and keep the version to compare with at the next start.
func TestInnoSetupSlowToStart(t *testing.T) {
	f := newInnoFixture(t)
	f.fails = fmt.Errorf("%w within 2m0s", errSetupSlow)
	f.start()
	want := "The installer has not started yet. It may still start later and close CloudFerry."
	if s := f.waitFor(PhaseFailed); s.Error != want {
		t.Errorf("error = %q", s.Error)
	}
	if b, err := os.ReadFile(filepath.Join(f.cache, "expected-version")); string(b) != "1.2.0" {
		t.Errorf("expected version %q, %v", b, err)
	}
	if len(f.relaunch) != 0 {
		t.Error("the app was told to quit")
	}
}

// The setup gave up while the app still ran: say so, and forget the version, or
// the next start would say it again.
func TestInnoSetupEndsWhileTheAppRuns(t *testing.T) {
	f := newInnoFixture(t)
	f.start()
	f.waitRelaunch() // this app does not end
	f.ended <- errors.New("exit status 7")
	s := f.waitFor(PhaseFailed)
	if s.Error != "The new version was not installed." || s.Partial {
		t.Errorf("state = %+v", s)
	}
	if _, err := os.Stat(filepath.Join(f.cache, "expected-version")); !os.IsNotExist(err) {
		t.Errorf("the expected version is kept: %v", err)
	}
	f.start() // "Try again" works
	f.waitRelaunch()
}

// The checksum is taken again right before the start.
func TestInnoFileChangedWhileWaiting(t *testing.T) {
	f := newInnoFixture(t)
	f.busy = true
	f.start()
	f.waitFor(PhaseWaiting)
	var changed bool
	for _, p := range f.files() {
		if filepath.Base(p) == setupName {
			changed = os.WriteFile(p, []byte("something else!"), 0o644) == nil
		}
	}
	if !changed {
		t.Fatalf("no file to change in %v", f.files())
	}
	f.set(func() { f.busy = false })
	if s := f.waitFor(PhaseFailed); s.Error != "The download is damaged. Try again." {
		t.Errorf("error = %q", s.Error)
	}
	if len(f.launches()) != 0 || len(f.files()) != 0 {
		t.Errorf("launches %+v, files %v", f.launches(), f.files())
	}
}

// restarted is the updater of the next start of the app, after a setup that was
// to install want.
func (f *innoFixture) restarted(current, want string) *Updater {
	f.t.Helper()
	if err := os.MkdirAll(f.cache, 0o700); err != nil {
		f.t.Fatal(err)
	}
	if want != "" {
		if err := os.WriteFile(filepath.Join(f.cache, "expected-version"), []byte(want), 0o600); err != nil {
			f.t.Fatal(err)
		}
	}
	o := f.u.o
	o.Current = current
	return New(o)
}

func TestInnoVersionAfterTheRestart(t *testing.T) {
	for _, tt := range []struct {
		current, want string
		failed        bool
	}{
		{"v1.2.0", "1.2.0", false},
		{"v1.2.0-rc1", "1.2.0-rc1", false},
		{"v1.1.0", "", false},
		{"v1.1.0", "1.2.0", true},
		{"v1.2.0-rc1", "1.2.0", true},
		{"", "1.2.0", true}, // cloudferry.exe does not answer
		{"v1.1.0", "nonsense", false},
	} {
		t.Run(tt.current+" after "+tt.want, func(t *testing.T) {
			f := newInnoFixture(t)
			u := f.restarted(tt.current, tt.want)
			s := u.State()
			if !tt.failed {
				if s.Phase != PhaseIdle || s.Error != "" || u.first != 30*time.Second {
					t.Errorf("state = %+v, first check after %v", s, u.first)
				}
			} else if s.Phase != PhaseFailed || s.Error != "The new version was not installed." || s.Version != "1.2.0" && s.Version != tt.want ||
				s.PageURL != "https://github.com/ArkanArsalan/CloudFerry/releases/tag/v"+s.Version || u.first != 0 {
				t.Errorf("state = %+v, first check after %v", s, u.first)
			}
			if _, err := os.Stat(filepath.Join(f.cache, "expected-version")); !os.IsNotExist(err) {
				t.Errorf("the expected version is kept: %v", err)
			}
			// It is said once.
			if s := f.restarted(tt.current, "").State(); s.Phase != PhaseIdle {
				t.Errorf("the start after that: %+v", s)
			}
		})
	}
}

// The message of the failed update stays after the check, and "Try again" works.
func TestInnoTryAgainAfterTheRestart(t *testing.T) {
	f := newInnoFixture(t)
	f.u = f.restarted("v1.1.0", "1.2.0")
	f.u.poll = time.Millisecond
	s := f.check()
	if s.Phase != PhaseFailed || s.Error != "The new version was not installed." || s.Version != "1.2.0" {
		t.Errorf("state = %+v", s)
	}
	if err := f.u.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	f.waitRelaunch()
}

// The download of the last update is removed when the app starts. The setup may
// still run from it then, so it is tried again.
func TestInnoDownloadRemovedAtTheNextStart(t *testing.T) {
	f := newInnoFixture(t)
	old := filepath.Join(f.cache, "update-123", setupName)
	keep := filepath.Join(f.cache, "other", "a")
	for _, p := range []string{old, keep} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.restarted("v1.2.0", "1.2.0")
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Dir(old)); os.IsNotExist(err) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the old download is kept")
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("removed: %v", err)
	}
}

func TestRemoveLaterTriesAgain(t *testing.T) {
	tries := 0
	removeLater([]string{"a", "b"}, time.Millisecond, func(path string) error {
		tries++
		if path == "a" && tries < 5 {
			return errors.New("in use")
		}
		return nil
	})
	if tries != 5 { // a, b, a, a, a: b is not tried again
		t.Errorf("tries = %d", tries)
	}
}

// A marker that cannot be looked for counts as there, as for "cloudferry run"
// (cmd/cloudferry/interrupted.go).
func TestInterruptedWhenTheMarkerCannotBeLookedFor(t *testing.T) {
	if !Interrupted(t.TempDir() + "\x00") {
		t.Error("a folder that cannot be read: not seen as interrupted")
	}
}

// A replacement of the programs that did not reach its end is seen at the next
// start: the marker is there and new files still wait.
func TestInterrupted(t *testing.T) {
	dir := t.TempDir()
	write := func(name string) {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if Interrupted(dir) {
		t.Error("an empty folder")
	}
	write(filepath.Join("new", "cloudferry-app.exe")) // cut before the marker: nothing was replaced
	if Interrupted(dir) {
		t.Error("staged files without the marker")
	}
	write("update.pending")
	if !Interrupted(dir) {
		t.Error("the marker and a file that waits: not seen")
	}
	// Only the setup removes the marker, when all is done.
	if err := os.Remove(filepath.Join(dir, "new", "cloudferry-app.exe")); err != nil {
		t.Fatal(err)
	}
	if !Interrupted(dir) {
		t.Error("the marker alone: not seen")
	}
}
