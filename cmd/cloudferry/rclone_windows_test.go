package main

import (
	"os"
	"path/filepath"
	"testing"
)

// The installer puts rclone.exe next to cloudferry.exe. The default "rclone" is
// that one, not one that the computer happens to have.
func TestWindowsOwnRclone(t *testing.T) {
	own, other := t.TempDir(), t.TempDir()
	for _, dir := range []string{own, other} {
		if err := os.WriteFile(filepath.Join(dir, "rclone.exe"), []byte("x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", other)
	preferOwnRclone(own)
	got, err := resolveRclone("rclone")
	if err != nil || got != filepath.Join(own, "rclone.exe") {
		t.Errorf("rclone = %q, %v", got, err)
	}
	// Without one of our own nothing changes.
	t.Setenv("PATH", other)
	preferOwnRclone(t.TempDir())
	if os.Getenv("PATH") != other {
		t.Errorf("PATH = %q", os.Getenv("PATH"))
	}
	if got, err := resolveRclone("rclone"); err != nil || got != filepath.Join(other, "rclone.exe") {
		t.Errorf("rclone = %q, %v", got, err)
	}
}
