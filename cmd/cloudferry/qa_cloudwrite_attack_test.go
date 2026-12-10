package main

// QA: attempts to break the destructive actions of the Cloud tab (FR-45).
// SAFETY: the "cloud" is a temp directory behind a private alias remote (cloudEnv).

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// Another pair's cloud folder on the same remote (FR-1, many pairs) is as
// protected as the own one: removing it takes away that pair's synced folder.
func TestQACloudWriteOtherPairsCloudFolderIsLocked(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t)
	local2 := filepath.Join(e.root, "loc2")
	if err := os.MkdirAll(local2, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(e.remote, "Other", "CF2", "keep.txt"), "k")
	reportAsICloud(t, e)
	cfg := content(e.cfg) + fmt.Sprintf("\n[[pair]]\nname = \"u\"\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = \"Other/CF2\"\n", local2)
	if err := os.WriteFile(e.cfg, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, sock := e.startDaemon(t)
	t.Cleanup(func() { stop() })
	cl := &api.Client{SocketPath: sock}

	for _, p := range []string{"Other/CF2", "Other"} {
		if pv, err := cl.CloudDeletePreview("t", []string{p}); err == nil {
			t.Errorf("pair t offers to delete %q (cloud folder of pair u): %+v", p, pv)
		}
	}
	if _, err := cl.CloudRename("t", "Other", "Renamed"); err == nil {
		t.Error(`pair t renamed "Other", which holds the cloud folder of pair u`)
	}
}

// Path spellings that could slip past the locks. Nothing may change.
func TestQACloudWriteLockSpellings(t *testing.T) {
	e, cl := cloudEnv(t)
	writeFile(t, filepath.Join(e.remote, "free.txt"), "f")
	for _, p := range []string{"cf", "CF/", "/CF", "CF//docs", "CF/../CF", "out/../CF", "./CF", "CF/.", `CF\docs`,
		"testremote:", "testremote:CF", ":local:" + e.remote, "-CF", "", ".", "..", "CF/.CLOUDFERRY-MARKER"} {
		if _, err := cl.CloudDeletePreview("t", []string{p}); err == nil {
			t.Errorf("delete preview of %q accepted", p)
		}
		if _, err := cl.CloudRename("t", p, "gone"); err == nil {
			t.Errorf("rename of %q accepted", p)
		}
		if _, err := cl.CloudMove("t", []string{p}, "out", ""); err == nil {
			t.Errorf("move of %q accepted", p)
		}
	}
	for _, p := range []string{"CF/docs/a.txt", "CF/.cloudferry-marker", "out/b.txt", "free.txt"} {
		if !exists(filepath.Join(e.remote, filepath.FromSlash(p))) {
			t.Errorf("%s is gone", p)
		}
	}
}

// A rename must not make an entry the Cloud tab can then no longer touch
// (a path starting with "-" is refused by every later call).
func TestQACloudWriteRenameResultStaysUsable(t *testing.T) {
	e, cl := cloudEnv(t)
	writeFile(t, filepath.Join(e.remote, "free.txt"), "f")
	if _, err := cl.CloudRename("t", "free.txt", "-free.txt"); err != nil {
		return // refusing the name is fine
	}
	if _, err := cl.CloudRename("t", "-free.txt", "free.txt"); err != nil {
		t.Errorf("renamed to a top-level name that cannot be renamed back: %v", err)
	}
}

// Deleting much of the synced folder in the cloud must not empty the computer:
// the delete guard stops the sync (I4).
func TestQACloudWriteDeleteInSyncedAreaHitsDeleteGuard(t *testing.T) {
	e, cl := cloudEnv(t)
	for i := range 12 {
		writeFile(t, filepath.Join(e.local, "big", fmt.Sprintf("f%d.txt", i)), "x")
	}
	waitCond(t, "the upload", func() bool {
		l, err := cl.CloudList("t", "CF/big")
		return err == nil && len(l.Entries) == 12
	})
	waitCond(t, "idle", func() bool {
		p, err := cl.Pair("t")
		return err == nil && p.State == "idle" && p.Pending == 0
	})
	pv, err := cl.CloudDeletePreview("t", []string{"CF/big"})
	if err != nil || pv.LocalFiles != 12 || pv.Files != 12 {
		t.Fatalf("preview %+v %v", pv, err)
	}
	if _, err := cl.CloudDelete("t", pv.Token); err != nil {
		t.Fatal(err)
	}
	var p api.Pair
	waitCond(t, "the delete guard", func() bool {
		p, err = cl.Pair("t")
		return err == nil && p.State == "blocked"
	})
	if !strings.Contains(p.Outcome+p.Reason, "delete") {
		t.Errorf("blocked for another reason: %s / %s", p.Outcome, p.Reason)
	}
	for i := range 12 {
		if f := filepath.Join(e.local, "big", fmt.Sprintf("f%d.txt", i)); !exists(f) {
			t.Fatalf("%s was removed although the guard should have stopped the sync", f)
		}
	}
}
