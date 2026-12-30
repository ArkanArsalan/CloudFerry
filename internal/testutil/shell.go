// Package testutil holds helpers for tests only.
package testutil

import (
	"runtime"
	"testing"
)

// NeedsShell skips a test on Windows that runs a Unix shell script. It is not
// for tests of the safety rules: locks, journal, trash, delete guard,
// conflicts, folder rules and recovery are tested on every system.
func NeedsShell(t testing.TB) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a Unix shell script, which Windows cannot run")
	}
}
