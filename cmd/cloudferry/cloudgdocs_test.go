package main

// SAFETY: a shell script stands in for rclone, answers listings from files in a
// temp directory and logs every call; no real rclone, no remotes, no config.
// The cloud folder test uses the local-directory "cloud" of homeModeEnv.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

const (
	docMsg  = "Google Docs, Sheets and Slides stay in Google Drive; open them there."
	sameMsg = "two items here have the same name; open Google Drive and rename one first."
	docFlag = "--drive-skip-gdocs=false"
)

type gdriveFake struct {
	*daemonBackend
	t         *testing.T
	dir, logf string
}

// put sets what a listing of dest answers; "name/" is a folder, size -1 as
// Google documents have it.
func (f *gdriveFake) put(dest string, recursive bool, entries map[string][]int) {
	f.t.Helper()
	type entry struct {
		Name, Path string
		Size       int
		IsDir      bool
	}
	list := []entry{}
	for name, sizes := range entries {
		for _, size := range sizes {
			n, isDir := strings.CutSuffix(name, "/")
			list = append(list, entry{Name: filepath.Base(n), Path: n, Size: size, IsDir: isDir})
		}
	}
	b, err := json.Marshal(list)
	if err != nil {
		f.t.Fatal(err)
	}
	name := strings.NewReplacer(":", ".", "/", ".").Replace(dest)
	if recursive {
		name += "_R"
	}
	writeFile(f.t, filepath.Join(f.dir, name), string(b))
}

func (f *gdriveFake) calls() []string {
	return strings.Split(strings.TrimSpace(content(f.logf)), "\n")
}

// changes are the logged calls that write to the cloud or copy from it.
func (f *gdriveFake) changes() []string {
	return slices.DeleteFunc(f.calls(), func(l string) bool {
		return l == "" || strings.HasPrefix(l, "lsjson ") || strings.HasPrefix(l, "backend ")
	})
}

// fakeGdriveListRclone lists what the test put beside it, and logs every call.
func fakeGdriveListRclone(f fakeRun) {
	f.logCall(f.P["log"])
	switch f.arg(1) {
	case "lsjson":
		suf := ""
		if strings.Contains(" "+f.cmd()+" ", " -R ") {
			suf = "_R"
		}
		b, err := os.ReadFile(f.path(strings.NewReplacer(":", ".", "/", ".").Replace(f.arg(3)) + suf))
		if err != nil {
			os.Exit(3)
		}
		_, _ = os.Stdout.Write(b)
	case "backend":
		fmt.Println(`{"Features":{"DirMove":true}}`)
	case "copyto":
		if filepath.IsAbs(f.arg(3)) {
			writeOrDie(f.arg(3), "data\n")
		}
	}
}

func newGdriveFake(t *testing.T, provider string) *gdriveFake {
	t.Helper()
	dir := t.TempDir()
	f := &gdriveFake{t: t, dir: dir, logf: filepath.Join(dir, "log")}
	script := fakeProgram(t, dir, "rclone", fakeSpec{Kind: "gdrive", P: map[string]string{"log": f.logf}})
	d := &pairDaemon{pair: config.Pair{Name: "t", Remote: "fake", OwnRemote: true, Provider: provider, RemotePath: "CF"},
		workDir: filepath.Join(dir, "work")}
	a := &app{runner: &rclonecmd.Runner{RclonePath: script}}
	f.daemonBackend = &daemonBackend{ds: []*pairDaemon{d}, onb: &onboarder{a: a, ctx: context.Background()},
		partsDir: filepath.Join(dir, "parts"), openDir: filepath.Join(dir, "open")}
	t.Cleanup(d.jobs.wait)
	f.put("fake:", false, map[string][]int{"D/": {-1}})
	// "Plan", "notes.v2", "Sheet", "X" and "Y" are Google documents.
	f.put("fake:D", false, map[string][]int{
		"Plan.docx": {-1, 5}, "notes.v2.docx": {-1}, "Sheet.xlsx": {-1}, "b.txt": {3},
		"dup.txt": {1, 2}, "two/": {-1, -1}, "X": {4}, "X.docx": {-1}, "Y/": {-1}, "Y.docx": {-1}, "F/": {-1},
	})
	f.put("fake:D/Y", false, map[string][]int{})
	f.put("fake:D/F", true, map[string][]int{"a.txt": {3}, "Doc.docx": {-1}, "Deck.pptx": {-1}, "sub/": {-1}, "sub/Draw.svg": {-1}})
	return f
}

func (f *gdriveFake) job(kind, dest string, paths ...string) (api.CloudJob, error) {
	f.t.Helper()
	j, err := f.CloudStartJob(context.Background(), "t", api.CloudJobRequest{Kind: kind, Paths: paths, Dest: dest})
	if err != nil {
		return j, err
	}
	waitCond(f.t, "the job", func() bool {
		s := jobState(f.daemonBackend, j.ID).State
		return s != api.JobQueued && s != api.JobRunning
	})
	return jobState(f.daemonBackend, j.ID), nil
}

// actions are all the Cloud tab actions on an existing entry.
func (f *gdriveFake) actions(path, dest string) map[string]error {
	ctx := context.Background()
	out := map[string]error{}
	_, out["open"] = f.job(api.JobOpen, "", path)
	_, out["download"] = f.job(api.JobDownload, dest, path)
	_, out["copy"] = f.job(api.JobCopy, "", path)
	_, out["rename"] = f.CloudRename(ctx, "t", api.CloudRenameRequest{Path: path, NewName: "new"})
	_, out["move"] = f.CloudMove(ctx, "t", api.CloudMoveRequest{Paths: []string{path}})
	_, out["delete"] = f.CloudDeletePreview(ctx, "t", api.CloudDeletePreviewRequest{Paths: []string{path}})
	return out
}

func wantRefusal(t *testing.T, what string, err, is error, msg string) {
	t.Helper()
	if !errors.Is(err, is) || !strings.Contains(fmt.Sprint(err), msg) {
		t.Errorf("%s: %v, want %v with %q", what, err, is, msg)
	}
}

func listed(t *testing.T, b *daemonBackend, path string) []string {
	t.Helper()
	l, err := b.CloudList(context.Background(), "t", path)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range l.Entries {
		out = append(out, fmt.Sprintf("%s %d %v %s", e.Name, e.Size, e.GoogleDoc, e.Locked))
	}
	slices.Sort(out)
	return out
}

func TestCloudListShowsGoogleDocs(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	f.put("fake:D", false, map[string][]int{"Plan.docx": {-1}, "notes.v2.docx": {-1}, "Sheet.xlsx": {-1},
		"Deck.pptx": {-1}, "Draw.svg": {-1}, "real.docx": {0}, "odd.json": {-1}, "F.docx/": {-1}})
	want := []string{
		"Deck -1 true google_doc", "Draw -1 true google_doc", "F.docx -1 false ",
		"Plan -1 true google_doc", "Sheet -1 true google_doc", "notes.v2 -1 true google_doc",
		"odd.json -1 true google_doc", "real.docx 0 false ",
	}
	if got := listed(t, f.daemonBackend, "D"); !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
	if got := f.calls(); !slices.Equal(got, []string{"lsjson --no-mimetype fake:D " + docFlag}) {
		t.Errorf("calls %q", got)
	}
}

func TestCloudOtherCloudsKeepTheirListings(t *testing.T) {
	for _, provider := range []string{"icloud", "onedrive"} {
		f := newGdriveFake(t, provider)
		f.put("fake:D", false, map[string][]int{"Plan.docx": {-1}, "F/": {-1}})
		want := []string{"F -1 false ", "Plan.docx -1 false "}
		if got := listed(t, f.daemonBackend, "D"); !slices.Equal(got, want) {
			t.Errorf("%s: %q", provider, got)
		}
		pv, err := f.CloudDeletePreview(context.Background(), "t", api.CloudDeletePreviewRequest{Paths: []string{"D/F"}})
		if err != nil || pv.Files != 4 {
			t.Errorf("%s: preview %+v %v", provider, pv, err)
		}
		if _, err := f.job(api.JobDownload, t.TempDir(), "D/F"); err != nil {
			t.Fatal(err)
		}
		for _, l := range f.calls() {
			if strings.HasPrefix(l, "lsjson ") && l != "lsjson --no-mimetype fake:D" && l != "lsjson --no-mimetype fake:D/F -R" {
				t.Errorf("%s: listing %q", provider, l)
			}
			if strings.Contains(l, "gdocs") {
				t.Errorf("%s: %q", provider, l)
			}
		}
	}
}

func TestCloudGoogleDocRefused(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	dest := t.TempDir()
	for _, path := range []string{"D/Plan", "D/notes.v2", "D/Sheet"} {
		for what, err := range f.actions(path, dest) {
			wantRefusal(t, what+" "+path, err, api.ErrProtected, docMsg)
		}
	}
	// One document in a selection refuses all of it.
	_, err := f.CloudDeletePreview(context.Background(), "t", api.CloudDeletePreviewRequest{Paths: []string{"D/b.txt", "D/Sheet"}})
	wantRefusal(t, "selection", err, api.ErrProtected, docMsg)
	_, err = f.CloudMove(context.Background(), "t", api.CloudMoveRequest{Paths: []string{"D/b.txt", "D/Sheet"}})
	wantRefusal(t, "move selection", err, api.ErrProtected, docMsg)
	// Nothing goes into a document.
	src := filepath.Join(t.TempDir(), "u.txt")
	writeFile(t, src, "u")
	_, err = f.job(api.JobUpload, "D/Sheet", src)
	wantRefusal(t, "upload into", err, api.ErrProtected, docMsg)
	if got := f.changes(); len(got) != 0 {
		t.Errorf("changed: %q", got)
	}
}

func TestCloudGoogleDocNamesAreTaken(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	ctx := context.Background()
	local := t.TempDir()
	for _, name := range []string{"Sheet", "sheet.XLSX"} {
		src := filepath.Join(local, name)
		writeFile(t, src, "u")
		_, err := f.job(api.JobUpload, "D", src)
		wantRefusal(t, "upload "+name, err, api.ErrExists, docMsg)
		_, err = f.CloudRename(ctx, "t", api.CloudRenameRequest{Path: "D/b.txt", NewName: name})
		wantRefusal(t, "rename to "+name, err, api.ErrExists, docMsg)
		_, err = f.CloudMkdir(ctx, "t", api.CloudMkdirRequest{Path: "D/" + name})
		wantRefusal(t, "mkdir "+name, err, api.ErrExists, docMsg)
		f.put("fake:", false, map[string][]int{"D/": {-1}, name: {1}})
		_, err = f.CloudMove(ctx, "t", api.CloudMoveRequest{Paths: []string{name}, DestDir: "D"})
		wantRefusal(t, "move "+name, err, api.ErrExists, docMsg)
		_, err = f.job(api.JobCopy, "D", name)
		wantRefusal(t, "copy "+name, err, api.ErrExists, docMsg)
	}
	if got := f.changes(); len(got) != 0 {
		t.Errorf("changed: %q", got)
	}
	// keep both picks a free name.
	src := filepath.Join(local, "Sheet.xlsx")
	writeFile(t, src, "u")
	j, err := f.CloudStartJob(ctx, "t", api.CloudJobRequest{Kind: api.JobUpload, Paths: []string{src}, Dest: "D", Conflict: api.ConflictKeepBoth})
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "upload", func() bool { return jobState(f.daemonBackend, j.ID).State == api.JobDone })
	if got := jobState(f.daemonBackend, j.ID).Results; !slices.Equal(got, []string{"D/Sheet (1).xlsx"}) {
		t.Errorf("results %q", got)
	}
}

// A real file "Plan.docx" next to the document "Plan" stays fully usable.
func TestCloudRealFileBesideItsGoogleDocTwin(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	ctx := context.Background()
	for _, kind := range []string{api.JobOpen, api.JobDownload, api.JobCopy} {
		dest := map[string]string{api.JobDownload: t.TempDir()}[kind]
		j, err := f.job(kind, dest, "D/Plan.docx")
		if err != nil || j.State != api.JobDone {
			t.Errorf("%s: %+v %v", kind, j, err)
		}
	}
	if _, err := f.CloudRename(ctx, "t", api.CloudRenameRequest{Path: "D/Plan.docx", NewName: "Old.docx"}); err != nil {
		t.Errorf("rename: %v", err)
	}
	if _, err := f.CloudMove(ctx, "t", api.CloudMoveRequest{Paths: []string{"D/Plan.docx"}}); err != nil {
		t.Errorf("move: %v", err)
	}
	pv, err := f.CloudDeletePreview(ctx, "t", api.CloudDeletePreviewRequest{Paths: []string{"D/Plan.docx"}})
	if err != nil || pv.Files != 1 || pv.Bytes != 5 {
		t.Fatalf("preview %+v %v", pv, err)
	}
	if r, err := f.CloudDelete(ctx, "t", api.CloudDeleteRequest{Token: pv.Token}); err != nil || r.Deleted != 1 {
		t.Fatalf("delete %+v %v", r, err)
	}
	got := f.changes()
	if len(got) != 6 || got[5] != "deletefile fake:D/Plan.docx --drive-use-trash=true" {
		t.Errorf("changes %q", got)
	}
	for _, l := range got {
		if strings.Contains(l, "gdocs") {
			t.Errorf("the flag is for listings only: %q", l)
		}
	}
}

func TestCloudSameNameRefused(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	dest := t.TempDir()
	// two files, two folders, a file or folder named like a document
	for _, path := range []string{"D/dup.txt", "D/two", "D/X", "D/Y"} {
		for what, err := range f.actions(path, dest) {
			wantRefusal(t, what+" "+path, err, api.ErrConflict, sameMsg)
		}
	}
	src := filepath.Join(t.TempDir(), "u.txt")
	writeFile(t, src, "u")
	_, err := f.job(api.JobUpload, "D/two", src)
	wantRefusal(t, "upload into one of two folders", err, api.ErrConflict, sameMsg)
	if got := f.changes(); len(got) != 0 {
		t.Errorf("changed: %q", got)
	}
	// both are still listed
	got := listed(t, f.daemonBackend, "D")
	for _, want := range []string{"dup.txt 1 false ", "dup.txt 2 false ", "X 4 false ", "X -1 true google_doc"} {
		if !slices.Contains(got, want) {
			t.Errorf("listing %q lacks %q", got, want)
		}
	}
	// A document is never a folder: the folder "Y" can receive files.
	if j, err := f.job(api.JobUpload, "D/Y", src); err != nil || j.State != api.JobDone {
		t.Errorf("upload into Y: %+v %v", j, err)
	}
}

// A second item with the same name that appears after the preview stops the delete.
func TestCloudDeleteRefusesANewTwin(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	ctx := context.Background()
	pv, err := f.CloudDeletePreview(ctx, "t", api.CloudDeletePreviewRequest{Paths: []string{"D/b.txt"}})
	if err != nil || pv.Files != 1 {
		t.Fatalf("preview %+v %v", pv, err)
	}
	f.put("fake:D", false, map[string][]int{"b.txt": {3, 4}})
	r, err := f.CloudDelete(ctx, "t", api.CloudDeleteRequest{Token: pv.Token})
	wantRefusal(t, "delete", err, api.ErrConflict, sameMsg)
	if got := f.changes(); r.Deleted != 0 || len(got) != 0 {
		t.Errorf("deleted %d, changed %q", r.Deleted, got)
	}
}

// The check, the first link and the syncs never ask for the Google documents:
// only the listings of the Cloud tab do. The "cloud" is a local directory
// behind an alias of the pair's remote name; a wrapper logs every rclone call.
func TestGoogleDriveSyncNeverAsksForDocuments(t *testing.T) {
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	e := newTestEnv(t)
	log := filepath.Join(e.root, "calls.log")
	wrapper := fakeProgram(t, e.root, "rclone-wrapper", fakeSpec{Kind: "record", P: map[string]string{"real": real, "log": log}})
	writeFile(t, e.cfg, fmt.Sprintf("[daemon]\nrclone_path = %q\n\n[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"gdrive\"\nremote_path = \"CF\"\n", wrapper, e.local))
	s, code := loadSetup("t", e.cfg, os.Stderr)
	if code != 0 {
		t.Fatalf("setup: %d", code)
	}
	conf := s.cfg.Daemon.RcloneConfig
	if !strings.HasPrefix(conf, e.root) {
		t.Fatalf("the config is outside the test directory: %s", conf)
	}
	qaWrite(t, conf, "[cf-t.drive]\ntype = alias\nremote = "+e.remote+"\n", 0o600)
	e.linkFiles(t)
	e.put(t, e.local, "new.txt", "new")
	if code, out, errs := e.cf("sync", "t"); code != 0 {
		t.Fatalf("sync: code %d\n%s\n%s", code, out, errs)
	}
	if got := content(filepath.Join(e.remote, "CF", "new.txt")); got != "new" {
		t.Fatalf("not synced: %q", got)
	}
	calls := content(log)
	for _, want := range []string{" check ", "bisync ", "cf-t.drive:CF"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "skip-gdocs") {
		t.Errorf("calls:\n%s", calls)
	}
}

func TestCloudFolderWithGoogleDocs(t *testing.T) {
	f := newGdriveFake(t, "gdrive")
	ctx := context.Background()
	pv, err := f.CloudDeletePreview(ctx, "t", api.CloudDeletePreviewRequest{Paths: []string{"D/F"}})
	if err != nil || pv.Files != 4 || pv.Folders != 2 || pv.Bytes != 3 {
		t.Fatalf("preview %+v %v", pv, err)
	}
	if _, err := f.CloudDelete(ctx, "t", api.CloudDeleteRequest{Token: pv.Token}); err != nil {
		t.Fatal(err)
	}
	if got := f.changes(); !slices.Equal(got, []string{"purge fake:D/F --drive-use-trash=true"}) {
		t.Errorf("changes %q", got)
	}
	for _, kind := range []string{api.JobDownload, api.JobCopy} {
		dest := map[string]string{api.JobDownload: t.TempDir()}[kind]
		j, err := f.job(kind, dest, "D/F")
		if err != nil || j.State != api.JobDone || j.FilesTotal != 1 || j.BytesTotal != 3 || j.FilesDone != 1 || j.BytesDone != 3 {
			t.Errorf("%s: %+v %v", kind, j, err)
		}
	}
}

func TestCloudEditNeverReplacesGoogleDoc(t *testing.T) {
	rec := editRecord{Path: "D/Plan.docx", Provider: "gdrive", Size: -1}
	if cloudHas([]rclonecmd.Entry{{Name: "Plan.docx", Size: -1}}, rec) {
		t.Error("a Google document passed for the file that was opened")
	}

	f := newGdriveFake(t, "gdrive")
	f.ds[0].sw = &stateWriter{st: pairState{AccountID: "acct"}} // a known account, so edits can go back
	f.put("fake:D", false, map[string][]int{"b.txt": {3}})
	if j, err := f.job(api.JobOpen, "", "D/b.txt"); err != nil || j.State != api.JobDone {
		t.Fatalf("open %+v %v", j, err)
	}
	edits, err := f.CloudEdits(context.Background(), "t")
	if err != nil || len(edits) != 1 {
		t.Fatalf("edits %+v %v", edits, err)
	}
	writeFile(t, edits[0].Local, "changed")
	upload := func() api.CloudJob {
		j, err := f.CloudUploadEdit(context.Background(), "t", edits[0].ID)
		if err != nil {
			t.Fatal(err)
		}
		waitCond(t, "upload", func() bool {
			s := jobState(f.daemonBackend, j.ID).State
			return s == api.JobDone || s == api.JobFailed
		})
		return jobState(f.daemonBackend, j.ID)
	}
	before := len(f.changes())
	// Now the name is held twice: nothing may be replaced.
	for _, twins := range []map[string][]int{{"b.txt": {3, 3}}, {"b.txt": {3}, "b.txt.docx": {-1}}} {
		f.put("fake:D", false, twins)
		if j := upload(); j.State != api.JobFailed || !strings.Contains(j.Error, sameMsg) {
			t.Errorf("%v: %+v", twins, j)
		}
	}
	if got := f.changes()[before:]; len(got) != 0 {
		t.Errorf("changed: %q", got)
	}
	// The file is gone and only a document holds the name: beside it.
	f.put("fake:D", false, map[string][]int{"b.txt.docx": {-1}})
	j := upload()
	if j.State != api.JobDone || len(j.Results) != 1 || !strings.HasPrefix(j.Results[0], "D/b (conflicted copy ") {
		t.Errorf("beside: %+v", j)
	}
}

// fakeDocListRclone is the real rclone, except that a listing with documents
// shows one.
func fakeDocListRclone(f fakeRun) {
	if strings.Contains(" "+f.cmd()+" ", " "+f.P["flag"]+" ") {
		fmt.Println(`[{"Name":"Plan.docx","Size":-1,"IsDir":false}]`)
		return
	}
	f.passOn()
}

// Renaming or switching the cloud folder does not take the name of a document.
func TestCloudFolderNameHeldByGoogleDoc(t *testing.T) {
	e, cloud := homeModeEnv(t)
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Fatal(err)
	}
	// The real rclone, except that listings with documents show one, "Plan".
	script := fakeProgram(t, e.root, "rclone-gdocs", fakeSpec{Kind: "docList", P: map[string]string{"real": real, "flag": docFlag}})
	writeFile(t, e.cfg, strings.Replace(content(e.cfg), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", script), 1))
	e.asDrive(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	// the CLI marks the document and prints no size for it
	var stdout, stderr bytes.Buffer
	code := run([]string{"cloud", "ls", "--config", e.cfg}, &stdout, &stderr)
	if f := strings.Fields(stdout.String()); code != 0 || len(f) < 2 || f[0] != "Plan" || f[1] != "-" || !strings.Contains(stdout.String(), "(Google document)") {
		t.Errorf("cloud ls: %d %q %q", code, stdout.String(), stderr.String())
	}
	_, err = cl.CloudFolderRename("t", "Plan")
	wantRefusal(t, "rename", err, api.ErrConflict, "Google")
	_, err = cl.CloudFolderSwitch("t", "Plan")
	wantRefusal(t, "switch", err, api.ErrConflict, "Google")
	if !exists(cloud) || exists(filepath.Join(e.remote, "Plan")) || !cfgHas(t, e, `remote_path = "CF"`) {
		t.Error("the cloud folder changed")
	}
}

// skip_gdocs, use_trash and the account are written by CloudFerry's sign-in, so
// a Google Drive pair cannot name a remote of the user.
func TestGoogleDrivePairTakesNoRemoteOfTheUser(t *testing.T) {
	e := newTestEnv(t) // the pair names remote = "testremote"
	body := content(e.cfg)
	for _, provider := range []string{"icloud", "onedrive", "rclone", "gdrive"} {
		writeFile(t, e.cfg, strings.Replace(body, `"icloud"`, `"`+provider+`"`, 1))
		code, out, errs := e.cf("status")
		refused := strings.Contains(errs, `provider "gdrive" uses CloudFerry's own Google sign-in: remove remote, or use provider "rclone" for a remote of your own`)
		if (provider == "gdrive") != refused || (provider != "gdrive") != (code == 0) {
			t.Errorf("%s: %d %q %q", provider, code, out, errs)
		}
	}
}
