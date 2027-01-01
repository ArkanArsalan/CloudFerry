package units

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// realPair is a whole-mode pair linked with the real rclone between two temp
// directories (private empty config, scrubbed environment, no remote names).
type realPair struct {
	t                  *testing.T
	r                  *rclonecmd.Runner
	local, remote      string
	pr                 engine.LinkRequest
	m                  *Manager
	ctx                context.Context
	trashDir, workDir  string
	filters, pairTrash string
}

func newRealPair(t *testing.T, folders ...string) *realPair {
	t.Helper()
	bin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone not installed")
	}
	base := t.TempDir()
	for _, kv := range []string{"HOME=home", "XDG_CONFIG_HOME=xdg", "XDG_CACHE_HOME=cache", "XDG_DATA_HOME=data",
		"USERPROFILE=home", "APPDATA=appdata", "LOCALAPPDATA=localappdata"} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, filepath.Join(base, v))
	}
	os.MkdirAll(filepath.Join(base, "home"), 0o700)
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "RCLONE_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	cfg := filepath.Join(base, "rc.conf")
	os.WriteFile(cfg, nil, 0o600)
	if out, err := exec.Command(bin, "--config", cfg, "listremotes").Output(); err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("SAFETY: listremotes must print nothing: %q %v", out, err)
	}
	p := &realPair{t: t, local: filepath.Join(base, "l"), remote: filepath.Join(base, "r"), ctx: context.Background(),
		workDir: filepath.Join(base, "w"), pairTrash: filepath.Join(base, "t"), filters: filepath.Join(base, "f", "p.txt")}
	p.r = &rclonecmd.Runner{RclonePath: bin, RcloneConfig: cfg, StopTimeout: 10 * time.Second}
	p.m = &Manager{Inner: p.r, Lister: p.r}
	os.MkdirAll(filepath.Dir(p.filters), 0o755)
	if err := rclonecmd.WriteFilters(p.filters, []string{".cloudferry-*", "*.tmp"}); err != nil {
		t.Fatal(err)
	}
	p.pr = engine.LinkRequest{Local: p.local, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash, FiltersFile: p.filters}
	for _, side := range []string{p.local, p.remote} {
		os.MkdirAll(side, 0o755)
		p.put(side, "root.txt", "r")
		for _, f := range folders {
			p.put(side, f+"/keep.txt", "k-"+f)
			p.put(side, f+"/old.txt", "o-"+f)
		}
	}
	// A whole-mode link, then the pair is in sync.
	pv, err := p.r.PreviewLink(p.ctx, p.pr)
	if err == nil {
		_, err = p.r.ApplyLink(p.ctx, p.pr, pv)
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *realPair) put(side, rel, content string) {
	p.t.Helper()
	f := filepath.Join(side, filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(f), 0o755)
	if err := os.WriteFile(f, []byte(content), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

func (p *realPair) read(side, rel string) string {
	b, _ := os.ReadFile(filepath.Join(side, filepath.FromSlash(rel)))
	return string(b)
}

func (p *realPair) exists(side, rel string) bool {
	_, err := os.Lstat(filepath.Join(side, filepath.FromSlash(rel)))
	return err == nil
}

// syncWhole is the whole-pair sync the API runs first; it must end OK.
func (p *realPair) syncWhole(ctx context.Context) error {
	res, err := p.r.Sync(ctx, engine.Request{Local: p.local, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash,
		FiltersFile: p.filters, MaxDeletePercent: 50})
	if err != nil || res.Outcome != engine.OK {
		return errors.New("whole sync failed: " + res.Message)
	}
	return nil
}

func (p *realPair) sync(t *testing.T) engine.Result {
	t.Helper()
	res, err := daemonLike(p.r, p.local).Sync(p.ctx, engine.Request{Local: p.local, Dest: p.remote, WorkDir: p.workDir, TrashRoot: p.pairTrash,
		FiltersFile: p.filters, MaxDeletePercent: 50})
	if err != nil || res.Outcome != engine.OK {
		t.Fatalf("units sync: %v %+v", err, res)
	}
	return res
}

func (p *realPair) mode(t *testing.T) string {
	t.Helper()
	st, err := Store{p.workDir}.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st.Mode
}

func hasWholeListings(workDir string) bool {
	m, _ := filepath.Glob(filepath.Join(workDir, "*.lst"))
	return len(m) > 0
}

func (p *realPair) enable(off ...string) (EnableResult, error) {
	return p.m.EnableFolders(p.ctx, p.pr, off, p.syncWhole)
}

// TestEnableMovesNothingAndRefusesDifferences: with identical sides, enabling
// copies, renames and deletes nothing and the whole-pair state is kept aside;
// when the sides differ it is refused naming the folder and the pair stays in
// whole mode with its listings and every file untouched.
func TestEnableMovesNothingAndRefusesDifferences(t *testing.T) {
	p := newRealPair(t, "Work", "Photos")
	// A difference the whole sync cannot fix before the preview: a file that
	// appears after the sync, inside the preview window (here: in the sync's
	// filters-ignored name space is not enough, so use a syncWhole that adds it).
	addLate := func(ctx context.Context) error {
		if err := p.syncWhole(ctx); err != nil {
			return err
		}
		p.put(p.local, "Photos/late.txt", "late")
		return nil
	}
	_, err := p.m.EnableFolders(p.ctx, p.pr, nil, addLate)
	var rf Refusal
	if !errors.As(err, &rf) || !strings.Contains(err.Error(), "folder Photos") || !strings.Contains(err.Error(), "late.txt") {
		t.Fatalf("want a refusal naming the folder and file, got %v", err)
	}
	if p.mode(t) != ModeWhole || !hasWholeListings(p.workDir) {
		t.Fatal("whole mode must be intact after a refusal")
	}
	if p.exists(p.remote, "Photos/late.txt") || p.read(p.local, "Photos/late.txt") != "late" || p.read(p.remote, "Work/old.txt") != "o-Work" {
		t.Fatal("a refused enable moved a file")
	}
	// Now the sides are made identical again and enable works.
	os.Remove(filepath.Join(p.local, "Photos", "late.txt"))
	before := map[string]string{}
	for _, rel := range []string{"root.txt", "Work/keep.txt", "Work/old.txt", "Photos/keep.txt"} {
		before[rel] = p.read(p.local, rel)
	}
	res, err := p.enable("Photos")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(res.Linked, ",") != "Work" || strings.Join(res.Off, ",") != "Photos" || res.WholeKept == "" {
		t.Fatalf("result %+v", res)
	}
	if p.mode(t) != ModeUnits || hasWholeListings(p.workDir) {
		t.Fatal("not in folder mode, or the whole listings are still in place")
	}
	if m, _ := filepath.Glob(filepath.Join(res.WholeKept, "*.lst")); len(m) == 0 {
		t.Fatal("the whole-pair listings were not kept aside")
	}
	for rel, c := range before {
		if p.read(p.local, rel) != c || p.read(p.remote, rel) != c {
			t.Fatalf("%s changed", rel)
		}
	}
	if items, _ := (trash.Trash{Root: p.pairTrash}).List(); len(items) != 0 {
		t.Fatalf("enable trashed %+v", items)
	}
	p.sync(t) // the units sync fine
	if _, err := p.enable(); err == nil || !errors.As(err, &rf) {
		t.Fatalf("enabling twice: %v", err)
	}
}

// failApply makes the link of one folder fail, like a crash half-way.
type failApply struct {
	engine.Engine
	folder string
}

func (f failApply) ApplyLink(ctx context.Context, req engine.LinkRequest, pv engine.Preview) (engine.Result, error) {
	if strings.HasSuffix(req.Local, string(filepath.Separator)+f.folder) {
		return engine.Result{}, errors.New("simulated failure")
	}
	return f.Engine.ApplyLink(ctx, req, pv)
}

// TestFailedEnableKeepsWholeAndRetryUsesFreshWorkdirs: a failure after some
// units were linked leaves whole mode as it was; a retry moves the leftover
// unit work dirs aside instead of reusing them.
func TestFailedEnableKeepsWholeAndRetryUsesFreshWorkdirs(t *testing.T) {
	p := newRealPair(t, "Aaa", "Zzz")
	failing := &Manager{Inner: failApply{p.r, "Zzz"}, Lister: p.r}
	if _, err := failing.EnableFolders(p.ctx, p.pr, nil, p.syncWhole); err == nil || !strings.Contains(err.Error(), "still syncs as a whole") {
		t.Fatalf("want a failure, got %v", err)
	}
	if p.mode(t) != ModeWhole || !hasWholeListings(p.workDir) {
		t.Fatal("whole mode not intact after a failed enable")
	}
	if err := p.syncWhole(p.ctx); err != nil {
		t.Fatalf("the whole sync does not work after a failed enable: %v", err)
	}
	leftover := unitWorkDir(p.workDir, FolderID("Aaa"))
	if m, _ := filepath.Glob(filepath.Join(leftover, "*.lst")); len(m) == 0 {
		t.Fatal("test setup: the first unit should have been linked before the failure")
	}
	if err := os.WriteFile(filepath.Join(leftover, "stale-marker"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(leftover, "stale-marker")); err == nil {
		t.Fatal("the old unit work dir was reused")
	}
	if m, _ := filepath.Glob(leftover + ".old-*"); len(m) != 1 {
		t.Fatalf("old work dir not kept aside: %v", m)
	} else if _, err := os.Stat(filepath.Join(m[0], "stale-marker")); err != nil {
		t.Fatal("the old work dir was not kept intact")
	}
	p.sync(t)
}

// TestSwitchOnAfterOffEditsDeletesNothingInCloud: files deleted or changed
// while a folder was off must not be replayed into the cloud (stale listings,
// D-040 Q3); the switch-on is a fresh link that keeps both sides' files.
func TestSwitchOnAfterOffEditsDeletesNothingInCloud(t *testing.T) {
	p := newRealPair(t, "Work")
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	if _, err := p.m.SwitchOff(p.pr, "Work", false); err != nil {
		t.Fatal(err)
	}
	// While off: delete locally, change a file on both sides differently, add files.
	os.Remove(filepath.Join(p.local, "Work", "old.txt"))
	p.put(p.local, "Work/keep.txt", "local edit")
	p.put(p.remote, "Work/keep.txt", "cloud edit")
	p.put(p.local, "Work/new-local.txt", "nl")
	p.put(p.remote, "Work/new-cloud.txt", "nc")
	pv, err := p.m.SwitchOnPreview(p.ctx, p.pr, "Work")
	if err != nil {
		t.Fatal(err)
	}
	if len(pv.Differ) != 1 || pv.Differ[0] != "keep.txt" || len(pv.OnlyLocal) != 1 || len(pv.OnlyRemote) != 2 {
		t.Fatalf("preview %+v", pv) // old.txt comes back from the cloud, new-cloud.txt too
	}
	if _, err := p.m.SwitchOnApply(p.ctx, p.pr, "Work", pv.Token); err != nil {
		t.Fatal(err)
	}
	p.sync(t)
	for rel, want := range map[string]string{"Work/old.txt": "o-Work", "Work/keep.txt": "cloud edit", "Work/new-cloud.txt": "nc", "Work/new-local.txt": "nl"} {
		if p.read(p.remote, rel) != want {
			t.Errorf("cloud %s = %q, want %q (nothing may be deleted or lost in the cloud)", rel, p.read(p.remote, rel), want)
		}
	}
	if p.read(p.local, "Work/old.txt") != "o-Work" {
		t.Error("the file deleted while off did not come back")
	}
	if m, _ := filepath.Glob(filepath.Join(p.local, "Work", "keep.local-copy*")); len(m) != 1 || p.read(filepath.Dir(m[0]), filepath.Base(m[0])) != "local edit" {
		t.Errorf("the local edit was not kept as a copy: %v", m)
	}
	if m, _ := filepath.Glob(unitWorkDir(p.workDir, FolderID("Work")) + ".old-*"); len(m) != 1 {
		t.Errorf("the old work dir was not kept aside: %v", m)
	}
}

// TestSwitchOnWorksForOneSidedFolders: a folder only in the cloud and one only
// on this computer can both be switched on.
func TestSwitchOnWorksForOneSidedFolders(t *testing.T) {
	p := newRealPair(t)
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	p.put(p.remote, "CloudOnly/c.txt", "c")
	p.put(p.local, "LocalOnly/l.txt", "l")
	for _, f := range []string{"CloudOnly", "LocalOnly"} {
		pv, err := p.m.SwitchOnPreview(p.ctx, p.pr, f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		if _, err := p.m.SwitchOnApply(p.ctx, p.pr, f, pv.Token); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
	}
	p.sync(t)
	if p.read(p.local, "CloudOnly/c.txt") != "c" || p.read(p.remote, "LocalOnly/l.txt") != "l" {
		t.Fatal("folders did not arrive on the other side")
	}
	if _, err := p.m.SwitchOnApply(p.ctx, p.pr, "LocalOnly", "x"); err == nil {
		t.Fatal("a folder that is on was switched on again")
	}
}

// TestSwitchOffKeepsCloudAndLocal: switching off never touches the cloud and
// keeps the local copy; with remove_local the folder goes to the trash as one
// run and can be restored; a failing trash changes nothing.
func TestSwitchOffKeepsCloudAndLocal(t *testing.T) {
	p := newRealPair(t, "Work", "Docs")
	if _, err := p.enable(); err != nil {
		t.Fatal(err)
	}
	res, err := p.m.SwitchOff(p.pr, "Work", false)
	if err != nil || res.RemovedLocal {
		t.Fatalf("%+v %v", res, err)
	}
	if p.read(p.local, "Work/keep.txt") != "k-Work" || p.read(p.remote, "Work/keep.txt") != "k-Work" {
		t.Fatal("switch-off changed a file")
	}
	if m, _ := filepath.Glob(unitWorkDir(p.workDir, FolderID("Work")) + ".old-*"); len(m) != 1 {
		t.Fatalf("work dir not moved aside: %v", m)
	}
	// Edits while off do not reach the cloud.
	os.Remove(filepath.Join(p.local, "Work", "old.txt"))
	p.sync(t)
	if p.read(p.remote, "Work/old.txt") != "o-Work" {
		t.Fatal("a deletion while off reached the cloud")
	}
	if _, err := p.m.SwitchOff(p.pr, "Work", false); err == nil {
		t.Fatal("switching off twice should be refused")
	}

	// remove_local: a trash that cannot be created refuses and changes nothing.
	bad := p.pr
	blocker := filepath.Join(filepath.Dir(p.pairTrash), "blocker")
	os.WriteFile(blocker, nil, 0o600)
	bad.TrashRoot = filepath.Join(blocker, "t")
	if _, err := p.m.SwitchOff(bad, "Docs", true); err == nil {
		t.Fatal("expected a refusal")
	}
	if st, _ := (Store{p.workDir}).Load(); st.Units[indexOf(st.Units, "Docs")].On != true || !p.exists(p.local, "Docs/keep.txt") {
		t.Fatal("a refused remove-local changed the folder or its state")
	}
	// remove_local for real.
	res, err = p.m.SwitchOff(p.pr, "Docs", true)
	if err != nil || !res.RemovedLocal || res.TrashRun == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if p.exists(p.local, "Docs") || p.read(p.remote, "Docs/keep.txt") != "k-Docs" {
		t.Fatal("local folder still there, or the cloud copy changed")
	}
	tr := trash.Trash{Root: p.pairTrash}
	items, _ := tr.List()
	var keep *trash.Item
	for i := range items {
		if items[i].Path == "Docs/keep.txt" {
			keep = &items[i]
		}
	}
	if keep == nil || keep.RunID != res.TrashRun {
		t.Fatalf("the folder is not in the trash as Docs/...: %+v", items)
	}
	if _, err := tr.Restore(*keep, p.local); err != nil || p.read(p.local, "Docs/keep.txt") != "k-Docs" {
		t.Fatalf("restore: %v", err)
	}
	p.sync(t) // Docs is off: nothing from it reaches the cloud, nothing is deleted there
	if p.read(p.remote, "Docs/old.txt") != "o-Docs" {
		t.Fatal("cloud copy lost")
	}
}

type fakeLister []string

func (f fakeLister) ListDirs(context.Context, string) ([]string, error) { return f, nil }

// TestFoldersListStates: where/state for whole and folder mode, ignore patterns.
func TestFoldersListStates(t *testing.T) {
	e := newEnv(t, "On", "Off", "New", "Gone", "x.tmp")
	pr := engine.LinkRequest{Local: e.local, Dest: "remote:Pair", WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
	m := &Manager{Lister: fakeLister{"On", "Off", "CloudNew", "x.tmp", "Cloudy"}}
	get := func() map[string]Folder {
		_, fs, err := m.List(context.Background(), pr)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]Folder{}
		for _, f := range fs {
			out[f.Name] = f
		}
		return out
	}
	mode, fs, err := m.List(context.Background(), pr)
	if err != nil || mode != ModeWhole {
		t.Fatalf("%v %v", mode, err)
	}
	for _, f := range fs {
		if f.State != "on" {
			t.Errorf("whole mode: %+v", f)
		}
	}
	e.units(t, "", on("On", "DeleteGuard"), Unit{Folder: "Off"}, on("Gone", ""), on("Cloudy", ""))
	got := get()
	want := map[string][2]string{ // name -> where, state
		"On": {"both", "on"}, "Off": {"both", "off"}, "New": {"local", "new"}, "Gone": {"local", "missing"},
		"CloudNew": {"cloud", "new"}, "Cloudy": {"cloud", "missing"},
	}
	if len(got) != len(want) {
		t.Fatalf("folders %v", got)
	}
	for n, w := range want {
		if got[n].Where != w[0] || got[n].State != w[1] {
			t.Errorf("%s = %+v, want %v", n, got[n], w)
		}
	}
	if got["On"].Outcome != "DeleteGuard" || got["Gone"].Reason == "" {
		t.Errorf("outcome/reason: %+v %+v", got["On"], got["Gone"])
	}
	if _, ok := got["x.tmp"]; ok {
		t.Error("an ignored folder is listed")
	}
}
