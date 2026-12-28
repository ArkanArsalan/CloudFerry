package units

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// twins is the cloud of a pair that can hold two folders of one name. names is
// what the cloud folder lists; path is the reason its own path is doubled.
type twins struct {
	names []string
	path  string
}

func (c *twins) ListDirs(context.Context, string) ([]string, error) { return c.names, nil }
func (c *twins) TwinName(_, name string) string                     { return "two " + name }
func (c *twins) TwinPath(_ context.Context, dest string) (string, error) {
	if c.path != "" {
		return c.path, nil
	}
	n := 0
	for _, x := range c.names {
		if dest == "remote:Pair/"+x {
			n++
		}
	}
	if n > 1 {
		return "two " + strings.TrimPrefix(dest, "remote:Pair/"), nil
	}
	return "", nil
}

// noTwins is a cloud that cannot (iCloud, OneDrive), with the same listing.
type noTwins struct{ fakeLister }

func (noTwins) TwinName(string, string) string                   { return "" }
func (noTwins) TwinPath(context.Context, string) (string, error) { return "", nil }

// linkSpy records the links the engine was asked for.
type linkSpy struct {
	fake
	links []string
}

func (f *linkSpy) PreviewLink(_ context.Context, r engine.LinkRequest) (engine.Preview, error) {
	f.links = append(f.links, "preview "+r.Dest)
	return engine.Preview{}, nil
}
func (f *linkSpy) ApplyLink(_ context.Context, r engine.LinkRequest, _ engine.Preview) (engine.Result, error) {
	f.links = append(f.links, "apply "+r.Dest)
	return engine.Result{}, nil
}

func linkOf(e *env) engine.LinkRequest {
	return engine.LinkRequest{Local: e.local, Dest: e.req.Dest, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
}

func wantRefusal(t *testing.T, err error, text string) {
	t.Helper()
	var rf Refusal
	if !errors.As(err, &rf) || !strings.Contains(err.Error(), text) {
		t.Fatalf("want a refusal with %q, got %v", text, err)
	}
}

func TestSwitchOnRefusesATwinBeforeMakingTheFolder(t *testing.T) {
	for name, c := range map[string]struct {
		cloud *twins
		want  string
	}{
		"the folder":       {&twins{names: []string{"Docs", "Docs"}}, "two Docs"},
		"the cloud folder": {&twins{names: []string{"Docs"}, path: "two Pair"}, "two Pair"},
	} {
		e := newEnv(t)
		e.units(t, "", Unit{Folder: "Docs"})
		f := &linkSpy{}
		m := &Manager{Inner: f, Lister: c.cloud}
		_, err := m.SwitchOnPreview(context.Background(), linkOf(e), "Docs")
		t.Log(name)
		wantRefusal(t, err, c.want)
		if _, err := os.Lstat(filepath.Join(e.local, "Docs")); err == nil || len(f.links) != 0 {
			t.Fatalf("%s: something was changed (links %v)", name, f.links)
		}
	}
}

func TestEnableRefusesTwinsBeforeAnyLink(t *testing.T) {
	for name, c := range map[string]struct {
		cloud *twins
		off   []string
		want  string
	}{
		"a folder":          {cloud: &twins{names: []string{"A", "B", "B"}}, want: "two B"},
		"the cloud folder":  {cloud: &twins{names: []string{"A"}, path: "two Pair"}, want: "two Pair"},
		"a folder left off": {cloud: &twins{names: []string{"A", "B", "B"}}, off: []string{"B"}},
	} {
		e := newEnv(t, "A")
		f := &linkSpy{}
		m := &Manager{Inner: f, Lister: c.cloud}
		_, err := m.EnableFolders(context.Background(), linkOf(e), c.off, func(context.Context) error { return nil })
		t.Log(name)
		if c.want == "" {
			if err != nil {
				t.Fatal(err)
			}
			continue
		}
		wantRefusal(t, err, c.want)
		if ents, _ := os.ReadDir(e.work); len(ents) != 0 || len(f.links) != 0 {
			t.Fatalf("%s: links %v, work %v", name, f.links, ents)
		}
		if _, err := os.Lstat(unitFiltersPath(e.filters, RootID)); err == nil {
			t.Fatalf("%s: filters were written", name)
		}
	}
}

// A full sync lists the top folders anyway: a switched-on folder that is now
// there twice is stopped without being synced, and the others go on.
func TestSyncStopsAFolderThatBecameATwin(t *testing.T) {
	e := newEnv(t, "Docs", "Other")
	e.units(t, "", on("Docs", ""), on("Other", ""))
	cloud := &twins{names: []string{"Docs", "Docs", "Other", "New", "New"}}
	f := &linkSpy{}
	run := func(req engine.Request) (engine.Result, string) {
		t.Helper()
		f.reqs, f.links = nil, nil
		u := New(f)
		u.Lister = cloud
		res, err := u.Sync(context.Background(), req)
		if err != nil {
			t.Fatal(err)
		}
		var ran []string
		for _, r := range f.reqs {
			ran = append(ran, strings.TrimPrefix(r.Dest, "remote:Pair"))
		}
		return res, strings.Join(ran, ",")
	}
	res, ran := run(e.req)
	if res.Outcome != engine.PartlyBlocked || ran != ",/Other" || len(res.Blocked) != 1 || res.Blocked[0].Folder != "Docs" ||
		res.Blocked[0].Outcome != engine.DuplicateNames || res.Blocked[0].Reason != "two Docs" {
		t.Fatalf("%+v ran %q", res, ran)
	}
	// A new folder that is a twin is not switched on, and nothing is tried.
	if _, err := os.Lstat(filepath.Join(e.local, "New")); err == nil || len(f.links) != 0 {
		t.Fatalf("the new twin was touched: %v", f.links)
	}
	user := e.req
	user.UserStarted = true
	if res, ran = run(user); res.Outcome != engine.PartlyBlocked || ran != ",/Other" {
		t.Fatalf("sync now: %+v ran %q", res, ran)
	}
	cloud.names = []string{"Docs", "Other"}
	if res, ran = run(user); res.Outcome != engine.OK || ran != ",/Docs,/Other" {
		t.Fatalf("after the rename: %+v ran %q", res, ran)
	}
}

func TestSyncIgnoresTwinsWhereTheCloudCannotHaveThem(t *testing.T) {
	e := newEnv(t, "Docs")
	e.units(t, "", on("Docs", ""))
	f := &linkSpy{}
	u := New(f)
	u.Lister = noTwins{fakeLister{"Docs", "Docs"}}
	res, err := u.Sync(context.Background(), e.req)
	if err != nil || res.Outcome != engine.OK || len(f.reqs) != 2 {
		t.Fatalf("%+v %v %d", res, err, len(f.reqs))
	}
}

func TestHomeSyncStopsATwin(t *testing.T) {
	home := t.TempDir()
	os.Mkdir(filepath.Join(home, "Docs"), 0o755)
	e := newEnv(t)
	docs := filepath.Join(home, "Docs")
	st := State{Mode: ModeUnits, HomeMode: true, Baselined: true, Root: Unit{ID: RootID},
		Units: []Unit{{Folder: "Docs", ID: FolderID("Docs"), On: true, Linked: true, Home: docs}}}
	if err := (Store{e.work}).Save(st); err != nil {
		t.Fatal(err)
	}
	f := &linkSpy{}
	u := New(f)
	u.HomeDir, u.HomeCheck = home, func(string, string) (string, error) { return docs, nil }
	u.Lister = &twins{names: []string{"Docs", "Docs", "New", "New"}}
	res, err := u.Sync(context.Background(), e.req)
	if err != nil || res.Outcome != engine.DuplicateNames || res.Message != "folder Docs needs you: two Docs" || len(f.reqs) != 0 {
		t.Fatalf("%+v %v %d", res, err, len(f.reqs))
	}
	got, err := Store{e.work}.Load()
	if err != nil || !contains(got.Held, "New") || len(f.links) != 0 {
		t.Fatalf("new twin: held %v links %v %v", got.Held, f.links, err)
	}
	if _, err := os.Lstat(filepath.Join(home, "New")); err == nil {
		t.Fatal("a folder was made for a twin")
	}
}

func TestHomeSwitchOnRefusesATwinBeforeMakingTheFolder(t *testing.T) {
	home := t.TempDir()
	e := newEnv(t)
	if err := (Store{e.work}).Save(State{Mode: ModeUnits, HomeMode: true, Root: Unit{ID: RootID}}); err != nil {
		t.Fatal(err)
	}
	f := &linkSpy{}
	m := &Manager{Inner: f, Lister: &twins{names: []string{"Docs", "Docs"}}, HomeDir: home,
		HomeCheck: func(string, name string) (string, error) { return filepath.Join(home, name), nil }}
	_, err := m.HomePreview(context.Background(), linkOf(e), "Docs")
	wantRefusal(t, err, "two Docs")
	if _, err := os.Lstat(filepath.Join(home, "Docs")); err == nil || len(f.links) != 0 {
		t.Fatalf("something was changed (%v)", f.links)
	}
}

// enableDup ends the first link of one folder on a duplicate, after it already
// moved a replaced file into the trash.
type enableDup struct{ dupLink }

func (f *enableDup) PreviewLink(context.Context, engine.LinkRequest) (engine.Preview, error) {
	return engine.Preview{}, nil
}
func (f *enableDup) ApplyLink(ctx context.Context, r engine.LinkRequest, p engine.Preview) (engine.Result, error) {
	if !strings.HasSuffix(r.Dest, "/Dup") {
		return engine.Result{}, nil
	}
	return f.dupLink.ApplyLink(ctx, r, p)
}

func TestEnableWithDuplicateKeepsTheTrash(t *testing.T) {
	e := newEnv(t, "Dup")
	m := &Manager{Inner: &enableDup{}, Lister: fakeLister{"Dup"}}
	_, err := m.EnableFolders(context.Background(), linkOf(e), nil, func(context.Context) error { return nil })
	var le *LinkError
	if !errors.As(err, &le) {
		t.Fatalf("%v", err)
	}
	found, _ := filepath.Glob(filepath.Join(e.trash, "*", "Dup", "old.txt"))
	if len(found) != 1 {
		t.Fatalf("trash not adopted: %v", found)
	}
}

// After a stop for two equal names the run may have moved files to the trash,
// so nothing claims otherwise; the reason is said once, as our own.
func TestLinkFailedForDuplicateNames(t *testing.T) {
	for outcome, claims := range map[engine.Outcome]bool{engine.DuplicateNames: false, engine.Fatal: true} {
		res := engine.Result{Outcome: outcome, Message: dupWhy, Errors: []string{"x.txt: Duplicate object found"}}
		got := linkFailed("folder D", res, nil).Error()
		if strings.Contains(got, "No file was deleted") != claims || strings.Contains(got, "rclone said") != claims {
			t.Errorf("%v: %s", outcome, got)
		}
		if !claims && got != fmt.Sprintf("folder D: the link failed (DuplicateNames: %s)", dupWhy) {
			t.Errorf("%s", got)
		}
	}
}
