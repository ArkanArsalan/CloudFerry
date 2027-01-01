package update

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const helperConsole = "CF_APP_TEST_CONSOLE"

// TestMain makes the test program say how many programs share its console, or
// act as the setup.
func TestMain(m *testing.M) {
	if how := os.Getenv(helperSetup); how != "" {
		fakeSetup(how)
	}
	if os.Getenv(helperConsole) != "" {
		var pids [8]uint32
		n, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList").
			Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids)))
		fmt.Printf("console=%d\n", n)
		os.Exit(3)
	}
	os.Exit(m.Run())
}

// The app has no console: a console program it runs (cloudferry version) gets
// one of its own that has no window, and its output arrives.
func TestWindowsExecRunner(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	t.Setenv(helperConsole, "1")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out, code, err := ExecRunner(context.Background(), self)
	if out != "console=1\n" || code != 3 || err != nil {
		t.Errorf("out %q, code %d, error %v", out, code, err)
	}
	if left, _ := filepath.Glob(filepath.Join(tmp, "*")); len(left) != 0 {
		t.Errorf("left behind: %q", left)
	}
	if _, _, err := ExecRunner(context.Background(), filepath.Join(tmp, "none.exe")); err == nil {
		t.Error("no error for a missing program")
	}
}
