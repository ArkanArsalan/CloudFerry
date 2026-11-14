package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// TestFoldersThroughAPIAndCLI walks the folder toggles end to end against a
// running daemon: list, enable, switch on, switch off with remove-local. The
// "cloud" is a temp directory behind a private alias remote.
func TestFoldersThroughAPIAndCLI(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t)
	cloud := filepath.Join(e.remote, "CF")
	for _, side := range []string{e.local, cloud} {
		for _, f := range []string{"A", "B"} {
			os.MkdirAll(filepath.Join(side, f), 0o755)
			e.put(t, filepath.Join(side, f), strings.ToLower(f)+".txt", "content "+f)
		}
	}
	e.linked(t)
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	// cf runs "cloudferry folders [sub] --config <file> args...".
	cf := func(sub string, args ...string) (int, string, string) {
		var out, errb strings.Builder
		a := []string{"folders"}
		if sub != "" {
			a = append(a, sub)
		}
		code := run(append(append(a, "--config", e.cfg), args...), &out, &errb)
		return code, out.String(), errb.String()
	}

	if code, out, errs := cf("", "t"); code != 0 || !strings.Contains(out, "syncs as a whole") || !strings.Contains(out, "A") {
		t.Fatalf("list: %d %q %q", code, out, errs)
	}
	if code, _, errs := cf("off", "t", "A", "--remove-local"); code != 2 || !strings.Contains(errs, "flags must come before arguments") {
		t.Fatalf("flag after argument: %d %q", code, errs)
	}
	if _, err := cl.FolderApply("t", "A", "x"); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("switch-on in whole mode: %v", err)
	}
	// Without --yes the answer is asked; "n" changes nothing.
	defer func(o io.Reader) { stdin = o }(stdin)
	stdin = strings.NewReader("n\n")
	if code, out, _ := cf("enable", "t"); code != 1 || !strings.Contains(out, "[y/N]") || !strings.Contains(out, "still syncs as a whole") {
		t.Fatalf("enable declined: %d %q", code, out)
	}
	if l, err := cl.Folders("t"); err != nil || l.Mode == "units" {
		t.Fatalf("declined enable changed the mode: %+v %v", l, err)
	}
	if code, out, errs := cf("enable", "--yes", "--off", "B", "t"); code != 0 || !strings.Contains(out, "on:  A") || !strings.Contains(out, "off: B") {
		t.Fatalf("enable: %d %q %q", code, out, errs)
	}
	l, err := cl.Folders("t")
	if err != nil || l.Mode != "units" || len(l.Folders) != 2 || l.Folders[0].State != "on" || l.Folders[1].State != "off" {
		t.Fatalf("list after enable: %+v %v", l, err)
	}
	if code, _, errs := cf("enable", "--yes", "t"); code != 1 || !strings.Contains(errs, "already") {
		t.Fatalf("second enable: %d %q", code, errs)
	}
	if code, out, errs := cf("on", "--yes", "t", "B"); code != 0 || !strings.Contains(out, "identical on both sides") {
		t.Fatalf("on: %d %q %q", code, out, errs)
	}
	if l, _ := cl.Folders("t"); l.Folders[1].State != "on" {
		t.Fatalf("B is not on: %+v", l)
	}
	if code, out, errs := cf("off", "--remove-local", "t", "B"); code != 0 || !strings.Contains(out, "cloud copy was not touched") || !strings.Contains(out, "trash") {
		t.Fatalf("off: %d %q %q", code, out, errs)
	}
	if _, err := os.Stat(filepath.Join(e.local, "B")); err == nil {
		t.Fatal("the local folder B is still there")
	}
	if b, _ := os.ReadFile(filepath.Join(cloud, "B", "b.txt")); string(b) != "content B" {
		t.Fatalf("the cloud copy changed: %q", b)
	}
	var tout, terr strings.Builder
	if code := run([]string{"trash", "list", "--config", e.cfg, "t"}, &tout, &terr); code != 0 || !strings.Contains(tout.String(), "B/b.txt") {
		t.Fatalf("trash list: %d %q %q", code, tout.String(), terr.String())
	}
}
