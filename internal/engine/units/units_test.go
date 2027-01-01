package units

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// fake is the inner engine: it records requests and answers from a script.
type fake struct {
	reqs    []engine.Request
	answer  func(r engine.Request) (engine.Result, error)
	repairs []string
}

// daemonLike is New with the lister that a run on Windows needs and the daemon
// always gives. It lists the folders of this computer as those of the cloud, so
// that a run finds none new and none spelled apart.
func daemonLike(inner engine.Engine, local string) *Engine {
	u := New(inner)
	if engine.CaseBlind {
		u.Lister = mirrorLister(local)
	}
	return u
}

type mirrorLister string

func (l mirrorLister) ListDirs(context.Context, string) ([]string, error) {
	return dirNames(string(l), "")
}

func (f *fake) Sync(_ context.Context, r engine.Request) (engine.Result, error) {
	f.reqs = append(f.reqs, r)
	if f.answer != nil {
		return f.answer(r)
	}
	return engine.Result{}, nil
}
func (f *fake) PreviewLink(context.Context, engine.LinkRequest) (engine.Preview, error) {
	return engine.Preview{Same: 7}, nil
}
func (f *fake) ApplyLink(context.Context, engine.LinkRequest, engine.Preview) (engine.Result, error) {
	return engine.Result{Copied: 7}, nil
}
func (f *fake) RepairListings(d string) error              { f.repairs = append(f.repairs, d); return nil }
func (f *fake) RepairSupported(context.Context) bool       { return true }
func (f *fake) Version(context.Context) (string, error)    { return "v", nil }
func (f *fake) ConfigFile(context.Context) (string, error) { return "c", nil }

type env struct {
	base, local, work, trash, filters string
	req                               engine.Request
}

func newEnv(t *testing.T, folders ...string) *env {
	t.Helper()
	b := t.TempDir()
	e := &env{base: b, local: filepath.Join(b, "l"), work: filepath.Join(b, "w"), trash: filepath.Join(b, "t"),
		filters: filepath.Join(b, "f", "p.txt")}
	for _, f := range folders {
		os.MkdirAll(filepath.Join(e.local, f), 0o755)
	}
	os.MkdirAll(e.local, 0o755)
	os.MkdirAll(filepath.Dir(e.filters), 0o755)
	os.WriteFile(e.filters, []byte("+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n"), 0o600)
	e.req = engine.Request{Local: e.local, Dest: "remote:Pair", WorkDir: e.work, TrashRoot: e.trash,
		FiltersFile: e.filters, MaxDeletePercent: 25}
	return e
}

func (e *env) units(t *testing.T, rootOutcome string, folders ...Unit) {
	t.Helper()
	for i := range folders {
		folders[i].ID = FolderID(folders[i].Folder)
	}
	err := Store{e.work}.Save(State{Mode: ModeUnits, Root: Unit{ID: RootID, On: true, Linked: true, LastOutcome: rootOutcome}, Units: folders})
	if err != nil {
		t.Fatal(err)
	}
}

func on(name, last string) Unit { return Unit{Folder: name, On: true, Linked: true, LastOutcome: last} }

func TestWholeModePassThrough(t *testing.T) {
	e := newEnv(t)
	f := &fake{answer: func(engine.Request) (engine.Result, error) {
		return engine.Result{Outcome: engine.DeleteGuard, Copied: 2, Message: "m"}, nil
	}}
	e.req.ForceDeletes = true
	res, err := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if err != nil || res.Copied != 2 || res.Outcome != engine.DeleteGuard || res.Message != "m" {
		t.Fatalf("res %+v err %v", res, err)
	}
	if len(f.reqs) != 1 || !reflect.DeepEqual(f.reqs[0], e.req) {
		t.Fatalf("request changed: %+v vs %+v", f.reqs, e.req)
	}
	if _, err := os.Stat(filepath.Join(e.work, "units")); err == nil {
		t.Fatal("whole mode must not create anything")
	}
	if p, _ := New(f).PreviewLink(context.Background(), engine.LinkRequest{WorkDir: e.work}); p.Same != 7 {
		t.Fatal("PreviewLink not passed through")
	}
	if err := New(f).RepairListings(e.work); err != nil || len(f.repairs) != 1 || f.repairs[0] != e.work {
		t.Fatalf("repairs %v %v", f.repairs, err)
	}
}

func TestOrderRequestsAndFilters(t *testing.T) {
	// Only a disk that keeps capitals apart holds both "Work" and "work".
	blind := engine.CaseBlind
	engine.CaseBlind = false
	t.Cleanup(func() { engine.CaseBlind = blind })
	e := newEnv(t, "Work", "work", ".git", "My Docs")
	e.units(t, "", on("Work", ""), on("work", ""), on(".git", ""), on("My Docs", ""),
		Unit{Folder: "Off", On: false, Linked: true}, Unit{Folder: "Unlinked", On: true})
	os.WriteFile(e.filters, []byte("+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n- /Work/build\n- /Work/build/**\n- /top.log\n- /Docs/x\n"), 0o600)
	f := &fake{}
	if _, err := daemonLike(f, e.local).Sync(context.Background(), e.req); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range f.reqs {
		got = append(got, strings.TrimPrefix(r.Dest, "remote:Pair"))
	}
	want := []string{"", "/.git", "/My Docs", "/Work", "/work"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	w := f.reqs[3] // Work
	if w.Local != filepath.Join(e.local, "Work") || w.WorkDir != filepath.Join(e.work, "units", FolderID("Work")) ||
		w.MaxDeletePercent != 25 || w.FiltersFile == e.filters {
		t.Fatalf("work request %+v", w)
	}
	root := f.reqs[0]
	if root.Local != e.local || root.Dest != "remote:Pair" || root.WorkDir != filepath.Join(e.work, "units", "root") || root.TrashRoot != e.trash {
		t.Fatalf("root request %+v", root)
	}
	rb, _ := os.ReadFile(root.FiltersFile)
	if !strings.HasSuffix(string(rb), "- /top.log\n- /Docs/x\n- /*/\n- /*/**\n") || !strings.Contains(string(rb), "- /Work/build\n") {
		t.Fatalf("root filters:\n%s", rb)
	}
	wb, _ := os.ReadFile(w.FiltersFile)
	if string(wb) != "+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n- /build\n- /build/**\n" {
		t.Fatalf("Work filters:\n%s", wb)
	}
	if string(wb) == "" || FolderID("Work") == FolderID("work") || FolderID("a b") == FolderID("a_b") {
		t.Fatal("ids must be distinct")
	}
	// Untranslatable and self-matching rules are refused, nothing runs.
	for _, bad := range []string{"- /W*/x\n", "- /Work\n"} {
		os.WriteFile(e.filters, []byte(bad), 0o600)
		f.reqs = nil
		if _, err := daemonLike(f, e.local).Sync(context.Background(), e.req); !errors.Is(err, engine.ErrCannotRun) || len(f.reqs) != 0 {
			t.Fatalf("%q: err %v, ran %d", bad, err, len(f.reqs))
		}
	}
}

func TestDestJoin(t *testing.T) {
	for in, want := range map[string]string{"r:": "r:W", "r:p": "r:p/W", "r:p/": "r:p/W", "/abs/p": "/abs/p/W"} {
		if got := joinDest(in, "W"); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}

func TestMergeWithPrefixes(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", ""), on("B", ""))
	f := &fake{answer: func(r engine.Request) (engine.Result, error) {
		switch {
		case r.Local == e.local:
			return engine.Result{Copied: 1, Conflicts: []string{"r.txt"}, Duration: time.Second}, nil
		case strings.HasSuffix(r.Local, "A"):
			return engine.Result{Copied: 2, Deleted: 1, Renamed: 1, Duration: time.Second, Conflicts: []string{"d/x.txt"},
				Transfers: []engine.Transfer{{Op: engine.OpConflict, Path: "x.txt", Copy: "x.conflict1.txt"}},
				Errors:    []string{"boom"}, ErrorPaths: []string{"d/e.txt"}, Skipped: []string{"s"}}, nil
		}
		return engine.Result{Outcome: engine.Retryable, ExitCode: 1, Message: "temporary", WouldDelete: []string{"w"}, Duration: time.Second}, nil
	}}
	res, err := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Copied != 3 || res.Deleted != 1 || res.Renamed != 1 || res.Duration != 3*time.Second {
		t.Fatalf("sums %+v", res)
	}
	if !reflect.DeepEqual(res.Conflicts, []string{"r.txt", "A/d/x.txt"}) || !reflect.DeepEqual(res.WouldDelete, []string{"B/w"}) ||
		!reflect.DeepEqual(res.Errors, []string{"A/boom"}) || !reflect.DeepEqual(res.ErrorPaths, []string{"A/d/e.txt"}) || !reflect.DeepEqual(res.Skipped, []string{"A/s"}) ||
		res.Transfers[0].Path != "A/x.txt" || res.Transfers[0].Copy != "A/x.conflict1.txt" {
		t.Fatalf("prefixes %+v", res)
	}
	if res.Outcome != engine.Retryable || res.Message != "folder B: temporary" {
		t.Fatalf("outcome %v %q", res.Outcome, res.Message)
	}
	st, _ := Store{e.work}.Load()
	if st.Units[1].LastOutcome != "Retryable" || st.Units[0].LastOutcome != "OK" || st.Root.LastOutcome != "OK" {
		t.Fatalf("state %+v", st)
	}
	// Severity: Fatal beats DeleteGuard regardless of order.
	var m merger
	m.add("", "root", engine.Result{Outcome: engine.Fatal})
	m.add("A", "A", engine.Result{Outcome: engine.DeleteGuard})
	if m.result().Outcome != engine.Fatal {
		t.Fatal("severity")
	}
	if !(severity(engine.NeedsRelink) > severity(engine.NeedsRepair) && severity(engine.NeedsRepair) > severity(engine.AccessCheckFailed) &&
		severity(engine.AccessCheckFailed) > severity(engine.DeleteGuard) && severity(engine.DeleteGuard) > severity(engine.Retryable) &&
		severity(engine.Retryable) > severity(engine.LockHeld) && severity(engine.LockHeld) > severity(engine.OK)) {
		t.Fatal("severity order")
	}
}

func TestAuthStopsTheRest(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", ""), on("B", ""))
	f := &fake{answer: func(r engine.Request) (engine.Result, error) {
		if strings.HasSuffix(r.Local, "A") {
			return engine.Result{Outcome: engine.AuthRequired, Message: "sign in"}, nil
		}
		return engine.Result{Copied: 1}, nil
	}}
	res, _ := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if res.Outcome != engine.AuthRequired || len(f.reqs) != 2 || res.Copied != 1 {
		t.Fatalf("%+v ran %d", res, len(f.reqs))
	}
}

func TestForceOnlyForGuardBlockedUnits(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "DeleteGuard", on("A", "DeleteGuard"), on("B", "Retryable"))
	f := &fake{}
	e.req.ForceDeletes = true
	if _, err := daemonLike(f, e.local).Sync(context.Background(), e.req); err != nil {
		t.Fatal(err)
	}
	force := map[string]bool{}
	for _, r := range f.reqs {
		force[filepath.Base(r.Local)] = r.ForceDeletes
	}
	if !force["l"] || !force["A"] || force["B"] {
		t.Fatalf("force %v", force)
	}
	// Without a confirmation nobody gets it, and a unit that passed loses its flag next time.
	e.units(t, "", on("A", "DeleteGuard"))
	f.reqs = nil
	e.req.ForceDeletes = false
	e.req.UserStarted = true // an automatic run would skip A; this one retries it, guarded
	daemonLike(f, e.local).Sync(context.Background(), e.req)
	for _, r := range f.reqs {
		if r.ForceDeletes {
			t.Fatal("force without confirmation")
		}
	}
	e.req.ForceDeletes = true
	f.reqs = nil
	daemonLike(f, e.local).Sync(context.Background(), e.req) // A was OK after the previous run
	for _, r := range f.reqs {
		if r.ForceDeletes {
			t.Fatalf("force given to %s although its last outcome was OK", r.Local)
		}
	}
}

func TestMissingFolderFailsOthersRun(t *testing.T) {
	e := newEnv(t, "B", "C")
	e.units(t, "", on("A", ""), on("B", ""), on("C", ""))
	f := &fake{answer: func(r engine.Request) (engine.Result, error) {
		if strings.HasSuffix(r.Local, "C") { // folder missing in the cloud
			return engine.Result{Outcome: engine.AccessCheckFailed, Message: "no marker"}, nil
		}
		return engine.Result{}, nil
	}}
	res, err := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if err != nil || len(f.reqs) != 3 { // root, B, C; A never reaches the engine
		t.Fatalf("err %v ran %d", err, len(f.reqs))
	}
	if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 2 ||
		!strings.Contains(res.Message, "folder A is missing on this computer; switch it off or restore it") ||
		!strings.Contains(res.Message, "folder C is missing on this computer or in the cloud") {
		t.Fatalf("%v %q", res.Outcome, res.Message)
	}
	for _, r := range f.reqs {
		if strings.HasSuffix(r.Local, "A") {
			t.Fatal("missing folder was synced")
		}
	}
}

func TestTrashPairRelativeAndRestore(t *testing.T) {
	e := newEnv(t, "Work")
	e.units(t, "", on("Work", ""))
	f := &fake{answer: func(r engine.Request) (engine.Result, error) {
		if filepath.Base(r.Local) != "Work" {
			return engine.Result{}, nil
		}
		d := filepath.Join(r.TrashRoot, "20240101T000000Z-1", "sub")
		os.MkdirAll(d, 0o700)
		os.WriteFile(filepath.Join(d, "a.txt"), []byte("old"), 0o600)
		os.MkdirAll(filepath.Join(r.TrashRoot, "20240101T000000Z-2"), 0o700) // empty run dir
		return engine.Result{Deleted: 1, TrashDir: filepath.Join(r.TrashRoot, "20240101T000000Z-1")}, nil
	}}
	res, err := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if err != nil || res.Errors != nil {
		t.Fatalf("%v %+v", err, res)
	}
	tr := trash.Trash{Root: e.trash}
	items, err := tr.List()
	if err != nil || len(items) != 1 || items[0].Path != "Work/sub/a.txt" {
		t.Fatalf("items %+v err %v", items, err)
	}
	if res.TrashDir != filepath.Join(e.trash, items[0].RunID) {
		t.Fatalf("TrashDir %q", res.TrashDir)
	}
	as, err := tr.Restore(items[0], e.local)
	if err != nil || as != filepath.Join(e.local, "Work", "sub", "a.txt") {
		t.Fatalf("restored %q %v", as, err)
	}
	if b, _ := os.ReadFile(as); string(b) != "old" {
		t.Fatal("content")
	}
}

func TestRepairAndLinkInUnitsMode(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", "NeedsRepair"), on("B", "OK"))
	f := &fake{}
	if err := New(f).RepairListings(e.work); err != nil || len(f.repairs) != 1 || f.repairs[0] != filepath.Join(e.work, "units", FolderID("A")) {
		t.Fatalf("%v %v", f.repairs, err)
	}
	_, err := New(f).PreviewLink(context.Background(), engine.LinkRequest{WorkDir: e.work})
	if err == nil || !strings.Contains(err.Error(), "folder by folder") {
		t.Fatalf("%v", err)
	}
	if _, err := New(f).ApplyLink(context.Background(), engine.LinkRequest{WorkDir: e.work}, engine.Preview{}); err == nil {
		t.Fatal("ApplyLink must refuse")
	}
	fi, _ := os.Stat(filepath.Join(e.work, "units", "state.json"))
	if fi.Mode().Perm() != 0o600 && runtime.GOOS != "windows" { // Windows has no such bits
		t.Fatalf("mode %v", fi.Mode())
	}
}

// guardAnswer: everything is fine except A, which the guard stops (unless forced).
func guardAnswer(r engine.Request) (engine.Result, error) {
	if strings.HasSuffix(r.Local, "A") && !r.ForceDeletes {
		return engine.Result{Outcome: engine.DeleteGuard, Message: "too many deletes", WouldDelete: []string{"x.txt"}}, nil
	}
	return engine.Result{Copied: 1}, nil
}

func ran(f *fake) map[string]engine.Request {
	m := map[string]engine.Request{}
	for _, r := range f.reqs {
		m[filepath.Base(r.Local)] = r
	}
	return m
}

func TestPartlyBlockedOthersKeepSyncing(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", ""), on("B", ""))
	f := &fake{answer: guardAnswer}
	res, _ := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 || res.Blocked[0].Folder != "A" ||
		res.Blocked[0].Outcome != engine.DeleteGuard || !strings.Contains(res.Message, "folder A needs you: too many deletes") ||
		res.Copied != 2 || len(res.WouldDelete) != 1 {
		t.Fatalf("%+v", res)
	}
	// Whole pair with nothing OK stays a plain guard stop.
	e.units(t, "DeleteGuard")
	f2 := &fake{answer: func(engine.Request) (engine.Result, error) {
		return engine.Result{Outcome: engine.DeleteGuard}, nil
	}}
	if res, _ := daemonLike(f2, e.local).Sync(context.Background(), e.req); res.Outcome != engine.DeleteGuard {
		t.Fatalf("root alone: %v", res.Outcome)
	}
}

func TestAutomaticRunSkipsBlockedUnit(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", ""), on("B", ""))
	f := &fake{answer: guardAnswer}
	daemonLike(f, e.local).Sync(context.Background(), e.req) // trips A
	f.reqs = nil
	res, _ := daemonLike(f, e.local).Sync(context.Background(), e.req) // automatic
	if _, hit := ran(f)["A"]; hit || len(f.reqs) != 2 {
		t.Fatalf("blocked unit was run again: %d runs", len(f.reqs))
	}
	if res.Outcome != engine.PartlyBlocked || !strings.Contains(res.Message, "too many deletes") {
		t.Fatalf("%v %q", res.Outcome, res.Message)
	}
	// Sync now retries it, guarded and not forced.
	f.reqs = nil
	e.req.UserStarted = true
	daemonLike(f, e.local).Sync(context.Background(), e.req)
	if a, hit := ran(f)["A"]; !hit || a.ForceDeletes {
		t.Fatalf("user run: ran %v force %v", hit, a.ForceDeletes)
	}
}

func TestConfirmForcesOnlyTheBlockedUnit(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", "DeleteGuard"), on("B", ""))
	f := &fake{answer: guardAnswer}
	e.req.UserStarted, e.req.ForceDeletes = true, true
	res, _ := daemonLike(f, e.local).Sync(context.Background(), e.req)
	r := ran(f)
	if !r["A"].ForceDeletes || r["B"].ForceDeletes || r["l"].ForceDeletes {
		t.Fatalf("force: A %v B %v root %v", r["A"].ForceDeletes, r["B"].ForceDeletes, r["l"].ForceDeletes)
	}
	if res.Outcome != engine.OK {
		t.Fatalf("%v", res.Outcome)
	}
	// Cleared: the next automatic run runs A normally.
	f.reqs = nil
	e.req.UserStarted, e.req.ForceDeletes = false, false
	daemonLike(f, e.local).Sync(context.Background(), e.req)
	if _, hit := ran(f)["A"]; !hit {
		t.Fatal("A should run again after an OK")
	}
}

// A targeted run (Only) with a blocked unit: the blocked unit is never run,
// is still reported, and the pair is not blocked (also when Only names only it).
func TestOnlyWithBlockedUnit(t *testing.T) {
	e := newEnv(t, "A", "B")
	e.units(t, "", on("A", "DeleteGuard"), on("B", ""))
	f := &fake{answer: guardAnswer}
	e.req.Only = []string{"B"}
	res, _ := daemonLike(f, e.local).Sync(context.Background(), e.req)
	if _, hit := ran(f)["A"]; hit || res.Outcome != engine.PartlyBlocked || len(res.Blocked) != 1 {
		t.Fatalf("Only B: ran A %v, %+v", hit, res)
	}
	f.reqs = nil
	e.req.Only = []string{"A"} // the blocked folder is the only one with changes
	res, _ = daemonLike(f, e.local).Sync(context.Background(), e.req)
	if len(f.reqs) != 0 || res.Outcome != engine.PartlyBlocked {
		t.Fatalf("Only A: %d runs, %v", len(f.reqs), res.Outcome)
	}
}
