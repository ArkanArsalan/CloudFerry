package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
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
	if err := os.Chmod(path, 0o600); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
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

// fakeReplace puts replace in the place of the rename of installCopy.
func fakeReplace(t *testing.T, replace func(from, to string, check func() error) error) {
	t.Helper()
	old := replaceCopy
	replaceCopy = replace
	t.Cleanup(func() { replaceCopy = old })
}

// installNew runs installCopy with a new download "new".
func installNew(t *testing.T, dir, final string, rec editRecord) error {
	t.Helper()
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	t.Cleanup(func() { _ = os.Chmod(part, 0o600) })
	rec.ModTime = rec.ModTime.Add(time.Hour)
	return (&daemonBackend{}).installCopy(part, dir, final, rec)
}

func writable(t *testing.T, path string) bool {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()&0o200 != 0
}

// A replace that fails leaves the copy as it was, so that an editor which still
// has it open does not lose what it saves afterwards.
func TestInstallCopyFailedReplaceKeepsTheOldState(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	if err := os.Chmod(final, 0o600); err != nil { // as CloudFerry leaves an opened copy
		t.Fatal(err)
	}
	held := errors.New("held")
	fakeReplace(t, func(string, string, func() error) error { return held })
	if err := installNew(t, dir, final, rec); !errors.Is(err, held) {
		t.Fatalf("err = %v", err)
	}
	if got, ok := readEdit(dir); !ok || got != rec {
		t.Errorf("record %+v %v, want %+v", got, ok, rec)
	}
	if !writable(t, final) || readFile(t, final) != "old" {
		t.Errorf("writable %v, content %q", writable(t, final), readFile(t, final))
	}
	putFile(t, final, "my edit", 0o600)
	if !(&daemonBackend{}).keepsCopy(dir, final) {
		t.Error("a later edit counts as disposable")
	}
}

func TestInstallCopyFailedReplaceWithoutARecord(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	if err := os.Remove(dir + ".json"); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(final)
	if err != nil {
		t.Fatal(err)
	}
	held := errors.New("held")
	fakeReplace(t, func(string, string, func() error) error { return held })
	if err := installNew(t, dir, final, rec); !errors.Is(err, held) {
		t.Fatalf("err = %v", err)
	}
	if fi, err := os.Stat(final); err != nil || fi.Mode() != before.Mode() {
		t.Errorf("mode %v (%v), want %v", fi.Mode(), err, before.Mode())
	}
	if _, ok := readEdit(dir); ok {
		t.Error("a record appeared")
	}
}

// What an editor saves while the replace waits for a held file stays, with and
// without a record of the copy.
func TestInstallCopyKeepsASaveMadeWhileItWaits(t *testing.T) {
	for name, hasRecord := range map[string]bool{"record": true, "no record": false} {
		t.Run(name, func(t *testing.T) {
			dir, final, rec := openedCopy(t, "old")
			if !hasRecord {
				if err := os.Remove(dir + ".json"); err != nil {
					t.Fatal(err)
				}
			}
			fakeReplace(t, func(from, to string, check func() error) error {
				if err := check(); err != nil {
					t.Fatalf("refused before anything changed: %v", err)
				}
				// The first attempt found the file held; the editor saves.
				if err := os.Chmod(to, 0o600); err != nil {
					return err
				}
				putFile(t, to, "my edit", 0o600)
				if err := os.Chmod(to, 0o400); err != nil {
					return err
				}
				if err := check(); err != nil {
					return err
				}
				return os.Rename(from, to)
			})
			if err := installNew(t, dir, final, rec); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, final); got != "my edit" {
				t.Errorf("content %q", got)
			}
			if !writable(t, final) || !(&daemonBackend{}).keepsCopy(dir, final) {
				t.Error("the edit counts as disposable")
			}
			if got, ok := readEdit(dir); ok != hasRecord || ok && got != rec {
				t.Errorf("record %+v %v", got, ok)
			}
		})
	}
}

// A record that cannot be written leaves none: the new read-only copy is then
// fetched again instead of passing for an edited one.
func TestInstallCopyWhoseRecordCannotBeWritten(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	rec.ModTime = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC) // JSON holds no such year
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	if err := (&daemonBackend{}).installCopy(part, dir, final, rec); err == nil {
		t.Fatal("no error")
	}
	if got := readFile(t, final); got != "new" || writable(t, final) {
		t.Errorf("content %q, writable %v", got, writable(t, final))
	}
	if _, ok := readEdit(dir); ok {
		t.Error("the old record is left")
	}
	if (&daemonBackend{}).keepsCopy(dir, final) {
		t.Error("the copy passes for edited")
	}
}

// A copy that cannot be read is not a changed one: the open must say so, not
// hand out the old copy as if it were the new one.
func TestInstallCopyOfAnUnreadableCopyFails(t *testing.T) {
	if os.Geteuid() == 0 { // -1 on Windows
		t.Skip("root can read any file")
	}
	dir, final, rec := openedCopy(t, "old")
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	t.Cleanup(func() { _ = os.Chmod(part, 0o600) })
	restore := testutil.Unreadable(t, final)
	err := (&daemonBackend{}).installCopy(part, dir, final, rec)
	restore()
	if err == nil {
		t.Error("no error")
	}
	if got := readFile(t, final); got != "old" {
		t.Errorf("copy holds %q", got)
	}
	if got, ok := readEdit(dir); !ok || got != rec {
		t.Errorf("record %+v %v", got, ok)
	}
}

// A copy that cannot be read just before its rename is an error too, not one
// that counts as saved meanwhile.
func TestInstallCopyOfACopyUnreadableAtTheRenameFails(t *testing.T) {
	if os.Geteuid() == 0 { // -1 on Windows
		t.Skip("root can read any file")
	}
	dir, final, rec := openedCopy(t, "old")
	var restore func()
	replace := replaceCopy
	fakeReplace(t, func(from, to string, check func() error) error {
		restore = testutil.Unreadable(t, to)
		return replace(from, to, check)
	})
	err := installNew(t, dir, final, rec)
	if restore == nil {
		t.Fatalf("the rename was not tried: %v", err)
	}
	restore()
	if err == nil {
		t.Error("no error")
	}
	if got := readFile(t, final); got != "old" {
		t.Errorf("copy holds %q", got)
	}
	if got, ok := readEdit(dir); !ok || got != rec {
		t.Errorf("record %+v %v", got, ok)
	}
}

// A copy without a record is disposable only while it is read-only, also when
// its hash is taken: an edit made just before would pass for the baseline.
func TestInstallCopyKeepsAnEditMadeBeforeTheHashWithoutARecord(t *testing.T) {
	dir, final, rec := openedCopy(t, "old")
	if err := os.Remove(dir + ".json"); err != nil {
		t.Fatal(err)
	}
	part := final + ".part"
	putFile(t, part, "new", 0o600)
	t.Cleanup(func() { _ = os.Chmod(part, 0o600) })
	real := hashCopy
	hashCopy = func(path string) (string, error) {
		putFile(t, path, "my edit", 0o600)
		return real(path)
	}
	t.Cleanup(func() { hashCopy = real })
	if err := (&daemonBackend{}).installCopy(part, dir, final, rec); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, final); got != "my edit" {
		t.Errorf("copy holds %q", got)
	}
	if !writable(t, final) {
		t.Error("the edited copy is left read-only: it would pass for disposable")
	}
}
