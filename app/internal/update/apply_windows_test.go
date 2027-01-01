package update

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// helperSetup makes the test program act as the setup (TestMain).
const helperSetup = "CF_APP_TEST_SETUP"

// fakeSetup is the setup as the updater sees it: it holds setupMutex while it
// runs ("runs"), ends at once ("ends") or never gets that far ("hangs").
func fakeSetup(how string) {
	if how == "ends" {
		os.Exit(1)
	}
	if how == "runs" {
		if _, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(setupMutex)); err != nil {
			os.Exit(2)
		}
	}
	time.Sleep(3 * time.Second) // it ends by itself
	os.Exit(0)
}

func TestWindowsDetect(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	dir := filepath.Join(local, "Programs", "CloudFerry")
	other := filepath.Join(local, "Other")
	app := filepath.Join(dir, "cloudferry-app.exe")
	for _, d := range []string{dir, other} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A registry key of its own (never the real uninstall entries).
	key := `Software\CloudFerry-test-` + strconv.FormatUint(rand.Uint64(), 36)
	defer func(k string) { uninstallKey = k }(uninstallKey)
	uninstallKey = key
	t.Cleanup(func() { _ = registry.DeleteKey(registry.CURRENT_USER, key) })
	detect := func(path string) Kind {
		look := func(string) (string, error) { return "", exec.ErrNotFound }
		run := func(context.Context, string, ...string) (string, int, error) {
			t.Error("ran a command")
			return "", 1, nil
		}
		return Detect(context.Background(), path, local, look, run)
	}
	if got := detect(app); got != "" {
		t.Errorf("without an uninstall entry: %q", got)
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	for _, tt := range []struct {
		name, location, path string
		want                 Kind
	}{
		{"installed", dir + `\`, app, "inno"},
		{"other capitals", dir, filepath.Join(local, "programs", "cloudferry", "CloudFerry-App.exe"), "inno"},
		{"entry for another folder", other, app, ""},
		{"copy elsewhere", dir, filepath.Join(other, "cloudferry-app.exe"), ""},
		{"no folder in the entry", "", app, ""},
	} {
		if err := k.SetStringValue("InstallLocation", tt.location); err != nil {
			t.Fatal(err)
		}
		if got := detect(tt.path); got != tt.want {
			t.Errorf("%s: Detect = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestWindowsLaunchSetup(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { setupStartLimit = d }(setupStartLimit)

	t.Run("ends at its start", func(t *testing.T) {
		t.Setenv(helperSetup, "ends")
		if _, err := launchSetup(self); err == nil {
			t.Error("no error")
		}
	})
	t.Run("never runs", func(t *testing.T) {
		t.Setenv(helperSetup, "hangs")
		setupStartLimit = 500 * time.Millisecond
		if _, err := launchSetup(self); !errors.Is(err, errSetupSlow) {
			t.Errorf("error = %v", err)
		}
	})
	t.Run("runs", func(t *testing.T) {
		t.Setenv(helperSetup, "runs")
		setupStartLimit = time.Minute
		ended, err := launchSetup(self)
		if err != nil {
			t.Fatal(err)
		}
		// A second one is not started next to it.
		if _, err := launchSetup(self); err == nil {
			t.Error("started a second setup")
		}
		if Installing() {
			t.Error("a setup that only runs counts as replacing the programs")
		}
		select {
		case err := <-ended:
			if err != nil {
				t.Errorf("ended: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Fatal("no end")
		}
	})
	if _, err := launchSetup(filepath.Join(t.TempDir(), "none.exe")); err == nil {
		t.Error("no error for a missing program")
	}
	h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(installingMutex))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if !Installing() {
		t.Error("Installing = false while the mutex is held")
	}
}
