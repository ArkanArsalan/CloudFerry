package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// A "[" in the path of the work folder must not turn the checks of its files
// into ones that find nothing.
func TestSpecialFolder(t *testing.T) {
	work := filepath.Join(t.TempDir(), "state [1]", "w")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	present := func(name string) bool {
		_, err := os.Stat(filepath.Join(work, name))
		return err == nil
	}

	t.Run("stale lock", func(t *testing.T) {
		needsProcessCheck(t)
		writeLock(t, work, "a..b.lck", `{"PID":"`+itoa(deadPID(t))+`"}`)
		if removed, err := (&Runner{}).ClearStaleLock(work); !removed || err != nil || present("a..b.lck") {
			t.Errorf("removed=%v err=%v", removed, err)
		}
	})
	t.Run("repair", func(t *testing.T) {
		writeLock(t, work, "a..b.path1.lst-err", "old")
		writeLock(t, work, "a..b.path1.lst-new", "new")
		if err := (&Runner{}).RepairListings(work); err != nil {
			t.Fatal(err)
		}
		if !present("a..b.path1.lst") || present("a..b.path1.lst-err") || present("a..b.path1.lst-new") {
			t.Error("the listing was not repaired")
		}
	})
	// Never a first link over listings that exist (invariant I1).
	t.Run("already linked", func(t *testing.T) {
		writeLock(t, work, "a..b.path1.lst", "listing")
		e := newFake(t, scenario{})
		req := linkReq(e)
		req.WorkDir = work
		if _, err := e.runner.PreviewLink(context.Background(), req); !errors.Is(err, engine.ErrAlreadyLinked) {
			t.Errorf("PreviewLink: %v", err)
		}
	})
}
