//go:build unix

package main

import (
	"errors"
	"io/fs"
	"os"
	"testing"
)

// If the mode cannot be restored either, the error says both, and the record
// that stays keeps a later edit from counting as disposable.
func TestInstallCopyFailedReplaceAndRestore(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions do not stop root")
	}
	dir, final, rec := openedCopy(t, "old")
	held := errors.New("held")
	fakeReplace(t, func(string, string, func() error) error {
		if err := os.Chmod(dir, 0); err != nil { // the copy is out of reach
			return err
		}
		return held
	})
	err := installNew(t, dir, final, rec)
	if err2 := os.Chmod(dir, 0o700); err2 != nil {
		t.Fatal(err2)
	}
	if !errors.Is(err, held) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("err = %v", err)
	}
	putFile(t, final, "my edit", 0o400)
	if !(&daemonBackend{}).keepsCopy(dir, final) {
		t.Error("a later edit counts as disposable")
	}
}
