//go:build windows

package trash

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A junction is Windows' own link to a folder: a restore never writes through
// one, as it never writes through a symbolic link.
func TestRestoreRefusesAJunction(t *testing.T) {
	base := t.TempDir()
	tr := Trash{Root: filepath.Join(base, "trash")}
	local, outside := filepath.Join(base, "local"), filepath.Join(base, "outside")
	fileWith(t, filepath.Join(local, "d", "a.txt"), "content")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	run, err := tr.NewRun()
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Move(run, "d/a.txt", filepath.Join(local, "d", "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(local, "d")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(local, "d"), outside).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
	items, err := tr.List()
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	if to, err := tr.Restore(items[0], local); err == nil {
		t.Errorf("restored to %s", to)
	}
	if _, err := os.Lstat(filepath.Join(outside, "a.txt")); !os.IsNotExist(err) {
		t.Errorf("a file appeared behind the junction: %v", err)
	}
	if contentOf(filepath.Join(tr.Root, run, "d", "a.txt")) != "content" {
		t.Error("the trashed file is gone")
	}
}
