package fsutil

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// held opens path the way another program does: without letting it be renamed.
func held(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func pair(t *testing.T) (from, to string) {
	t.Helper()
	d := t.TempDir()
	from, to = filepath.Join(d, "new"), filepath.Join(d, "old")
	write(t, from, "new")
	write(t, to, "old")
	return from, to
}

func TestReplaceWaitsForAFileThatIsHeldShortly(t *testing.T) {
	for _, which := range []string{"target", "source"} {
		from, to := pair(t)
		path := to
		if which == "source" {
			path = from
		}
		f := held(t, path)
		if err := os.Rename(from, to); err == nil {
			t.Fatalf("%s held: a plain rename worked, so this test proves nothing", which)
		}
		time.AfterFunc(500*time.Millisecond, func() { f.Close() })
		start := time.Now()
		if err := Replace(from, to); err != nil {
			t.Fatalf("%s held: %v", which, err)
		}
		if waited := time.Since(start); waited < 400*time.Millisecond {
			t.Errorf("%s held: done after %s", which, waited)
		}
		if got := read(t, to); got != "new" {
			t.Errorf("%s held: target holds %q", which, got)
		}
	}
}

func TestReplaceGivesUpAndChangesNothing(t *testing.T) {
	from, to := pair(t)
	held(t, to)
	start := time.Now()
	err := Replace(from, to)
	if err == nil {
		t.Fatal("replaced a file that another program holds")
	}
	if waited := time.Since(start); waited < 2*time.Second || waited > 5*time.Second {
		t.Errorf("gave up after %s", waited)
	}
	if read(t, to) != "old" || read(t, from) != "new" {
		t.Error("a file changed")
	}
}

// Unlike on Linux, a read-only file cannot be replaced: callers that keep a
// file read-only have to make it writable first.
func TestReplaceRefusesAReadOnlyTarget(t *testing.T) {
	from, to := pair(t)
	if err := os.Chmod(to, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(to, 0o600) })
	if err := Replace(from, to); err == nil {
		t.Fatal("replaced a read-only file")
	}
	if read(t, to) != "old" || read(t, from) != "new" {
		t.Error("a file changed")
	}
}
