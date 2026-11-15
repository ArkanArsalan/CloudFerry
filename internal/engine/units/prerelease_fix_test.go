package units

import (
	"fmt"
	"testing"
)

// More than maxAutoNew new cloud folders in one look: none is switched on by
// itself (a glitchy listing must not make everything look new), they are
// listed off with a note; up to three are still switched on.
func TestHomeModeSafetyValveHoldsManyNewFolders(t *testing.T) {
	h := newHomePair0(t)
	h.syncUnits() // baseline
	for i := 0; i < 4; i++ {
		h.put(h.remote, fmt.Sprintf("F%d/x.txt", i), "x")
	}
	h.syncUnits()
	for i := 0; i < 4; i++ {
		if h.exists(h.home, fmt.Sprintf("F%d", i)) {
			t.Fatalf("F%d was switched on by itself", i)
		}
	}
	hl, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range hl.Folders {
		if f.State == "off" && f.Where == "cloud" && f.Note != "" {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("want 4 held folders with a note: %+v", hl.Folders)
	}
	h.syncUnits() // a later look does not switch them on either
	if h.exists(h.home, "F0") {
		t.Fatal("a held folder was switched on at a later look")
	}
	// three or fewer still come by themselves
	h.put(h.remote, "G/x.txt", "x")
	h.syncUnits()
	if h.read(h.home, "G/x.txt") != "x" {
		t.Fatal("a single new folder was not switched on")
	}
}

// Switching a folder on records it in Seen, even before any look at the cloud.
func TestHomeModeSwitchOnAddsToSeen(t *testing.T) {
	h := newHomePair0(t)
	h.put(h.home, "Docs/a.txt", "a")
	h.switchOn("Docs")
	st, err := Store{h.workDir}.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !contains(st.Seen, "Docs") {
		t.Fatalf("Seen = %v", st.Seen)
	}
}
