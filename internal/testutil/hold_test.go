package testutil

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnreadableAndUnwritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Log("root: permissions do not stop it")
		return
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	file := filepath.Join(sub, "f")
	other := filepath.Join(dir, "other")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, other} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, path := range map[string]string{"file": file, "folder": sub} {
		read := func() error {
			if path == sub {
				_, err := os.ReadDir(path)
				return err
			}
			_, err := os.ReadFile(path)
			return err
		}
		restore := Unreadable(t, path)
		if read() == nil {
			t.Errorf("an unreadable %s can be read", name)
		}
		restore()
		if err := read(); err != nil {
			t.Errorf("%s after restore: %v", name, err)
		}
	}
	restore := Unwritable(t, sub, "f")
	if os.Rename(other, file) == nil {
		t.Fatal("an unwritable file was replaced")
	}
	if _, err := os.ReadFile(file); err != nil {
		t.Errorf("it should still be readable: %v", err)
	}
	restore()
	if err := os.Rename(other, file); err != nil {
		t.Errorf("after restore: %v", err)
	}
}
