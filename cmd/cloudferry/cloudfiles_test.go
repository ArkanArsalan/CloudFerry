package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func content(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(b)
}

// SAFETY: the "cloud" is a temp directory behind a private alias remote. The
// pair syncs <cloud>/CF with a temp folder and is linked.
func cloudEnv(t *testing.T) (*testEnv, *api.Client) {
	t.Helper()
	e := newTestEnv(t)
	e.needRclone(t)
	writeFile(t, filepath.Join(e.remote, "CF", "docs", "a.txt"), "aaa")
	writeFile(t, filepath.Join(e.remote, "out", "b.txt"), "bb")
	writeFile(t, filepath.Join(e.remote, "out", "sub", "c.txt"), "c")
	writeFile(t, filepath.Join(e.remote, "out", "sub", ".cloudferry-marker"), "m")
	reportAsICloud(t, e)
	if code, out, errs := e.cf("link", "--yes", "t"); code != 0 {
		t.Fatalf("link: %d %s %s", code, out, errs)
	}
	stop, sock := e.startDaemon(t)
	t.Cleanup(func() { stop() })
	return e, &api.Client{SocketPath: sock}
}

func icloudTypeFake(real, kind string) fakeSpec {
	return fakeSpec{Kind: "icloudType", P: map[string]string{"real": real, "type": kind}}
}

// fakeICloudTypeRclone is the real rclone, except for the type it says the
// remote has.
func fakeICloudTypeRclone(f fakeRun) {
	if strings.Contains(" "+f.cmd()+" ", " listremotes --long ") {
		fmt.Println("testremote: " + f.P["type"])
		return
	}
	f.passOn()
}

// reportAsICloud runs the daemon with the real rclone, except that it names the
// private alias remote an iCloud one, as a delete needs (binProvider).
func reportAsICloud(t *testing.T, e *testEnv) {
	t.Helper()
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Fatal(err)
	}
	script := fakeProgram(t, e.root, "rclone-icloud", icloudTypeFake(real, "iclouddrive"))
	cfg := strings.Replace(content(e.cfg), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", script), 1)
	if err := os.WriteFile(e.cfg, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
}

func finish(t *testing.T, cl *api.Client, j api.CloudJob) api.CloudJob {
	t.Helper()
	waitCond(t, "the transfer", func() bool {
		l, err := cl.CloudJobs("t")
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range l {
			if x.ID == j.ID {
				j = x
			}
		}
		return j.State != api.JobQueued && j.State != api.JobRunning
	})
	return j
}

func runJob(t *testing.T, cl *api.Client, req api.CloudJobRequest) api.CloudJob {
	t.Helper()
	j, err := cl.CloudStartJob("t", req)
	if err != nil {
		t.Fatalf("%+v: %v", req, err)
	}
	j = finish(t, cl, j)
	if j.State != api.JobDone {
		t.Fatalf("%+v ended %+v", req, j)
	}
	return j
}

func noParts(t *testing.T, dir string) {
	t.Helper()
	if m, _ := filepath.Glob(filepath.Join(dir, "*.part")); len(m) > 0 {
		t.Errorf("left behind: %v", m)
	}
}

func TestCloudListingLocksAndLocalDir(t *testing.T) {
	e, cl := cloudEnv(t)
	root, err := cl.CloudList("t", "")
	if err != nil || root.LocalDir != "" || root.Bin == "" {
		t.Fatalf("%+v %v", root, err)
	}
	for _, en := range root.Entries {
		want := ""
		if en.Name == "CF" {
			want = api.LockedCloudFolder
		}
		if en.Locked != want {
			t.Errorf("%s locked %q, want %q", en.Name, en.Locked, want)
		}
	}
	l, err := cl.CloudList("t", "CF")
	if err != nil || l.LocalDir != e.local {
		t.Fatalf("local_dir %q %v", l.LocalDir, err)
	}
	marked := false
	for _, en := range l.Entries {
		if en.Name == ".cloudferry-marker" {
			marked = en.Locked == api.LockedMarker
		} else if en.Locked != "" {
			t.Errorf("%s locked %q in a whole pair", en.Name, en.Locked)
		}
	}
	if !marked {
		t.Error("the marker is not locked")
	}
	if l, _ = cl.CloudList("t", "CF/docs"); l.LocalDir != filepath.Join(e.local, "docs") {
		t.Errorf("local_dir %q", l.LocalDir)
	}
}

func TestCloudOpenSyncedAndCached(t *testing.T) {
	e, cl := cloudEnv(t)
	j := runJob(t, cl, api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{"CF/docs/a.txt"}})
	if len(j.Results) != 1 || j.Results[0] != filepath.Join(e.local, "docs", "a.txt") {
		t.Fatalf("synced file: %v", j.Results)
	}
	open := func() string {
		j := runJob(t, cl, api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{"out/b.txt"}})
		return j.Results[0]
	}
	p := open()
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != privateFile() || content(p) != "bb" || !strings.HasPrefix(p, filepath.Join(e.root, "xd", "cloudferry", "open", "t")+string(filepath.Separator)) {
		t.Fatalf("cached copy %s %v %v", p, fi, err)
	}
	writeFile(t, filepath.Join(e.remote, "out", "b.txt"), "changed")
	if p2 := open(); p2 != p || content(p) != "changed" {
		t.Errorf("a second open must fetch again: %s %q", p2, content(p))
	}
	noParts(t, filepath.Dir(p))
	if _, err := cl.CloudStartJob("t", api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{"out"}}); !errors.Is(err, api.ErrBadRequest) {
		t.Errorf("open of a folder: %v", err)
	}
}

// untouched reports whether dir still has the file under exactly this name, with
// this content: Windows opens "b.txt" for it too.
func untouched(dir, name, want string) bool {
	entries, _ := os.ReadDir(dir)
	found := false
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			found = e.Name() == name && content(filepath.Join(dir, name)) == want
			if !found {
				return false
			}
		}
	}
	return found
}

func TestCloudDownloadNeverOverwrites(t *testing.T) {
	e, cl := cloudEnv(t)
	dest := filepath.Join(e.root, "dl")
	writeFile(t, filepath.Join(dest, "B.TXT"), "mine")
	writeFile(t, filepath.Join(dest, "sub.part", "keep"), "mine too")
	req := api.CloudJobRequest{Kind: api.JobDownload, Paths: []string{"out/b.txt", "out/sub"}, Dest: dest}
	if _, err := cl.CloudStartJob("t", req); !errors.Is(err, api.ErrExists) {
		t.Fatalf("case-only collision: %v", err)
	}
	if exists(filepath.Join(dest, "sub")) {
		t.Fatal("something was downloaded although the request was refused")
	}
	req.Conflict = api.ConflictSkip
	j := runJob(t, cl, req)
	if len(j.Results) != 1 || content(filepath.Join(dest, "sub", "c.txt")) != "c" || !untouched(dest, "B.TXT", "mine") {
		t.Fatalf("skip: %+v", j)
	}
	if exists(filepath.Join(dest, "sub", ".cloudferry-marker")) {
		t.Error("a marker was downloaded")
	}
	if j.FilesTotal != 1 || j.BytesDone != 1 || j.BytesTotal != 1 {
		t.Errorf("totals %+v", j)
	}
	req.Conflict = api.ConflictKeepBoth
	runJob(t, cl, req)
	if content(filepath.Join(dest, "b (1).txt")) != "bb" || content(filepath.Join(dest, "sub (1)", "c.txt")) != "c" {
		t.Error("keep_both")
	}
	if content(filepath.Join(dest, "B.TXT")) != "mine" || content(filepath.Join(dest, "sub.part", "keep")) != "mine too" {
		t.Error("a file of the user was changed")
	}
	if m, _ := filepath.Glob(filepath.Join(dest, "*.part")); len(m) != 1 {
		t.Errorf("parts: %v", m)
	}
}

func TestCloudJobRefusesBadPaths(t *testing.T) {
	e, cl := cloudEnv(t)
	dest := filepath.Join(e.root, "dl")
	os.MkdirAll(dest, 0o755)
	for _, paths := range [][]string{nil, {""}, {".."}, {"out/../CF"}, {"/etc"}, {"-x"}, {"out", "out/b.txt"}} {
		_, err := cl.CloudStartJob("t", api.CloudJobRequest{Kind: api.JobDownload, Paths: paths, Dest: dest})
		if !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("%q: %v", paths, err)
		}
	}
	for _, req := range []api.CloudJobRequest{
		{Kind: api.JobDownload, Paths: []string{"out/b.txt"}, Dest: "relative"},
		{Kind: api.JobDownload, Paths: []string{"out/b.txt"}, Dest: dest, Conflict: "overwrite"},
		{Kind: "nope", Paths: []string{"out/b.txt"}},
	} {
		if _, err := cl.CloudStartJob("t", req); !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	_, err := cl.CloudStartJob("t", api.CloudJobRequest{Kind: api.JobDownload, Paths: []string{"out/nothere"}, Dest: dest})
	if !errors.Is(err, api.ErrNotFound) {
		t.Errorf("missing: %v", err)
	}
	if err := cl.CloudCancelJob("t", "99"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("cancel unknown: %v", err)
	}
}

// fakeCloud is a backend whose rclone answers lsjson with listing; a copy does
// copy, whose "$3" is the target.
func fakeCloud(t *testing.T, listing string, copy ...[]string) *daemonBackend {
	t.Helper()
	return fakeCloudOf(t, fakeSpec{Kind: "cloud", P: map[string]string{"listing": listing}, Steps: copy})
}

func fakeCloudOf(t *testing.T, spec fakeSpec) *daemonBackend {
	t.Helper()
	dir := t.TempDir()
	script := fakeProgram(t, dir, "rclone", spec)
	d := &pairDaemon{pair: config.Pair{Name: "t", Remote: "fake", Provider: "icloud"}, workDir: filepath.Join(dir, "work")}
	a := &app{runner: &rclonecmd.Runner{RclonePath: script}}
	return &daemonBackend{ds: []*pairDaemon{d}, onb: &onboarder{a: a, ctx: context.Background()},
		partsDir: filepath.Join(dir, "parts"), openDir: filepath.Join(dir, "open")}
}

func fakeCloudRclone(f fakeRun) {
	switch f.arg(1) {
	case "lsjson":
		fmt.Println(f.P["listing"])
	case "copy", "copyto":
		if f.Upload != nil && strings.HasPrefix(f.arg(3), "fake:") {
			f.run(f.Upload)
		} else if m := f.P["mode"]; m != "" {
			fakeNextDownload(f, m)
		} else {
			f.run(f.Steps)
		}
	default:
		os.Exit(1)
	}
}

// The steps that fake copies are made of.
func writes(path, text string) []string { return []string{"write", path, text} }
func says(line string) []string         { return []string{"err", line} }
func prints(line string) []string       { return []string{"out", line} }

var (
	fails  = []string{"exit", "1"}
	sleeps = []string{"sleep", ""}
)

func jobState(b *daemonBackend, id string) api.CloudJob {
	l, _ := b.CloudJobs("t")
	for _, j := range l {
		if j.ID == id {
			return j
		}
	}
	return api.CloudJob{}
}

func TestCloudDownloadCancelLeavesNothing(t *testing.T) {
	b := fakeCloud(t, `[{"Name":"big","Size":100,"IsDir":false}]`,
		writes("$3", "half\n"), says(`{"stats":{"bytes":40,"transferring":[{"name":"big"}]}}`), sleeps)
	dest := t.TempDir()
	req := api.CloudJobRequest{Kind: api.JobDownload, Paths: []string{"big"}, Dest: dest}
	j, err := b.CloudStartJob(context.Background(), "t", req)
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "progress", func() bool { return jobState(b, j.ID).BytesDone == 40 })
	queued, err := b.CloudStartJob(context.Background(), "t", req)
	if err != nil || queued.State != api.JobQueued {
		t.Fatalf("one at a time: %+v %v", queued, err)
	}
	if err := b.CloudCancelJob("t", queued.ID); err != nil || jobState(b, queued.ID).State != api.JobCancelled {
		t.Fatalf("cancel queued: %v", err)
	}
	if err := b.CloudCancelJob("t", j.ID); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "cancel", func() bool { return jobState(b, j.ID).State == api.JobCancelled })
	b.ds[0].jobs.wait()
	for _, dir := range []string{dest, b.partsDir} {
		if ents, _ := os.ReadDir(dir); len(ents) != 0 {
			t.Errorf("left in %s: %v", dir, ents)
		}
	}
}

func TestCloudJobAuthFailure(t *testing.T) {
	b := fakeCloud(t, `[{"Name":"f","Size":1,"IsDir":false}]`, says("Failed to create file system: 401 Unauthorized: invalid_grant"), fails)
	j, err := b.CloudStartJob(context.Background(), "t", api.CloudJobRequest{Kind: api.JobDownload, Paths: []string{"f"}, Dest: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the end", func() bool { return jobState(b, j.ID).State == api.JobFailed })
	if got := jobState(b, j.ID).Error; !strings.Contains(got, "sign in") {
		t.Errorf("error %q", got)
	}
}

func TestRemoveLeftoverPartsOnlyTouchesRecordedParts(t *testing.T) {
	dir := t.TempDir()
	rec, part, other := filepath.Join(dir, "rec"), filepath.Join(dir, "x.part"), filepath.Join(dir, "keep.txt")
	writeFile(t, part, "half")
	writeFile(t, other, "mine")
	writeFile(t, filepath.Join(rec, "part-1"), part)
	writeFile(t, filepath.Join(rec, "part-2"), other)
	removeLeftoverParts(rec)
	if exists(part) || !exists(other) {
		t.Errorf("part %v other %v", exists(part), exists(other))
	}
}
