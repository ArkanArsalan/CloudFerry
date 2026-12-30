package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

// openedCopy makes the folder of an opened cloud file: a read-only copy holding
// content, with its record, as an earlier "open" left it.
func openedCopy(t *testing.T, content string) (dir, final string, rec editRecord) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "0123")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec = editRecord{Path: "doc.txt", SHA256: shaOf(content)}
	final = rec.local(dir)
	putFile(t, final, content, 0o400)
	if err := writeEdit(dir, rec); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(final, 0o600) }) // Windows cannot remove a read-only file of a test
	return dir, final, rec
}

func shaOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func putFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestInstallCopyReplacesTheReadOnlyCopy(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	if err := (&daemonBackend{}).installCopy(part, dir, final, rec); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, final); got != "new" {
		t.Errorf("copy holds %q", got)
	}
	if fi, err := os.Stat(final); err != nil || fi.Mode().Perm()&0o200 == 0 {
		t.Errorf("the copy is not writable: %v %v", fi.Mode(), err)
	}
	if got, ok := readEdit(dir); !ok || got.SHA256 != shaOf("new") {
		t.Errorf("record %+v %v", got, ok)
	}
	if _, err := os.Lstat(part); !os.IsNotExist(err) {
		t.Errorf("the download is still there: %v", err)
	}
}

func TestInstallCopyKeepsAnEdit(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	if err := os.Chmod(final, 0o600); err != nil { // as CloudFerry leaves an opened copy
		t.Fatal(err)
	}
	putFile(t, final, "my edit", 0o600)
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	if err := (&daemonBackend{}).installCopy(part, dir, final, rec); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, final); got != "my edit" {
		t.Errorf("copy holds %q", got)
	}
}
