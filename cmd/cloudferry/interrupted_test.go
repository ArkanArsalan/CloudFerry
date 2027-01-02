package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cutOff makes this copy one whose programs in dir may be of two versions.
func cutOff(t *testing.T, dir string) {
	t.Helper()
	old := mayRun
	mayRun = func() error { return refuseCutOff(dir) }
	t.Cleanup(func() { mayRun = old })
}

// fakeRecordingRclone is the real rclone that writes down every call.
func fakeRecordingRclone(f fakeRun) {
	f.logCall(f.P["log"])
	f.passOn()
}

// recordRclone puts an rclone before the real one that writes down every call,
// and returns where.
func (e *testEnv) recordRclone(t *testing.T) (calls string) {
	t.Helper()
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls.log")
	fake := fakeProgram(t, dir, "rclone", fakeSpec{Kind: "record", P: map[string]string{"real": real, "log": calls}})
	cfg, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg = []byte(strings.Replace(string(cfg), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", fake), 1))
	if err := os.WriteFile(e.cfg, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	return calls
}

// files lists every file below the roots with its content.
func files(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	found := map[string]string{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			found[path] = string(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

// "sync" and "link" run rclone without the daemon, so they refuse too.
func TestSyncAndLinkRefuseWhileTheSetupIsCutOff(t *testing.T) {
	for _, c := range []struct {
		name   string
		linked bool
		args   [][]string
	}{
		{"sync", true, [][]string{{"sync"}, {"sync", "t"}, {"sync", "--confirm-deletes", "t"}}},
		{"link", false, [][]string{{"link", "--yes", "t"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newTestEnv(t)
			e.needRclone(t)
			if c.linked {
				e.linkFiles(t)
			}
			// What a sync or a link would carry over.
			e.put(t, e.local, "new-here.txt", "here")
			e.put(t, filepath.Join(e.remote, "CF"), "new-there.txt", "there")
			calls := e.recordRclone(t)
			dir := t.TempDir()
			e.put(t, dir, "update.pending", "")
			cutOff(t, dir)
			before := files(t, e.root)

			for _, args := range c.args {
				code, out, errs := e.cf(args...)
				want := "cloudferry " + c.name + ": the last update of CloudFerry was interrupted, so syncing is stopped"
				if code != 1 || !strings.HasPrefix(errs, want) {
					t.Errorf("%q: exit %d: %s%s", args, code, out, errs)
				}
			}
			if b, err := os.ReadFile(calls); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("rclone was called (%v):\n%s", err, b)
			}
			if after := files(t, e.root); !maps.Equal(after, before) {
				t.Errorf("files changed: %v, were %v", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
			// Help and usage errors are as before.
			var out, errb strings.Builder
			if code := run([]string{c.name, "--help"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "Usage: cloudferry "+c.name) {
				t.Errorf("--help: exit %d: %s%s", code, out.String(), errb.String())
			}
			errb.Reset()
			if code := run([]string{c.name, "--bogus"}, &out, &errb); code != 2 {
				t.Errorf("--bogus: exit %d: %s", code, errb.String())
			}
		})
	}
}

// The Windows setup leaves update.pending beside the programs when it was cut
// off. "cloudferry run" then refuses, whoever starts it.
func TestRunRefusesWhileTheSetupIsCutOff(t *testing.T) {
	e := newTestEnv(t)
	dir := t.TempDir()
	if err := refuseCutOff(dir); err != nil {
		t.Fatalf("without the marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update.pending"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cutOff(t, dir)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a daemon that starts all the same ends at once
	var out, errb strings.Builder
	code := runDaemon(ctx, []string{"--config", e.cfg}, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "was interrupted, so syncing is stopped until the setup has run again") {
		t.Fatalf("exit %d: %s%s", code, out.String(), errb.String())
	}
}
