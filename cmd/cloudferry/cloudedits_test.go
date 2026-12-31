package main

// SAFETY: the "cloud" is a temp directory behind a private alias remote (cloudEnv).

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

func openCopy(t *testing.T, cl *api.Client, rel string) string {
	t.Helper()
	return runJob(t, cl, api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{rel}}).Results[0]
}

func oneEdit(t *testing.T, cl *api.Client, state string) api.CloudEdit {
	t.Helper()
	l, err := cl.CloudEdits("t")
	if err != nil || len(l) != 1 || l[0].State != state {
		t.Fatalf("edits %+v %v, want one %s", l, err, state)
	}
	return l[0]
}

func uploadEdit(t *testing.T, cl *api.Client, id string) api.CloudJob {
	t.Helper()
	j, err := cl.CloudUploadEdit("t", id)
	if err != nil {
		t.Fatal(err)
	}
	if j = finish(t, cl, j); j.State != api.JobDone {
		t.Fatalf("upload %+v", j)
	}
	return j
}

func TestCloudEditUploadConflictDiscard(t *testing.T) {
	e, cl := cloudEnv(t)
	remote := filepath.Join(e.remote, "out", "b.txt")
	local := openCopy(t, cl, "out/b.txt")
	ed := oneEdit(t, cl, api.EditUnchanged)
	if ed.Local != local || ed.Path != "out/b.txt" {
		t.Fatalf("%+v", ed)
	}
	if j := uploadEdit(t, cl, ed.ID); len(j.Results) != 0 {
		t.Errorf("an unchanged copy was uploaded: %+v", j)
	}

	writeFile(t, local, "mine 1")
	oneEdit(t, cl, api.EditModified)
	if p := openCopy(t, cl, "out/b.txt"); p != local || content(p) != "mine 1" {
		t.Fatalf("open replaced the changes: %s %q", p, content(p))
	}
	if j := uploadEdit(t, cl, ed.ID); content(remote) != "mine 1" || len(j.Results) != 1 || j.Results[0] != "out/b.txt" {
		t.Fatalf("upload %+v %q", j, content(remote))
	}
	oneEdit(t, cl, api.EditUnchanged)

	writeFile(t, local, "mine 2")
	writeFile(t, remote, "theirs, longer")
	oneEdit(t, cl, api.EditConflict)
	j := uploadEdit(t, cl, ed.ID)
	copyPath := filepath.Join(e.remote, filepath.FromSlash(j.Results[0]))
	if content(remote) != "theirs, longer" || !strings.HasPrefix(j.Results[0], "out/b (conflicted copy ") || content(copyPath) != "mine 2" {
		t.Fatalf("conflict %+v: %q %q", j, content(remote), content(copyPath))
	}
	oneEdit(t, cl, api.EditUnchanged)

	// deleted in the cloud: it comes back under its own name
	writeFile(t, local, "mine 3")
	os.Remove(remote)
	oneEdit(t, cl, api.EditConflict)
	if uploadEdit(t, cl, ed.ID); content(remote) != "mine 3" {
		t.Fatalf("restore: %q", content(remote))
	}

	writeFile(t, local, "unwanted")
	if err := cl.CloudDiscardEdit("t", ed.ID); err != nil || exists(local) || content(remote) != "mine 3" {
		t.Fatalf("discard: %v", err)
	}
	for _, id := range []string{ed.ID, "..", "zz", "0000000000000000"} {
		if _, err := cl.CloudUploadEdit("t", id); !errors.Is(err, api.ErrNotFound) {
			t.Errorf("upload %q: %v", id, err)
		}
	}
	if l, err := cl.CloudEdits("t"); err != nil || len(l) != 0 {
		t.Errorf("%+v %v", l, err)
	}
}

func TestCloudPruneKeepsChangedCopies(t *testing.T) {
	b := fakeCloud(t, `[{"Name":"a","Size":3},{"Name":"b","Size":3},{"Name":"c","Size":3}]`, `echo old > "$3"`)
	open := func(rel string) string {
		j, err := b.CloudStartJob(t.Context(), "t", api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{rel}})
		if err != nil {
			t.Fatal(err)
		}
		waitCond(t, "the open", func() bool { return jobState(b, j.ID).State == api.JobDone })
		return jobState(b, j.ID).Results[0]
	}
	unchanged, changed, savedAs := open("a"), open("b"), open("c")
	writeFile(t, changed, "mine")
	other := filepath.Join(filepath.Dir(savedAs), "c-new")
	writeFile(t, other, "mine too")
	phase1 := filepath.Join(b.openDir, "t", "readonly", "r")
	writeFile(t, phase1, "x")
	os.Chmod(phase1, 0o444)
	week := time.Now().Add(-8 * 24 * time.Hour)
	for _, p := range []string{unchanged, changed, savedAs, phase1} {
		os.Chtimes(filepath.Dir(p), week, week)
	}
	again := &daemonBackend{openDir: b.openDir} // a restarted daemon
	again.pruneCopies()
	if exists(filepath.Dir(unchanged)) || exists(filepath.Dir(unchanged)+".json") || exists(phase1) {
		t.Error("unchanged copies were not pruned")
	}
	if content(changed) != "mine" || content(other) != "mine too" || !exists(filepath.Dir(changed)+".json") {
		t.Error("a changed copy was pruned")
	}
}

// A folder name with "[" in it, as a Windows user name may have, is a name and
// not a pattern: copies there are listed, pruned and cleaned up.
func TestCloudCopiesInAFolderWithGlobCharacters(t *testing.T) {
	testutil.NeedsShell(t) // the fake rclone
	b := fakeCloud(t, `[{"Name":"a","Size":3}]`, `echo old > "$3"`)
	b.openDir = filepath.Join(t.TempDir(), "open [1]")
	j, err := b.CloudStartJob(t.Context(), "t", api.CloudJobRequest{Kind: api.JobOpen, Paths: []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the open", func() bool { return jobState(b, j.ID).State == api.JobDone })
	local := jobState(b, j.ID).Results[0]
	if l, err := b.CloudEdits(t.Context(), "t"); err != nil || len(l) != 1 || l[0].Local != local {
		t.Fatalf("edits %+v %v", l, err)
	}
	snapshot := filepath.Join(b.openDir, snapshotPrefix+"left")
	writeFile(t, snapshot, "x")
	removeUploadSnapshots(b.openDir)
	week := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(filepath.Dir(local), week, week)
	b.pruneCopies()
	if exists(snapshot) || exists(filepath.Dir(local)) {
		t.Errorf("left behind: snapshot %v, copy %v", exists(snapshot), exists(filepath.Dir(local)))
	}
}

func TestCloudDeleteNeedsTheRealRemoteType(t *testing.T) {
	b := fakeCloud(t, `[{"Name":"f","Size":1,"IsDir":false}]`, "exit 1")
	list := func() string {
		l, err := b.CloudList(t.Context(), "t", "")
		if err != nil {
			t.Fatal(err)
		}
		return l.Bin
	}
	// The setting says iCloud, but the type cannot be verified: no delete.
	if _, err := b.CloudDeletePreview(t.Context(), "t", api.CloudDeletePreviewRequest{Paths: []string{"f"}}); err == nil || list() != "" {
		t.Errorf("an unverified remote may be deleted from: %v", err)
	}
	b.ds[0].pair.OwnRemote = true
	if list() == "" {
		t.Error("CloudFerry's own remote has no bin")
	}
	b2, cl := cloudEnv(t)
	// A remote of another type than the setting says.
	script := filepath.Join(b2.root, "rclone-icloud")
	// The daemon runs the script meanwhile: writing it in place, or a fork while
	// the new one is open for writing, ends in "text file busy".
	syscall.ForkLock.RLock()
	err := os.WriteFile(script+".new", []byte(strings.Replace(content(script), "iclouddrive", "s3", 1)), 0o700)
	syscall.ForkLock.RUnlock()
	if err == nil {
		err = os.Rename(script+".new", script)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CloudDeletePreview("t", []string{"out"}); !errors.Is(err, api.ErrConflict) {
		t.Errorf("wrong type: %v", err)
	}
}

func TestCloudCLI(t *testing.T) {
	e, _ := cloudEnv(t)
	old := stdin
	t.Cleanup(func() { stdin = old })
	cloud := func(answer, sub string, args ...string) (int, string) {
		var out, errb bytes.Buffer
		stdin = strings.NewReader(answer)
		code := run(append([]string{"cloud", sub, "--config", e.cfg}, args...), &out, &errb)
		return code, out.String() + errb.String()
	}
	ok := func(sub string, args ...string) {
		t.Helper()
		if code, out := cloud("", sub, args...); code != 0 {
			t.Fatalf("%s %v: %d %s", sub, args, code, out)
		}
	}
	remote := func(p string) string { return filepath.Join(e.remote, filepath.FromSlash(p)) }
	writeFile(t, filepath.Join(e.root, "n.txt"), "n")
	ok("mkdir", "out/new")
	ok("put", filepath.Join(e.root, "n.txt"), "out/new")
	ok("cp", "out/b.txt", "out/new")
	ok("mv", "out/new/n.txt", "out/new/m.txt") // rename
	ok("mv", "out/new/m.txt", "out")           // move
	ok("get", "--to", e.root, "out/m.txt")
	if content(filepath.Join(e.root, "m.txt")) != "n" || content(remote("out/new/b.txt")) != "bb" || exists(remote("out/new/n.txt")) {
		t.Fatal("put, cp, mv or get")
	}
	if code, out := cloud("n\n", "mv", "CF/docs/a.txt", "out"); code != 1 || !strings.Contains(out, "out of the synced folder") || !exists(remote("CF/docs/a.txt")) {
		t.Fatalf("mv out declined: %d %s", code, out)
	}
	if code, out := cloud("y\n", "mv", "CF/docs/a.txt", "out"); code != 0 || !exists(remote("out/a.txt")) {
		t.Fatalf("mv out: %d %s", code, out)
	}
	if code, out := cloud("n\n", "rm", "out/new"); code != 1 || !strings.Contains(out, "1 file(s)") || !exists(remote("out/new/b.txt")) {
		t.Fatalf("rm declined: %d %s", code, out)
	}
	if code, out := cloud("y\n", "rm", "out/new"); code != 0 || exists(remote("out/new")) {
		t.Fatalf("rm: %d %s", code, out)
	}
}

func TestCloudEditUnknownAccountOfASignedInPair(t *testing.T) {
	s := cloudScope{d: &pairDaemon{sw: &stateWriter{}}, p: config.Pair{Remote: "r", Provider: "icloud", OwnRemote: true}}
	for _, c := range []struct {
		recorded, now string
		same          bool
	}{{"a", "a", true}, {"a", "b", false}, {"", "a", false}, {"a", "", false}, {"", "", false}, {unknownAccount, unknownAccount, false}} {
		s.d.sw.st.AccountID = c.now
		r := editRecord{Remote: "r", Provider: "icloud", Account: c.recorded}
		if r.sameCloud(s) != c.same {
			t.Errorf("recorded %q, now %q: %v", c.recorded, c.now, !c.same)
		}
	}
}

func TestSameDriveLocksUnlessSurelyAnother(t *testing.T) {
	scope := func(provider string, own bool, account string) cloudScope {
		return cloudScope{d: &pairDaemon{sw: &stateWriter{st: pairState{AccountID: account}}}, p: config.Pair{Provider: provider, OwnRemote: own}}
	}
	for i, c := range []struct {
		a, b cloudScope
		same bool
	}{
		{scope("icloud", true, "x"), scope("icloud", true, "x"), true},
		{scope("icloud", true, "x"), scope("icloud", true, "y"), false},
		{scope("icloud", true, "x"), scope("icloud", true, ""), true},
		{scope("icloud", true, "x"), scope("onedrive", true, "x"), false},
		{scope("icloud", false, ""), scope("onedrive", true, "y"), true},
	} {
		if sameDrive(c.a, c.b) != c.same {
			t.Errorf("case %d: %v", i, !c.same)
		}
	}
}

func TestCloudLongConflictedCopyNameFits(t *testing.T) {
	e, cl := cloudEnv(t)
	name := strings.Repeat("é", 125) + ".txt" // 254 bytes
	remote := filepath.Join(e.remote, "out", name)
	writeFile(t, remote, "v1")
	local := openCopy(t, cl, "out/"+name)
	writeFile(t, local, "mine")
	writeFile(t, remote, "theirs, longer")
	j := uploadEdit(t, cl, oneEdit(t, cl, api.EditConflict).ID)
	got := filepath.Base(j.Results[0])
	if len(got) > 255 || !utf8.ValidString(got) || !strings.Contains(got, " (conflicted copy ") ||
		content(filepath.Join(e.remote, "out", got)) != "mine" {
		t.Errorf("%d bytes: %s", len(got), got)
	}
}

// A pair signed in before FR-44 has no account in its state: opening a file
// records it, so the copy can be uploaded back.
func TestCloudRecordAccountOfAnOlderSignIn(t *testing.T) {
	r := newSwitchRig(t, "icloud", "[cf-x]\ntype = iclouddrive\napple_id = me@example.com\ntrust_token = T\n")
	r.d.sw.st.AccountID = ""
	r.b.recordAccount(testCtx(t), cloudScope{d: r.d, p: r.d.pairSnap()})
	if got := r.d.accountNow(); got != appleIDHash("me@example.com") {
		t.Errorf("account %q", got)
	}
}
