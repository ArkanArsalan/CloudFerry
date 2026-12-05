package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeInstall lays out <tmp>/bin/cloudferry (the fake running binary) and
// returns the install prefix <tmp>. The bundled rclone is not created yet.
func fakeInstall(t *testing.T) string {
	t.Helper()
	prefix := t.TempDir()
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(prefix, "bin", "cloudferry")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := executablePath
	executablePath = func() (string, error) { return exe, nil }
	t.Cleanup(func() { executablePath = old })
	return prefix
}

// writeRclone creates an executable fake rclone at path.
func writeRclone(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}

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

func TestResolveRcloneAbsoluteUnchanged(t *testing.T) {
	prefix := fakeInstall(t)
	writeRclone(t, filepath.Join(prefix, "lib", "cloudferry", "rclone"), 0o755)
	custom := filepath.Join(t.TempDir(), "custom", "rclone")

	got, err := resolveRclone(custom)
	if err != nil {
		t.Fatal(err)
	}
	if got != custom {
		t.Fatalf("got %q, want %q", got, custom)
	}
}

func TestResolveRcloneRelativeWithSeparatorIsError(t *testing.T) {
	fakeInstall(t)
	_, err := resolveRclone(filepath.Join("bin", "rclone"))
	if err == nil || !strings.Contains(err.Error(), "relative path") {
		t.Fatalf("want relative path error, got %v", err)
	}
}
