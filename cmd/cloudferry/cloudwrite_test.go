package main

// SAFETY: the "cloud" is a temp directory behind a private alias remote (cloudEnv).

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestCloudProtectedEntriesStay(t *testing.T) {
	e, cl := cloudEnv(t)
	writeFile(t, filepath.Join(e.remote, "free.txt"), "f")
	for _, p := range []string{"CF", "CF/.cloudferry-marker", "out/sub/.cloudferry-marker"} {
		// also as one of a selection: nothing of it may change
		sel := []string{"free.txt", p}
		if _, err := cl.CloudMove("t", sel, "out", ""); !errors.Is(err, api.ErrProtected) {
			t.Errorf("move %s: %v", p, err)
		}
		if _, err := cl.CloudDeletePreview("t", sel); !errors.Is(err, api.ErrProtected) {
			t.Errorf("delete %s: %v", p, err)
		}
		if _, err := cl.CloudRename("t", p, "new"); !errors.Is(err, api.ErrProtected) {
			t.Errorf("rename %s: %v", p, err)
		}
	}
	if !exists(filepath.Join(e.remote, "free.txt")) || !exists(filepath.Join(e.remote, "CF", ".cloudferry-marker")) {
		t.Error("something changed")
	}
}

func TestCloudMkdirRenameMove(t *testing.T) {
	e, cl := cloudEnv(t)
	if _, err := cl.CloudMkdir("t", "out/New"); err != nil || !exists(filepath.Join(e.remote, "out", "New")) {
		t.Fatalf("mkdir: %v", err)
	}
	for path, want := range map[string]error{"out/new": api.ErrExists, "out/B.TXT": api.ErrExists, "out/../x": api.ErrBadRequest,
		"nothere/x": api.ErrNotFound, "out/.cloudferry-x": api.ErrBadRequest, "": api.ErrBadRequest} {
		if _, err := cl.CloudMkdir("t", path); !errors.Is(err, want) {
			t.Errorf("mkdir %q: %v, want %v", path, err, want)
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", "../x", `a\b`, ".cloudferry-marker"} {
		if _, err := cl.CloudRename("t", "out/b.txt", name); !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("rename to %q: %v", name, err)
		}
	}
	if _, err := cl.CloudRename("t", "out/b.txt", "SUB"); !errors.Is(err, api.ErrExists) {
		t.Errorf("rename onto another name: %v", err)
	}
	if _, err := cl.CloudRename("t", "out/b.txt", "B.txt"); err != nil || content(filepath.Join(e.remote, "out", "B.txt")) != "bb" {
		t.Errorf("case only rename: %v", err)
	}
	if _, err := cl.CloudMove("t", []string{"out/sub"}, "out/sub", ""); !errors.Is(err, api.ErrBadRequest) {
		t.Errorf("into itself: %v", err)
	}
	writeFile(t, filepath.Join(e.remote, "out", "New", "b.TXT"), "other")
	if _, err := cl.CloudMove("t", []string{"out/sub", "out/B.txt"}, "out/New", ""); !errors.Is(err, api.ErrExists) {
		t.Fatalf("collision: %v", err)
	}
	if !exists(filepath.Join(e.remote, "out", "sub", "c.txt")) {
		t.Fatal("a refused move moved something")
	}
	r, err := cl.CloudMove("t", []string{"out/sub", "out/B.txt"}, "out/New", api.ConflictKeepBoth)
	if err != nil || r.Moved != 2 || content(filepath.Join(e.remote, "out", "New", "b.TXT")) != "other" ||
		content(filepath.Join(e.remote, "out", "New", "B (1).txt")) != "bb" || content(filepath.Join(e.remote, "out", "New", "sub", "c.txt")) != "c" {
		t.Errorf("move: %+v %v", r, err)
	}
}

// A move out of the synced folder: the next sync moves the local copy to the trash.
func TestCloudMoveOutOfSync(t *testing.T) {
	e, cl := cloudEnv(t)
	local := filepath.Join(e.local, "docs", "a.txt")
	if !exists(local) {
		t.Fatal("not linked")
	}
	if _, err := cl.CloudMove("t", []string{"CF/docs/a.txt"}, "out", ""); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "the sync", func() bool { return !exists(local) })
	waitCond(t, "the trash", func() bool {
		items, _ := cl.Trash("t")
		return len(items) == 1
	})
}

func TestCloudDeleteNeedsAFreshTokenOnce(t *testing.T) {
	e, cl := cloudEnv(t)
	pv, err := cl.CloudDeletePreview("t", []string{"out", "CF/docs/a.txt"})
	if err != nil || pv.Files != 4 || pv.Folders != 2 || pv.Bytes != 7 || pv.LocalFiles != 1 || pv.Bin == "" {
		t.Fatalf("preview %+v %v", pv, err)
	}
	writeFile(t, filepath.Join(e.remote, "out", "sub", "new.txt"), "arrived later")
	if _, err := cl.CloudDelete("t", pv.Token); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("stale: %v", err)
	}
	if !exists(filepath.Join(e.remote, "out", "b.txt")) || !exists(filepath.Join(e.remote, "CF", "docs", "a.txt")) {
		t.Fatal("a stale delete deleted")
	}
	pv, err = cl.CloudDeletePreview("t", []string{"out"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.CloudDelete("t", "0000"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("made-up token: %v", err)
	}
	r, err := cl.CloudDelete("t", pv.Token)
	if err != nil || r.Deleted != 1 || exists(filepath.Join(e.remote, "out")) {
		t.Fatalf("delete %+v %v", r, err)
	}
	writeFile(t, filepath.Join(e.remote, "out", "again"), "x")
	if _, err := cl.CloudDelete("t", pv.Token); !errors.Is(err, api.ErrConflict) || !exists(filepath.Join(e.remote, "out", "again")) {
		t.Errorf("replay: %v", err)
	}
}

func TestCloudDeleteNotOfferedWithoutBin(t *testing.T) {
	b := fakeCloud(t, `[{"Name":"f","Size":1,"IsDir":false}]`, "exit 1")
	b.ds[0].pair.Provider = "rclone"
	if _, err := b.CloudDeletePreview(t.Context(), "t", api.CloudDeletePreviewRequest{Paths: []string{"f"}}); !errors.Is(err, api.ErrConflict) {
		t.Errorf("%v", err)
	}
}

func TestCloudWriteWaitsForSync(t *testing.T) {
	b := fakeCloud(t, `[]`, "exit 1")
	d := b.ds[0]
	sd, _ := stubDaemon(t, "t", engine.Result{Outcome: engine.OK})
	d.s = sd.s
	release, held := make(chan struct{}), make(chan struct{})
	go d.s.RunIdle(t.Context(), func() error { close(held); <-release; return nil })
	<-held
	done := make(chan error)
	go func() {
		_, err := b.CloudMkdir(t.Context(), "t", api.CloudMkdirRequest{Path: "n"})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("ran while the pair was busy: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	<-done
}

func TestCloudUploadAndCopyNeverOverwrite(t *testing.T) {
	e, cl := cloudEnv(t)
	src := filepath.Join(e.root, "up")
	writeFile(t, filepath.Join(src, "B.txt"), "new")
	writeFile(t, filepath.Join(src, "dir", "in.txt"), "in")
	os.MkdirAll(filepath.Join(src, "dir", "empty"), 0o755)
	req := api.CloudJobRequest{Kind: api.JobUpload, Paths: []string{filepath.Join(src, "B.txt"), filepath.Join(src, "dir")}, Dest: "out"}
	if _, err := cl.CloudStartJob("t", req); !errors.Is(err, api.ErrExists) {
		t.Fatalf("collision: %v", err)
	}
	req.Conflict = api.ConflictKeepBoth
	j := runJob(t, cl, req)
	out := filepath.Join(e.remote, "out")
	if len(j.Results) != 2 || j.FilesTotal != 2 || content(filepath.Join(out, "b.txt")) != "bb" || content(filepath.Join(out, "B (1).txt")) != "new" ||
		content(filepath.Join(out, "dir", "in.txt")) != "in" || !exists(filepath.Join(out, "dir", "empty")) {
		t.Errorf("upload %+v", j)
	}
	runJob(t, cl, api.CloudJobRequest{Kind: api.JobCopy, Paths: []string{"out/sub"}, Dest: "CF"})
	waitCond(t, "the sync to bring the copy", func() bool { return content(filepath.Join(e.local, "sub", "c.txt")) == "c" })
	if exists(filepath.Join(e.remote, "CF", "sub", ".cloudferry-marker")) {
		t.Error("a marker was copied")
	}
	for _, bad := range []api.CloudJobRequest{
		{Kind: api.JobCopy, Paths: []string{"out"}, Dest: "out/sub"},
		{Kind: api.JobUpload, Paths: []string{"relative"}, Dest: "out"},
		{Kind: api.JobUpload, Paths: []string{filepath.Join(src, "nothere")}, Dest: "out"},
		{Kind: api.JobUpload, Paths: []string{filepath.Join(src, "B.txt")}, Dest: "out/b.txt"},
	} {
		if _, err := cl.CloudStartJob("t", bad); !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestCloudDeleteTokenKeptWhenASyncRuns(t *testing.T) {
	var q deleteTokens
	token, err := q.put(pendingDelete{pair: "t", expires: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, ok := q.peek("t", token); !ok {
			t.Fatal("peek used the token up")
		}
	}
	if _, ok := q.take("t", token); !ok {
		t.Fatal("take")
	}
	if _, ok := q.peek("t", token); ok {
		t.Error("a used token is still there")
	}
}
