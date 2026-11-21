package main

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// With the files directly in the home folder switched on (root unit on), a
// folder's Start (user or auto-start) must not be refused as "already on".
// Regression: enqueueLink used to start from Root.On for every folder.
func TestAlreadyOnRootDoesNotBlockFolders(t *testing.T) {
	dir := t.TempDir()
	st := units.State{Mode: units.ModeUnits,
		Root:  units.Unit{ID: units.RootID, On: true, Linked: true},
		Units: []units.Unit{{Folder: "Documents", ID: units.FolderID("Documents"), On: true, Linked: true}, {Folder: "Music", ID: units.FolderID("Music")}}}
	if err := (units.Store{Dir: dir}).Save(st); err != nil {
		t.Fatal(err)
	}
	pr := engine.LinkRequest{}
	pr.WorkDir = dir
	if err := alreadyOn(pr, "Music"); err != nil {
		t.Fatalf("Music is off but refused: %v", err)
	}
	if err := alreadyOn(pr, "Pictures"); err != nil {
		t.Fatalf("Pictures has no unit yet but refused: %v", err)
	}
	if err := alreadyOn(pr, "Documents"); err == nil {
		t.Fatal("Documents is on but was not refused")
	}
	if err := alreadyOn(pr, ""); err == nil {
		t.Fatal("the root files are on but were not refused")
	}
}
