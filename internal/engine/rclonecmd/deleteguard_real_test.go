package rclonecmd

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// These tests run the real rclone to pin the facts effectiveMaxDelete()
// relies on (see deleteguard.go; measured on rclone 1.75.2): the abort is
// exact and strictly greater than the percent, entries include the marker, and
// DeleteFloor deletes pass unless they remove every user file. CI runs them
// with the pinned rclone (CF_RCLONE_PIN), so an upgrade that changes a fact
// fails here instead of silently weakening the delete guard.
// Request.MaxDeletePercent is 25 (realEnv.req); Runner.Sync applies
// effectiveMaxDelete itself.
func TestRealDeleteGuardBoundary(t *testing.T) {
	cases := []struct {
		name    string
		files   int
		deletes int
		onLocal bool // deletes happen on the local side instead of the remote
		trips   bool
	}{
		{"10 files, 4 deletes pass (remote)", 10, 4, false, false},
		{"10 files, 5 deletes trip (remote)", 10, 5, false, true},
		{"10 files, 4 deletes pass (local)", 10, 4, true, false},
		{"10 files, 5 deletes trip (local)", 10, 5, true, true},
		{"2 files, 1 delete passes", 2, 1, false, false},
		{"2 files, full wipe trips", 2, 2, false, true},
		{"4 files, 3 deletes pass", 4, 3, true, false},
		{"4 files, full wipe trips", 4, 4, true, true},
		// 39 files + the marker = 40 entries: 10 deletes is exactly 25%.
		{"39 files, exactly 25% passes (remote)", 39, 10, false, false},
		{"39 files, one more than 25% trips (remote)", 39, 11, false, true},
		{"39 files, exactly 25% passes (local)", 39, 10, true, false},
		{"39 files, one more than 25% trips (local)", 39, 11, true, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newReal(t)
			names := make([]string, c.files)
			for i := range names {
				names[i] = fmt.Sprintf("f%02d.txt", i)
				e.write(e.local, names[i], names[i])
			}
			e.link()
			del, other := e.remote, e.local
			if c.onLocal {
				del, other = e.local, e.remote
			}
			for _, n := range names[:c.deletes] {
				if err := os.Remove(filepath.Join(del, n)); err != nil {
					t.Fatal(err)
				}
			}
			res := e.sync(false)
			if c.trips {
				e.want(res, engine.DeleteGuard)
			} else {
				e.want(res, engine.OK)
			}
			for i, n := range names {
				wantOther := c.trips || i >= c.deletes
				if got := e.exists(other, n); got != wantOther {
					t.Errorf("%s on the other side: exists=%v, want %v", n, got, wantOther)
				}
				if got := e.exists(del, n); got != (i >= c.deletes) {
					t.Errorf("%s on the deleting side: exists=%v, want %v", n, got, i >= c.deletes)
				}
			}
		})
	}
}
