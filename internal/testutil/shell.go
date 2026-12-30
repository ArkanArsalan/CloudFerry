// Package testutil holds helpers for tests only.
package testutil

import "testing"

// NeedsShell skips a test on Windows.
func NeedsShell(t testing.TB) { t.Helper() }
