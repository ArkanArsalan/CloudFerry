package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// SAFETY: fake HOME and a private alias remote in a temp dir (homeModeEnv / newTestEnv).

// "cloudferry sync" of a home mode pair the daemon never started must set up
// home mode (nothing switched on) and move nothing; and the engine refuses a
// whole-pair run when the units state is missing.
func TestCLISyncOfNeverStartedHomePairMovesNothing(t *testing.T) {
	e, cloud := homeModeEnv(t)
	code, out, errs := e.cf("sync", "t")
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, out, errs)
	}
	for _, p := range []string{".ssh", ".bashrc", "Other", "Pictures", "top.txt", "Documents/a.txt"} {
		if exists(filepath.Join(cloud, p)) {
			t.Errorf("%s was uploaded", p)
		}
	}
	// guard: no units state -> ErrCannotRun, whatever the caller asks
	s, c := loadSetup("t", e.cfg, os.Stderr)
	if s == nil {
		t.Fatal(c)
	}
	a, err := s.newApp(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	pp := a.paths("t")
	os.Remove(filepath.Join(pp.WorkDir, "units", "state.json"))
	_, err = a.eng().Sync(t.Context(), a.request(a.cfg.Pairs[0], e.home, pp))
	if err == nil || !strings.Contains(err.Error(), "home mode") {
		t.Fatalf("whole-pair sync of a home mode pair without units state: %v", err)
	}
	_, err = a.eng().PreviewLink(t.Context(), engine.LinkRequest{Local: e.home, Dest: dest(a.cfg.Pairs[0]), WorkDir: pp.WorkDir, TrashRoot: pp.Trash, FiltersFile: pp.Filters})
	if err == nil {
		t.Fatal("PreviewLink of a home mode pair without units state was accepted")
	}
}

// A damaged pair state file: the message names the steps that work, and they
// do (move the file and the engine folder aside, link again).
func TestDamagedPairStateRecovery(t *testing.T) {
	e := newTestEnv(t)
	e.linked(t)
	if err := os.WriteFile(e.statePath(), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs := e.cf("sync", "t")
	work := filepath.Join(e.root, "xs", "cloudferry", "engine", "t")
	if code == 0 || !strings.Contains(errs, work) || !strings.Contains(errs, onWindows("cloudferry link t", `cloudferry.exe" link t`)) {
		t.Fatalf("code %d, message:\n%s", code, errs)
	}
	if err := os.Rename(e.statePath(), e.statePath()+".bad"); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(work, work+".old"); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := e.cf("link", "--yes", "t"); code != 0 {
		t.Fatalf("relink: %d\n%s\n%s", code, out, errs)
	}
	if !exists(filepath.Join(e.local, "a.txt")) || !exists(filepath.Join(e.local, "c.txt")) || !exists(filepath.Join(e.remote, "CF", "a.txt")) {
		t.Error("files lost or not compared after relink")
	}
}
