package units

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

type failLister struct{}

func (failLister) ListDirs(context.Context, string) ([]string, error) {
	return nil, errors.New("cloud listing failed")
}

// QA: autoNew (D-046 c) must not switch on a folder the user switched off,
// must not run on targeted or forced runs, and must do nothing when the cloud
// listing fails (I2).
func TestQAAutoNewRespectsSwitchOffTargetedAndListingFailure(t *testing.T) {
	h := newHomePair(t, "Work", "Off")
	h.syncUnits()
	if _, err := h.m.SwitchOff(h.pr, "Off", false); err != nil {
		t.Fatal(err)
	}
	h.put(h.local, "Off/new.txt", "n") // one-sided change in a folder the user switched off
	h.put(h.remote, "Phone/p.txt", "p")
	h.put(h.local, "Laptop/l.txt", "l")
	run := func(e *Engine, req engine.Request) {
		t.Helper()
		req.Local, req.Dest, req.WorkDir, req.TrashRoot, req.FiltersFile, req.MaxDeletePercent = h.local, h.remote, h.workDir, h.pairTrash, h.filters, 50
		if _, err := e.Sync(h.ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	// targeted run and forced run: no switch-on
	run(h.engine(), engine.Request{Only: []string{"Work"}})
	run(h.engine(), engine.Request{ForceDeletes: true})
	if h.exists(h.local, "Phone") || h.exists(h.remote, "Laptop") {
		t.Fatal("a targeted or forced run switched a new folder on")
	}
	// cloud listing fails: nothing is switched on
	e := h.engine()
	e.Lister = failLister{}
	run(e, engine.Request{})
	if h.exists(h.local, "Phone") || h.exists(h.remote, "Laptop") {
		t.Fatal("a folder was switched on although the cloud listing failed")
	}
	// full run: new folders on, the switched-off one stays off and untouched
	run(h.engine(), engine.Request{})
	if !h.exists(h.local, "Phone/p.txt") || !h.exists(h.remote, "Laptop/l.txt") {
		t.Fatal("one-sided folders not switched on by a full run")
	}
	if h.exists(h.remote, "Off/new.txt") {
		t.Fatal("a folder the user switched off was synced again")
	}
}

// QA: deleting every file of a small unit. Records what the floor does with the
// marker file counted as an entry (docs claim "deleting ALL files still trips").
func TestQADeleteAllFilesOfSmallUnit(t *testing.T) {
	h := newHomePair(t)
	for _, n := range []string{"a", "b", "c"} {
		h.put(h.home, "Docs/"+n+".txt", n)
	}
	h.switchOn("Docs")
	h.syncUnits()
	for _, n := range []string{"a", "b", "c"} {
		os.Remove(h.home + "/Docs/" + n + ".txt")
	}
	res := h.syncUnits()
	t.Logf("outcome after deleting all 3 files of a 3-file home folder: %v deleted=%d", res.Outcome, res.Deleted)
	if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 || res.Blocked[0].Folder != "Docs" || res.Blocked[0].Outcome != engine.DeleteGuard {
		t.Fatalf("deleting every file of the folder must trip the delete guard, got %v %+v", res.Outcome, res.Blocked)
	}
	if !h.exists(h.remote, "Docs/a.txt") {
		t.Fatal("files deleted in the cloud despite the guard")
	}
}

// A cloud-only folder whose name matches a visible folder of HOME is not
// auto-switched on as a normal folder; it stays "new" (D-046 c).
func TestAutoNewSkipsNameOfHomeFolder(t *testing.T) {
	h := newHomePair(t)
	h.put(h.remote, "Documents/c.txt", "c")
	h.put(h.remote, "Phone/p.txt", "p")
	if err := os.MkdirAll(h.home+"/Documents", 0o755); err != nil {
		t.Fatal(err)
	}
	e := h.engine()
	e.HomeDir = h.home
	req := engine.Request{Local: h.local, Dest: h.remote, WorkDir: h.workDir, TrashRoot: h.pairTrash, FiltersFile: h.filters, MaxDeletePercent: 50}
	if _, err := e.Sync(h.ctx, req); err != nil {
		t.Fatal(err)
	}
	if h.exists(h.local, "Documents") {
		t.Fatal("Documents was auto-switched on although HOME has a Documents folder")
	}
	if !h.exists(h.local, "Phone/p.txt") {
		t.Fatal("an unrelated one-sided folder was not switched on")
	}
}
