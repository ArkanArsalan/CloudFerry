//go:build !windows

package main

import (
	"path/filepath"
	"testing"
)

// The bundled copy in <prefix>/lib is the Linux install layout; the Windows one
// is tested in rclone_windows_test.go.

func TestResolveRcloneBundledPreferred(t *testing.T) {
	prefix := fakeInstall(t)
	bundled := filepath.Join(prefix, "lib", "cloudferry", "rclone")
	writeRclone(t, bundled, 0o755)
	// A PATH copy exists too; the bundled one must win.
	pathDir := t.TempDir()
	writeRclone(t, filepath.Join(pathDir, "rclone"), 0o755)
	t.Setenv("PATH", pathDir)

	got, err := resolveRclone("rclone")
	if err != nil {
		t.Fatal(err)
	}
	realPrefix, _ := filepath.EvalSymlinks(prefix)
	if want := filepath.Join(realPrefix, "lib", "cloudferry", "rclone"); got != want {
		t.Fatalf("got %q, want bundled %q", got, want)
	}
}

func TestResolveRcloneBundledMissingFallsBackToPath(t *testing.T) {
	fakeInstall(t)
	pathDir := t.TempDir()
	writeRclone(t, filepath.Join(pathDir, "rclone"), 0o755)
	t.Setenv("PATH", pathDir)

	got, err := resolveRclone("rclone")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(pathDir, "rclone"); got != want {
		t.Fatalf("got %q, want PATH copy %q", got, want)
	}
}

func TestResolveRcloneBundledNotExecutableFallsBackToPath(t *testing.T) {
	prefix := fakeInstall(t)
	writeRclone(t, filepath.Join(prefix, "lib", "cloudferry", "rclone"), 0o644)
	pathDir := t.TempDir()
	writeRclone(t, filepath.Join(pathDir, "rclone"), 0o755)
	t.Setenv("PATH", pathDir)

	got, err := resolveRclone("rclone")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(pathDir, "rclone"); got != want {
		t.Fatalf("got %q, want PATH copy %q", got, want)
	}
}
