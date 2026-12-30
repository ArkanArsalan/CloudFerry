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

// A shortcut that the filters of the link do not leave out stops the run.
func TestSyncStopsOnAShortcutWithoutRules(t *testing.T) {
	e := documents(t, "My Music")
	_, err := e.runner.Sync(context.Background(), e.req)
	var im *engine.InnerMountError
	if !errors.As(err, &im) || !slices.Equal(im.Mounts, []string{filepath.Join(e.req.Local, "My Music")}) {
		t.Fatalf("err = %v", err)
	}
	e.notStarted()
}

// With the rules in its filters the run goes on, and says what it leaves out,
// also after the shortcut itself is gone.
func TestSyncLeavesOutShortcutsAndSaysSo(t *testing.T) {
	for _, names := range [][]string{{"My Music", "My Pictures"}, nil} {
		e := documents(t, names...)
		if err := os.WriteFile(e.req.FiltersFile, engine.AddShortcutRules([]byte("- *.tmp\n")), 0o600); err != nil { // as the first link wrote them
			t.Fatal(err)
		}
		res := e.sync(context.Background())
		if res.Outcome != engine.OK || !slices.Equal(res.Skipped, []string{"My Music", "My Pictures", "My Videos"}) {
			t.Fatalf("%v: %v skipped %v", names, res.Outcome, res.Skipped)
		}
	}
}

// Rules for the shortcuts do not let another junction or mounted folder in.
func TestSyncStillStopsOnOtherMounts(t *testing.T) {
	e := documents(t, "My Music")
	other := filepath.Join(e.req.Local, "sub", "My Music")
	e.runner.InnerMounts = func(string) ([]string, error) {
		return []string{filepath.Join(e.req.Local, "My Music"), other}, nil
	}
	if err := os.WriteFile(e.req.FiltersFile, engine.ShortcutRules(), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := e.runner.Sync(context.Background(), e.req)
	var im *engine.InnerMountError
	if !errors.As(err, &im) || !slices.Equal(im.Mounts, []string{other}) {
		t.Fatalf("err = %v", err)
	}
	e.notStarted()
}

// A check that cannot be made refuses, at a run and at both steps of a link.
func TestUnknownShortcutsRefuse(t *testing.T) {
	e := documents(t, "My Music")
	e.runner.Shortcuts = func(string) ([]string, error) { return nil, errors.New("cannot look") }
	if err := os.WriteFile(e.req.FiltersFile, engine.ShortcutRules(), 0o600); err != nil {
		t.Fatal(err)
	}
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
	e := documents(t, "My Pictures")
	if _, err := e.runner.PreviewLink(context.Background(), e.link()); err != nil {
		t.Fatal(err)
	}
	want := string(engine.ShortcutRules()) + "- *.tmp\n"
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
	if err != nil || res.Outcome != engine.OK || !slices.Contains(res.Skipped, "My Music") {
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
