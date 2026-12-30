package rclonecmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// Probe: a change of capitals only, on one side.
func TestWindowsProbeCapitalRename(t *testing.T) {
	for _, side := range []string{"cloud", "computer"} {
		t.Run(side, func(t *testing.T) {
			e := newReal(t)
			e.write(e.local, "a.txt", "a")
			e.write(e.local, "Sub/b.txt", "b")
			e.write(e.local, "keep.txt", "k")
			e.link()
			root := e.remote
			if side == "computer" {
				root = e.local
			}
			for from, to := range map[string]string{"a.txt": "A.txt", "Sub": "SUB"} {
				if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
					t.Fatal(err)
				}
			}
			for i := range 3 {
				res := e.sync(false)
				t.Logf("run %d: %v %q\nlocal %v\ncloud %v\n%s", i, res.Outcome, res.Message, listTree(t, e.local), listTree(t, e.remote), strings.Join(res.Log, "\n"))
				for _, dir := range []string{e.local, e.remote} {
					if e.read(dir, "a.txt") != "a" || e.read(dir, "Sub/b.txt") != "b" {
						t.Errorf("run %d: a file is gone from %s", i, dir)
					}
				}
			}
		})
	}
}

// Probe: a file another program keeps open without sharing.
func TestWindowsProbeHeldFile(t *testing.T) {
	for _, tt := range []struct{ name, change string }{{"new here", ""}, {"changed in the cloud", "newer"}, {"changed here", "local"}} {
		t.Run(tt.name, func(t *testing.T) {
			e := newReal(t)
			e.write(e.local, "a.txt", "a")
			e.write(e.local, "keep.txt", "k")
			e.link()
			name := "a.txt"
			switch tt.change {
			case "":
				name = "new.txt"
				e.write(e.local, name, "new")
			case "newer":
				e.write(e.remote, name, "from the cloud")
			case "local":
				e.write(e.local, name, "from here")
			}
			restore := testutil.Unreadable(t, filepath.Join(e.local, name))
			for i := range 2 {
				res := e.sync(false)
				t.Logf("held, run %d: %v %q skipped %v errors %v\n%s", i, res.Outcome, res.Message, res.Skipped, res.Errors, strings.Join(res.Log, "\n"))
			}
			restore()
			res := e.sync(false)
			t.Logf("free: %v %q\nlocal %v\ncloud %v\n%s", res.Outcome, res.Message, listTree(t, e.local), listTree(t, e.remote), strings.Join(res.Log, "\n"))
		})
	}
}
