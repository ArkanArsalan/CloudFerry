package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestReplace(t *testing.T) {
	d := t.TempDir()
	from, to := filepath.Join(d, "new"), filepath.Join(d, "old")
	write(t, from, "new")
	write(t, to, "old")
	if err := Replace(from, to); err != nil {
		t.Fatal(err)
	}
	if got := read(t, to); got != "new" {
		t.Errorf("target holds %q", got)
	}
	if _, err := os.Lstat(from); !os.IsNotExist(err) {
		t.Errorf("the source is still there: %v", err)
	}
}

func TestReplaceWithoutASourceLeavesTheTarget(t *testing.T) {
	d := t.TempDir()
	to := filepath.Join(d, "old")
	write(t, to, "old")
	if err := Replace(filepath.Join(d, "missing"), to); !os.IsNotExist(err) {
		t.Errorf("got %v", err)
	}
	if got := read(t, to); got != "old" {
		t.Errorf("target holds %q", got)
	}
}

func TestReplaceReadOnlyRenamesOnlyIfTheCheckAgrees(t *testing.T) {
	d := t.TempDir()
	from, to := filepath.Join(d, "new"), filepath.Join(d, "old")
	write(t, from, "new")
	write(t, to, "old")
	no := errors.New("no")
	if err := ReplaceReadOnly(from, to, func() error { return no }); err != no {
		t.Fatalf("err = %v", err)
	}
	if got := read(t, to); got != "old" {
		t.Fatalf("target holds %q", got)
	}
	if err := ReplaceReadOnly(from, to, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := read(t, to); got != "new" {
		t.Errorf("target holds %q", got)
	}
}
