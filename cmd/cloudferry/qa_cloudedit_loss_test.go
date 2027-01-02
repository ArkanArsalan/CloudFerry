package main

// QA, phases 1 and 3 of docs/specs/8: an edited copy is never lost and a
// download never replaces anything. SAFETY: rclone is a fake program (fakeCloud)
// or the real one on a private alias remote over a temp folder (cloudEnv).

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

const qaListing = `[{"Name":"a.txt","Size":3,"ModTime":"2026-01-01T00:00:00Z"}]`

// qaCloud downloads "v1"; up runs for an upload.
func qaCloud(t *testing.T, up ...[]string) *daemonBackend {
	t.Helper()
	return fakeCloudOf(t, fakeSpec{Kind: "cloud", P: map[string]string{"listing": qaListing},
		Steps: [][]string{writes("$3", "v1\n")}, Upload: up})
}

// fakeNextDownload does what the file mode says about the next download.
func fakeNextDownload(f fakeRun, mode string) {
	switch m, _ := os.ReadFile(mode); string(m) {
	case "fail":
		writeOrDie(f.arg(3), "half\n")
		os.Exit(1)
	case "":
		writeOrDie(f.arg(3), "v1\n")
	default: // the user saves meanwhile
		writeOrDie(string(m), "mine")
		writeOrDie(f.arg(3), "v2\n")
	}
}

func qaEnd(t *testing.T, b *daemonBackend, j api.CloudJob, err error) api.CloudJob {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the transfer", func() bool {
		s := jobState(b, j.ID).State
		return s != api.JobQueued && s != api.JobRunning
	})
	return jobState(b, j.ID)
}

func qaOpen(t *testing.T, b *daemonBackend) api.CloudJob {
	t.Helper()
	j, err := b.CloudStartJob(context.Background(), "t", api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{"a.txt"}})
	return qaEnd(t, b, j, err)
}

func qaEdit(t *testing.T, b *daemonBackend, state string) api.CloudEdit {
	t.Helper()
	l, err := b.CloudEdits(context.Background(), "t")
	if err != nil || len(l) != 1 || l[0].State != state {
		t.Fatalf("edits %+v %v, want one %s", l, err, state)
	}
	return l[0]
}

// saveByRename saves like most editors: a new file renamed over the old one.
func saveByRename(t *testing.T, path, text string) {
	t.Helper()
	writeFile(t, path+".swp-new", text)
	if err := os.Rename(path+".swp-new", path); err != nil {
		t.Fatal(err)
	}
}

func age(t *testing.T, dir string) {
	t.Helper()
	old := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
}

func TestQACloudEditSavedByRenameSurvivesRestartAndPrune(t *testing.T) {
	b := qaCloud(t, fails)
	local := qaOpen(t, b).Results[0]
	saveByRename(t, local, "mine")
	age(t, filepath.Dir(local))

	again := &daemonBackend{ds: b.ds, onb: b.onb, openDir: b.openDir, partsDir: b.partsDir}
	removeUploadSnapshots(again.openDir)
	removeLeftoverParts(again.partsDir)
	again.pruneCopies()
	if ed := qaEdit(t, again, api.EditModified); ed.Local != local || content(local) != "mine" {
		t.Fatalf("%+v %q", ed, content(local))
	}
	if j := qaOpen(t, again); j.Results[0] != local || content(local) != "mine" {
		t.Fatalf("reopen replaced the change: %+v %q", j, content(local))
	}
}

func TestQACloudEditKeptWhenSignedOutOrSwitched(t *testing.T) {
	b := qaCloud(t, fails)
	d := b.ds[0]
	d.sw = &stateWriter{st: pairState{AccountID: "first"}}
	local := qaOpen(t, b).Results[0]
	writeFile(t, local, "mine")
	id := qaEdit(t, b, api.EditModified).ID

	for name, change := range map[string]func(){
		"signed out":     func() { d.sw.st.SignedOut = true },
		"other account":  func() { d.sw.st.AccountID = "second" },
		"other provider": func() { d.pair.Provider, d.pair.Remote = "onedrive", "fake2" },
	} {
		was, prov, rem := d.sw.st, d.pair.Provider, d.pair.Remote
		change()
		if _, err := b.CloudUploadEdit(context.Background(), "t", id); !errors.Is(err, api.ErrConflict) {
			t.Errorf("%s: upload %v", name, err)
		}
		qaEdit(t, b, api.EditModified)
		age(t, filepath.Dir(local))
		b.pruneCopies()
		if content(local) != "mine" {
			t.Fatalf("%s: the copy is %q", name, content(local))
		}
		d.sw.st, d.pair.Provider, d.pair.Remote = was, prov, rem
	}

	// Discard throws away that copy only, not what the user saved beside it.
	other := filepath.Join(filepath.Dir(local), "saved-as.txt")
	writeFile(t, other, "also mine")
	if err := b.CloudDiscardEdit("t", id); err != nil || exists(local) {
		t.Fatalf("discard: %v", err)
	}
	age(t, filepath.Dir(local))
	b.pruneCopies()
	if content(other) != "also mine" {
		t.Errorf("the other file is gone: %q", content(other))
	}
}

func TestQACloudEditFailedUploadKeepsTheChange(t *testing.T) {
	for name, c := range map[string]struct{ fail, want string }{
		"auth":    {"401 Unauthorized: invalid_grant", "sign in"},
		"offline": {"dial tcp: lookup example: no such host", "no such host"},
	} {
		t.Run(name, func(t *testing.T) {
			b := qaCloud(t, says(c.fail), fails)
			local := qaOpen(t, b).Results[0]
			writeFile(t, local, "mine")
			j, err := b.CloudUploadEdit(context.Background(), "t", qaEdit(t, b, api.EditModified).ID)
			if j = qaEnd(t, b, j, err); j.State != api.JobFailed || !strings.Contains(j.Error, c.want) {
				t.Fatalf("%+v", j)
			}
			qaEdit(t, b, api.EditModified)
			if content(local) != "mine" {
				t.Errorf("copy %q", content(local))
			}
			if m, _ := filepath.Glob(filepath.Join(b.openDir, snapshotPrefix+"*")); len(m) != 0 {
				t.Errorf("snapshot left: %v", m)
			}
		})
	}
}

func TestQACloudEditSavedDuringUploadStaysModified(t *testing.T) {
	dir := t.TempDir()
	started, release := filepath.Join(dir, "started"), filepath.Join(dir, "release")
	b := qaCloud(t, writes(started, ""), []string{"waitFor", release})
	t.Cleanup(func() { writeFile(t, release, "") })
	local := qaOpen(t, b).Results[0]
	writeFile(t, local, "first save")
	j, err := b.CloudUploadEdit(context.Background(), "t", qaEdit(t, b, api.EditModified).ID)
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the upload", func() bool { return exists(started) })
	saveByRename(t, local, "second save")
	writeFile(t, release, "")
	if j = qaEnd(t, b, j, nil); j.State != api.JobDone {
		t.Fatalf("%+v", j)
	}
	qaEdit(t, b, api.EditModified)
	if content(local) != "second save" {
		t.Errorf("copy %q", content(local))
	}
}

func TestQACloudReopenNeverLosesTheCopy(t *testing.T) {
	dir := t.TempDir()
	mode := filepath.Join(dir, "mode")
	// mode says what the next download does.
	b := fakeCloudOf(t, fakeSpec{Kind: "cloud", P: map[string]string{"listing": qaListing, "mode": mode}})
	local := qaOpen(t, b).Results[0]

	writeFile(t, mode, "fail")
	if j := qaOpen(t, b); j.State != api.JobFailed || content(local) != "v1\n" {
		t.Fatalf("failed fetch: %+v %q", j, content(local))
	}
	noParts(t, filepath.Dir(local))

	// the user saves while the file is being fetched again
	if err := os.WriteFile(mode, []byte(local), 0o600); err != nil {
		t.Fatal(err)
	}
	if j := qaOpen(t, b); j.State != api.JobDone || content(local) != "mine" {
		t.Fatalf("save during fetch: %+v %q", j, content(local))
	}
	noParts(t, filepath.Dir(local))
	qaEdit(t, b, api.EditModified)
}

func TestQACloudEditTwoConflictsKeepEveryVersion(t *testing.T) {
	e, cl := cloudEnv(t)
	remote := filepath.Join(e.remote, "out", "b.txt")
	local := openCopy(t, cl, "out/b.txt")
	writeFile(t, remote, "theirs, longer")
	var targets []string
	for _, v := range []string{"mine one", "mine number two"} {
		saveByRename(t, local, v)
		j := uploadEdit(t, cl, oneEdit(t, cl, api.EditConflict).ID)
		targets = append(targets, filepath.Join(e.remote, filepath.FromSlash(j.Results[0])))
	}
	if content(remote) != "theirs, longer" || content(targets[0]) != "mine one" || content(targets[1]) != "mine number two" {
		t.Errorf("%v: %q %q %q", targets, content(remote), content(targets[0]), content(targets[1]))
	}
}

func TestQACloudDownloadKeepsWhatAppearsMeanwhile(t *testing.T) {
	for name, c := range map[string]struct {
		listing string
		onCopy  [][]string
		mine    string
	}{
		"file": {`[{"Name":"x","Size":3}]`, [][]string{writes("$3", "new\n"), writes("$dir3/x", "mine\n")}, "x"},
		"folder": {`[{"Name":"x","Size":-1,"IsDir":true}]`,
			[][]string{writes("$3/f", "new\n"), {"mkdir", "$dir3/x"}, writes("$dir3/x/f", "mine\n")}, "x/f"},
	} {
		t.Run(name, func(t *testing.T) {
			b := fakeCloud(t, c.listing, c.onCopy...)
			dest := t.TempDir()
			writeFile(t, filepath.Join(dest, "x.part"), "the user's own")
			j, err := b.CloudStartJob(context.Background(), "t", api.CloudJobRequest{Kind: api.JobDownload, Paths: []string{"x"}, Dest: dest})
			if j = qaEnd(t, b, j, err); j.State != api.JobFailed {
				t.Fatalf("%+v", j)
			}
			if got := content(filepath.Join(dest, c.mine)); got != "mine\n" {
				t.Errorf("replaced: %q", got)
			}
			if ents, _ := os.ReadDir(dest); len(ents) != 2 || content(filepath.Join(dest, "x.part")) != "the user's own" {
				t.Errorf("left %v", ents)
			}
		})
	}
}

func TestQACloudFolderDownloadCancelLeavesNothing(t *testing.T) {
	b := fakeCloud(t, `[{"Name":"x","Size":-1,"IsDir":true}]`,
		[]string{"mkdir", "$3/sub"}, writes("$3/sub/f", "half\n"), says(`{"stats":{"bytes":0,"transferring":[{"name":"f"}]}}`), sleeps)
	dest := t.TempDir()
	j, err := b.CloudStartJob(context.Background(), "t", api.CloudJobRequest{Kind: api.JobDownload, Paths: []string{"x"}, Dest: dest})
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "progress", func() bool { return jobState(b, j.ID).Current == "f" })
	if err := b.CloudCancelJob("t", j.ID); err != nil {
		t.Fatal(err)
	}
	b.ds[0].jobs.wait()
	if ents, _ := os.ReadDir(dest); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
}

// A cloud name may be 255 bytes, the most a Linux file name can be.
func TestQACloudLongNameCanBeOpenedAndDownloaded(t *testing.T) {
	e, cl := cloudEnv(t)
	name := strings.Repeat("n", 251) + ".txt"
	writeFile(t, filepath.Join(e.remote, "out", name), "long")
	for _, req := range []api.CloudJobRequest{
		{Kind: api.JobOpen, Paths: []string{"out/" + name}},
		{Kind: api.JobDownload, Paths: []string{"out/" + name}, Dest: t.TempDir()},
	} {
		j, err := cl.CloudStartJob("t", req)
		if err != nil {
			t.Fatalf("%s: %v", req.Kind, err)
		}
		if j = finish(t, cl, j); j.State != api.JobDone || content(j.Results[0]) != "long" {
			t.Errorf("%s of a 255 byte name: %s %.120s", req.Kind, j.State, j.Error)
		}
	}
}
