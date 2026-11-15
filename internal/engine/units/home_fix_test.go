package units

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The generic folder operations refuse a home mode pair at the manager too (D-048).
func TestHomeModeRefusesGenericOps(t *testing.T) {
	h := newHomeModePair(t)
	h.put(h.home, "Pictures/p.jpg", "p")
	st := State{Mode: ModeUnits, HomeMode: true, Root: Unit{ID: RootID},
		Units: []Unit{{ID: FolderID("Pictures"), Folder: "Pictures", On: true, Linked: true}}}
	if err := (Store{h.workDir}).Save(st); err != nil {
		t.Fatal(err)
	}
	var rf Refusal
	if _, err := h.m.SwitchOnPreview(h.ctx, h.pr, "Other"); !errors.As(err, &rf) {
		t.Errorf("SwitchOnPreview: %v", err)
	}
	if _, err := h.m.SwitchOff(h.pr, "Pictures", true); !errors.As(err, &rf) {
		t.Errorf("SwitchOff removeLocal: %v", err)
	}
	if _, err := h.m.EnableFolders(h.ctx, h.pr, nil, func(context.Context) error { return nil }); !errors.As(err, &rf) {
		t.Errorf("EnableFolders: %v", err)
	}
	if _, err := h.m.DisableFolders(h.ctx, h.pr, nil, func(context.Context) error { return nil }); !errors.As(err, &rf) {
		t.Errorf("DisableFolders: %v", err)
	}
	if !h.exists(h.home, "Pictures/p.jpg") {
		t.Error("local folder touched")
	}
}

// A folder that is in both places and new in the cloud gets a Note, not a Reason.
func TestHomeModeSoftNoteIsNotAReason(t *testing.T) {
	h := newHomeModePair(t)
	h.put(h.home, "Docs/a.txt", "a")
	h.put(h.remote, "Docs/b.txt", "b")
	if err := (Store{h.workDir}).Save(State{Mode: ModeUnits, HomeMode: true, Root: Unit{ID: RootID}, Baselined: true}); err != nil {
		t.Fatal(err)
	}
	hl, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil || len(hl.Folders) != 1 {
		t.Fatalf("%+v %v", hl, err)
	}
	if f := hl.Folders[0]; f.Reason != "" || f.Note == "" {
		t.Fatalf("want a note and no reason: %+v", f)
	}
}

// removeCreated removes only an empty folder or one holding just our marker.
func TestRemoveCreatedOnlyEmpty(t *testing.T) {
	home := t.TempDir()
	os.Mkdir(filepath.Join(home, "A"), 0o755)
	os.Mkdir(filepath.Join(home, "B"), 0o755)
	os.WriteFile(filepath.Join(home, "B", ".cloudferry-marker"), []byte("m"), 0o644)
	os.Mkdir(filepath.Join(home, "C"), 0o755)
	os.WriteFile(filepath.Join(home, "C", "mine.txt"), []byte("x"), 0o644)
	for _, n := range []string{"A", "B", "C"} {
		removeCreated(home, n)
	}
	for n, want := range map[string]bool{"A": false, "B": false, "C": true} {
		if _, err := os.Lstat(filepath.Join(home, n)); (err == nil) != want {
			t.Errorf("%s exists=%v want %v", n, err == nil, want)
		}
	}
}
