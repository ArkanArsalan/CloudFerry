package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// setAutoStart rewrites the auto_start line of the test config (homeModeEnv writes false).
func setAutoStart(t *testing.T, e *testEnv, on bool) {
	t.Helper()
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	v := "auto_start = false"
	if on {
		v = "auto_start = true"
	}
	if err := os.WriteFile(e.cfg, []byte(strings.Replace(string(b), "auto_start = false", v, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// stays asserts that the folder stays "checked" and nothing reached the cloud.
func staysChecked(t *testing.T, cl *api.Client, cloud, folder string) api.HomeFolderInfo {
	t.Helper()
	f := waitCheckState(t, cl, folder, "checked")
	time.Sleep(1500 * time.Millisecond)
	if st := checkOf(t, cl, folder).State; st != "checked" {
		t.Fatalf("%s moved on to %s by itself", folder, st)
	}
	if exists(filepath.Join(cloud, folder, "a.txt")) {
		t.Fatalf("%s was synced without Start", folder)
	}
	return f
}

// A clean check (only an upload and a download) starts the first sync itself.
func TestCleanCheckStartsByItself(t *testing.T) {
	e, cloud := homeModeEnv(t)
	setAutoStart(t, e, true)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	waitCheckState(t, cl, "Documents", "on")
	if !exists(filepath.Join(cloud, "Documents", "a.txt")) || !exists(filepath.Join(e.home, "Documents", "c.txt")) {
		t.Error("the first sync did not move the files")
	}
}

// Replaced (newer wins), kept twice, size-only and quick checks wait for Start.
func TestNotCleanCheckWaitsForStart(t *testing.T) {
	for _, tc := range []string{"replaced", "kept twice", "quick"} {
		t.Run(tc, func(t *testing.T) {
			e, cloud := homeModeEnv(t)
			setAutoStart(t, e, true)
			mode := ""
			old := time.Now().Add(-time.Hour)
			lp, cp := filepath.Join(e.home, "Documents", "x.txt"), filepath.Join(cloud, "Documents", "x.txt")
			switch tc {
			case "replaced", "kept twice":
				os.WriteFile(lp, []byte("local version"), 0o644)
				os.WriteFile(cp, []byte("cloud version!"), 0o644)
				lt, ct := time.Now(), old
				if tc == "kept twice" {
					lt, ct = old, old
				}
				os.Chtimes(lp, lt, lt)
				os.Chtimes(cp, ct, ct)
			case "quick":
				old := quickMinBytes
				quickMinBytes = 5
				defer func() { quickMinBytes = old }()
				mode = "quick"
			}
			stop, sock := e.startDaemon(t)
			defer stop()
			cl := &api.Client{SocketPath: sock}
			if mode == "quick" {
				waitCond(t, "the size count", func() bool { return checkOf(t, cl, "Documents").QuickOffered })
			}
			if _, err := cl.HomeFolderCheck("t", "Documents", mode); err != nil {
				t.Fatal(err)
			}
			f := staysChecked(t, cl, cloud, "Documents")
			r := f.Check.Result
			if tc == "replaced" && r.ReplacedCount != 1 || tc == "kept twice" && r.RenameCount != 1 || tc == "quick" && !r.SizeOnly {
				t.Errorf("result %+v", r)
			}
			if note := applyHome(t, cl, "Documents", r.Token); note != "" { // the user's Start still works
				t.Fatal(note)
			}
		})
	}
}

// auto_start = false keeps the D-049 behaviour even for a clean check.
func TestAutoStartOffWaitsForStart(t *testing.T) {
	e, cloud := homeModeEnv(t) // auto_start = false
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	staysChecked(t, cl, cloud, "Documents")
	c, err := cl.Config()
	if err != nil || c.Daemon.AutoStart {
		t.Errorf("config shows auto_start %v (%v)", c.Daemon.AutoStart, err)
	}
}
