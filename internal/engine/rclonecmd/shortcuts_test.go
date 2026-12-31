package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// documents is a fake rclone whose local folder holds the shortcuts named, as
// Windows has them in Documents.
func documents(t *testing.T, names ...string) *fakeEnv {
	t.Helper()
	e := newFake(t, scenario{})
	var mounts []string
	for _, n := range names {
		mounts = append(mounts, filepath.Join(e.req.Local, n))
	}
	e.runner.InnerMounts = func(string) ([]string, error) { return slices.Clone(mounts), nil }
	e.runner.Shortcuts = func(local string) ([]string, error) {
		if local != e.req.Local {
			t.Errorf("shortcuts asked for %s", local)
		}
		return names, nil
	}
	return e
}

func (e *fakeEnv) filtersContent() string {
	e.t.Helper()
	b, err := os.ReadFile(e.req.FiltersFile)
	if err != nil {
		e.t.Fatal(err)
	}
	return string(b)
}

func (e *fakeEnv) link() engine.LinkRequest {
	return engine.LinkRequest{Local: e.req.Local, Dest: e.req.Dest, WorkDir: e.req.WorkDir, TrashRoot: e.req.TrashRoot, FiltersFile: e.req.FiltersFile}
}

func (e *fakeEnv) notStarted() {
	e.t.Helper()
	if _, err := os.Stat(e.dump); err == nil {
		e.t.Fatal("rclone was started")
	}
}

// writeRules writes the filters as the first link wrote them for names.
func (e *fakeEnv) writeRules(names ...string) {
	e.t.Helper()
	if err := os.WriteFile(e.req.FiltersFile, engine.SetShortcutRules([]byte("- *.tmp\n"), names), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// stopsOn runs a sync that must stop on want, later of them as shortcuts that
// the first link did not see, and before rclone is started.
func (e *fakeEnv) stopsOn(want, later []string) {
	e.t.Helper()
	_, err := e.runner.Sync(context.Background(), e.req)
	var im *engine.InnerMountError
	if !errors.As(err, &im) || !slices.Equal(im.Mounts, e.paths(want)) || !slices.Equal(im.Later, e.paths(later)) {
		e.t.Fatalf("err = %v", err)
	}
	if len(later) > 0 && !strings.Contains(err.Error(), "switch the folder off and on again") {
		e.t.Errorf("err = %v", err)
	}
	e.notStarted()
}

func (e *fakeEnv) paths(names []string) []string {
	var out []string
	for _, n := range names {
		out = append(out, filepath.Join(e.req.Local, n))
	}
	return out
}

// A shortcut that the filters of the link do not leave out stops the run.
func TestSyncStopsOnAShortcutWithoutRules(t *testing.T) {
	e := documents(t, "My Music")
	e.stopsOn([]string{"My Music"}, []string{"My Music"})
}

// With the rules in its filters the run goes on, and says what it leaves out,
// also after the shortcut itself is gone.
func TestSyncLeavesOutShortcutsAndSaysSo(t *testing.T) {
	ruled := []string{"Eigene Musik", "Eigene Bilder", "Eigene Videos"}
	for _, names := range [][]string{{"Eigene Musik", "Eigene Bilder"}, nil} {
		e := documents(t, names...)
		e.writeRules(ruled...)
		res := e.sync(context.Background())
		if res.Outcome != engine.OK || !slices.Equal(res.Skipped, ruled) {
			t.Fatalf("%v: %v skipped %v", names, res.Outcome, res.Skipped)
		}
	}
}

// Rules for the shortcuts do not let another junction or mounted folder in: not
// one deeper down, not a shortcut of a name that the rules do not list, and not
// a junction of a listed name that is no shortcut now.
func TestSyncStillStopsOnOtherMounts(t *testing.T) {
	e := documents(t, "My Music")
	e.writeRules("My Music")
	e.runner.InnerMounts = func(string) ([]string, error) {
		return e.paths([]string{"My Music", filepath.Join("sub", "My Music")}), nil
	}
	e.stopsOn([]string{filepath.Join("sub", "My Music")}, nil)

	fourth := documents(t, "My Music", "Meine Musik")
	fourth.writeRules("My Music", "My Pictures", "My Videos")
	fourth.stopsOn([]string{"Meine Musik"}, []string{"Meine Musik"})

	changed := documents(t) // no shortcut there now
	changed.runner.InnerMounts = func(string) ([]string, error) { return changed.paths([]string{"My Music"}), nil }
	changed.writeRules("My Music")
	changed.stopsOn([]string{"My Music"}, nil)
}

// A check that cannot be made refuses, at a run and at both steps of a link.
func TestUnknownShortcutsRefuse(t *testing.T) {
	e := documents(t, "My Music")
	e.runner.Shortcuts = func(string) ([]string, error) { return nil, errors.New("cannot look") }
	e.writeRules("My Music")
	if _, err := e.runner.Sync(context.Background(), e.req); err == nil || !strings.Contains(err.Error(), "cannot look") {
		t.Fatalf("sync: %v", err)
	}
	if _, err := e.runner.PreviewLink(context.Background(), e.link()); err == nil || !strings.Contains(err.Error(), "cannot look") {
		t.Fatalf("preview: %v", err)
	}
	if _, err := e.runner.ApplyLink(context.Background(), e.link(), engine.Preview{}); err == nil || !strings.Contains(err.Error(), "cannot look") {
		t.Fatalf("apply: %v", err)
	}
	e.notStarted()
}

// The first link writes the rules, only when the folder holds a shortcut then,
// and before anything is compared.
func TestFirstLinkWritesShortcutRules(t *testing.T) {
	e := documents(t, "Mes images")
	if _, err := e.runner.PreviewLink(context.Background(), e.link()); err != nil {
		t.Fatal(err)
	}
	want := string(engine.SetShortcutRules([]byte("- *.tmp\n"), []string{"Mes images"}))
	if got := e.filtersContent(); got != want {
		t.Fatalf("after the preview:\n%s", got)
	}
	// The filters file written again between the preview and the apply.
	if err := os.WriteFile(e.req.FiltersFile, []byte("- *.tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pv, err := e.runner.PreviewLink(context.Background(), e.link())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.req.FiltersFile, []byte("- *.tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := e.runner.ApplyLink(context.Background(), e.link(), pv)
	if err != nil || res.Outcome != engine.OK || !slices.Equal(res.Skipped, []string{"Mes images"}) {
		t.Fatalf("apply: %v %v %v", res.Outcome, res.Skipped, err)
	}
	if got := e.filtersContent(); got != want {
		t.Fatalf("after the apply:\n%s", got)
	}

	plain := documents(t)
	if _, err := plain.runner.PreviewLink(context.Background(), plain.link()); err != nil {
		t.Fatal(err)
	}
	if got := plain.filtersContent(); got != "- *.tmp\n" {
		t.Fatalf("no shortcut, but the filters changed:\n%s", got)
	}
}

// A new first link of a folder lists the shortcuts that are there now, so that
// switching the folder off and on again leaves a new one out.
func TestNewLinkListsTheShortcutsOfNow(t *testing.T) {
	e := documents(t, "Ma musique", "Mes images")
	e.writeRules("My Music") // of an earlier link
	if _, err := e.runner.PreviewLink(context.Background(), e.link()); err != nil {
		t.Fatal(err)
	}
	if got := engine.ShortcutRuleNames([]byte(e.filtersContent())); !slices.Equal(got, []string{"Ma musique", "Mes images"}) {
		t.Fatalf("listed: %q", got)
	}
	gone := documents(t)
	gone.writeRules("My Music")
	if _, err := gone.runner.PreviewLink(context.Background(), gone.link()); err != nil {
		t.Fatal(err)
	}
	if got := gone.filtersContent(); got != "- *.tmp\n" {
		t.Fatalf("no shortcut any more:\n%s", got)
	}
}
