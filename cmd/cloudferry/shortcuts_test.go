package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// SAFETY: temporary folders only; no rclone, no remotes. The junctions are
// made up: what Windows really has is covered in internal/platform/windows,
// internal/engine/rclonecmd and test/e2e.

// shortcutsApp is an app whose platform finds the given junctions in any folder
// and counts the first of them as a shortcut of Windows.
func shortcutsApp(t *testing.T, mounts *[]string, shortcuts func(string) ([]string, error)) (*app, config.Pair, string) {
	t.Helper()
	base := config.LongPath(t.TempDir())
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	home := filepath.Join(base, "home")
	local := filepath.Join(home, "Documents")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	env := config.Env{
		Dirs: config.Dirs{Home: home, Config: filepath.Join(base, "cfg"), State: filepath.Join(base, "st"),
			Data: filepath.Join(base, "da"), Runtime: filepath.Join(base, "rt")},
		Providers:    []string{"icloud"},
		CheckSyncDir: func(string) error { return nil },
	}
	old := shortcutFolders
	t.Cleanup(func() { shortcutFolders = old })
	shortcutFolders = shortcuts
	p := config.Pair{Name: "a", Local: local}
	cfg := &config.Config{Pairs: []config.Pair{p}}
	a := &app{setup: &setup{env: env, cfg: cfg, inner: func(dir string) ([]string, error) {
		var out []string
		for _, m := range *mounts {
			out = append(out, filepath.Join(dir, m))
		}
		return out, nil
	}}, resolvedCfg: cfg, rcloneConfig: filepath.Join(base, "rc.conf")}
	for _, d := range []string{filepath.Dir(a.paths("a").State), filepath.Dir(a.paths("a").Filters)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return a, p, local
}

func myMusic(string) ([]string, error) { return []string{"My Music"}, nil }

func writeFilters(t *testing.T, path string, rules bool) {
	t.Helper()
	b := []byte("- *.tmp\n")
	if rules {
		b = engine.AddShortcutRules(b)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCheckPairLeavesOutWindowsShortcuts(t *testing.T) {
	mounts := []string{"my music"}
	a, p, local := shortcutsApp(t, &mounts, myMusic)
	pp := a.paths("a")
	passes := func(step string) {
		t.Helper()
		if got, probs := a.checkPair(p); got != local || probs != nil {
			t.Errorf("%s: %q %v", step, got, probs)
		}
	}
	refused := func(step, want string) {
		t.Helper()
		if _, probs := a.checkPair(p); len(probs) != 1 || !strings.Contains(probs[0], want) {
			t.Errorf("%s: want %q, got %v", step, want, probs)
		}
	}
	passes("a first link writes the rules")
	writeFilters(t, pp.Filters, false)
	passes("a link not made yet, with an old filters file")

	if err := writeState(pp.State, pairState{Linked: true}); err != nil {
		t.Fatal(err)
	}
	refused("linked without the rules", "mount point lies inside")
	writeFilters(t, pp.Filters, true)
	passes("linked with the rules")

	mounts = []string{"My Music", "Backup"}
	refused("another junction", "Backup")
	if _, probs := a.checkPair(p); len(probs) == 1 && strings.Contains(probs[0], "My Music") {
		t.Errorf("the covered shortcut is named: %v", probs)
	}
	mounts = []string{"My Music"}
	shortcutFolders = func(string) ([]string, error) { return nil, nil }
	refused("a junction of the name that is not a shortcut", "mount point lies inside")
	shortcutFolders = func(string) ([]string, error) { return nil, errors.New("boom") }
	refused("shortcuts that cannot be checked", "boom")
	shortcutFolders = nil // Linux
	refused("no shortcuts on this system", "mount point lies inside")

	shortcutFolders = myMusic
	if err := os.WriteFile(pp.State, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused("a link that cannot be read", "damaged")
}

// A folder of the home folder asks about its own link, not the pair's.
func TestCheckHomeLeavesOutWindowsShortcuts(t *testing.T) {
	mounts := []string{"My Music"}
	a, _, local := shortcutsApp(t, &mounts, myMusic)
	a.cfg.Pairs[0] = config.Pair{Name: "a", Local: filepath.Dir(local), HomeMode: true}
	pp := a.paths("a")
	store := units.Store{Dir: pp.WorkDir}
	save := func(linked bool) {
		t.Helper()
		if err := os.MkdirAll(pp.WorkDir, 0o700); err != nil {
			t.Fatal(err)
		}
		u := units.Unit{Folder: "Documents", ID: units.FolderID("Documents"), On: linked, Linked: linked}
		if err := store.Save(units.State{Mode: units.ModeUnits, Units: []units.Unit{u}}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(step string, ok bool) {
		t.Helper()
		real, err := a.checkHome(pp.WorkDir, "Documents")
		if ok && (err != nil || real != local) || !ok && (err == nil || !strings.Contains(err.Error(), "mount point lies inside")) {
			t.Errorf("%s: %q %v", step, real, err)
		}
	}
	check("never switched on", true)
	save(false)
	check("switched off: the next link writes the rules", true)
	save(true)
	check("linked without rules", false)
	writeFilters(t, pp.Filters, true) // the pair's own file says nothing about the folder
	check("linked without its own rules", false)
	writeFilters(t, units.FiltersFile(pp.Filters, "Documents"), true)
	check("linked with rules", true)
}

// The filters file of a linked pair keeps what its first link added: it is not
// taken for a change of the ignore rules, and not written again without it.
func TestPrepareKeepsWindowsShortcutRules(t *testing.T) {
	d := t.TempDir()
	pp := pairPaths{Journal: filepath.Join(d, "j", "a"), WorkDir: filepath.Join(d, "w"), Filters: filepath.Join(d, "f", "a.txt"),
		Trash: filepath.Join(d, "t"), State: filepath.Join(d, "s", "a.json")}
	p := config.Pair{Name: "a", ExtraIgnore: []string{"*.log"}}
	if err := pp.prepare(p, false); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(pp.Filters)
	if err != nil || engine.HasShortcutRules(plain) {
		t.Fatalf("a new file: %v\n%s", err, plain)
	}
	linked := engine.AddShortcutRules(plain)
	if err := os.WriteFile(pp.Filters, linked, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := pp.prepare(p, true); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(pp.Filters); err != nil || string(got) != string(linked) {
		t.Fatalf("after prepare: %v\n%s", err, got)
	}
	p.ExtraIgnore = []string{"*.bak"}
	err = pp.prepare(p, true)
	if err == nil || !strings.Contains(err.Error(), "changed") || !strings.Contains(err.Error(), "*.log") || strings.Contains(err.Error(), "My Music") {
		t.Errorf("changed rules: %v", err)
	}
	if got, _ := os.ReadFile(pp.Filters); string(got) != string(linked) {
		t.Errorf("a refused change touched the file:\n%s", got)
	}
}
