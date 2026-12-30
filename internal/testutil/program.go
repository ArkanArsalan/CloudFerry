package testutil

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// SelfAs puts the running test binary at dir/name (with ".exe" on Windows) and
// returns that path, for a test that needs a program of its own on every
// system. The TestMain of the test sees the name with ProgramName.
func SelfAs(t testing.TB, dir, name string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if runtime.GOOS != "windows" {
		err = os.Symlink(self, path)
	} else if path += ".exe"; os.Link(self, path) != nil {
		err = copyProgram(self, path) // another drive
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func copyProgram(from, to string) (err error) {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// ProgramName is the name this process was started as, without folder and
// ".exe", in lower case.
func ProgramName() string {
	return strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe")
}
