package rclonecmd

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// TestRealTransfers pins how the per-file transfers are read from the real
// rclone's bisync log (rclone 1.75.x): direction comes from the "Do queued
// copies to Path1/Path2" lines, deletes from "Moved into backup dir" (local) and
// "Deleted" (remote), conflicts from "Moved (server-side) to: <name>.conflictN".
func TestRealTransfers(t *testing.T) {
	e := newReal(t)
	e.keepBoth = true
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		e.write(e.local, n+".txt", n)
	}
	e.write(e.local, "gone-remote.txt", "x")
	e.write(e.local, "gone-local.txt", "x")
	e.write(e.local, "sub/doc.txt", "base")
	e.link()

	e.write(e.local, "up.txt", "up")
	e.write(e.remote, "sub/down.txt", "down")
	os.Remove(filepath.Join(e.local, "gone-remote.txt"))
	os.Remove(filepath.Join(e.remote, "gone-local.txt"))
	e.write(e.local, "sub/doc.txt", "local edit")
	e.write(e.remote, "sub/doc.txt", "remote edit!")
	future := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(e.remote, "sub", "doc.txt"), future, future)

	res := e.sync(false)
	e.want(res, engine.OK)
	want := []engine.Transfer{
		{Op: engine.OpConflict, Path: "sub/doc.txt", Copy: "sub/doc.conflict1.txt", Winner: engine.SideCloud},
		{Op: engine.OpDeleteLocal, Path: "gone-local.txt"},
		{Op: engine.OpDeleteRemote, Path: "gone-remote.txt"},
		{Op: engine.OpDownload, Path: "sub/doc.txt"}, // the newer remote edit won
		{Op: engine.OpDownload, Path: "sub/down.txt"},
		{Op: engine.OpUpload, Path: "up.txt"},
	}
	got := append([]engine.Transfer(nil), res.Transfers...)
	sort.Slice(got, func(i, j int) bool { return got[i].Op+got[i].Path < got[j].Op+got[j].Path })
	if len(got) != len(want) {
		t.Fatalf("transfers = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("transfer %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
