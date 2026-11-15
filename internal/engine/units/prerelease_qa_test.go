package units

import (
	"os"
	"path/filepath"
	"testing"
)

// Pre-release QA: a folder the user switched on, then off and removed from the
// computer to free space, must not come back by itself. KNOWN FAILING: Seen
// (home.go autoNewHome) is the cloud listing of the first look only, so a
// folder that Fedora itself created in the cloud later is "new from another
// device": the next full sync recreates ~/<name> and downloads everything.
func TestPreReleaseSwitchedOffAndRemovedFolderStaysAway(t *testing.T) {
	h := newHomePair0(t)
	h.syncUnits() // baseline: the cloud is empty
	h.put(h.home, "Docs/a.txt", "mine")
	h.switchOn("Docs")
	h.syncUnits()
	if h.read(h.remote, "Docs/a.txt") != "mine" {
		t.Fatal("setup: upload did not happen")
	}
	if _, err := h.m.SwitchOff(h.pr, "Docs", false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(h.home, "Docs")); err != nil { // the user frees the space
		t.Fatal(err)
	}
	h.syncUnits()
	if h.exists(h.home, "Docs") {
		t.Fatal("~/Docs came back by itself and was switched on again")
	}
}
