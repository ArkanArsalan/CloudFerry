package main

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

const (
	nfcName = "café.txt"
	nfdName = "café.txt"
)

func TestFindNameClashes(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{nfcName, nfdName, "plain.txt", "otheré.txt"} {
		if err := os.WriteFile(filepath.Join(d, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := findNameClashes(d)
	want := [][]string{{nfdName, nfcName}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("clashes = %q, want %q", got, want)
	}
}

// The warning wiring: a watcher event for a clashing name warns once (not per
// event), marks both paths, passes the events on unchanged, and clears when
// one file is renamed.
func TestNameClashWarning(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"sub/" + nfcName, "sub/" + nfdName} {
		if err := os.WriteFile(filepath.Join(d, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var warns []string
	var sets [][]string
	nc := newNameClashes(d, func(dir, name string) { warns = append(warns, clashMessage(dir, name)) },
		func(p []string) { sets = append(sets, p) })
	src := make(chan watcher.Event, 8)
	out := nc.tee(src)
	src <- watcher.Event{Op: watcher.OpCreate, Path: "sub/" + nfdName, Time: time.Now()}
	src <- watcher.Event{Op: watcher.OpWrite, Path: "sub/" + nfdName}
	src <- watcher.Event{Op: watcher.OpCreate, Path: "sub/ascii.txt"}
	for i := 0; i < 3; i++ {
		<-out
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "sub") || !strings.Contains(warns[0], "rename one") {
		t.Fatalf("warnings = %q, want exactly one naming the folder", warns)
	}
	if want := []string{"sub/" + nfdName, "sub/" + nfcName}; !reflect.DeepEqual(nc.Paths(), want) {
		t.Fatalf("paths = %q, want %q", nc.Paths(), want)
	}
	// resolve: rename one; the event for the new name clears the set
	if err := os.Rename(filepath.Join(d, "sub", nfdName), filepath.Join(d, "sub", "cafe2.txt")); err != nil {
		t.Fatal(err)
	}
	src <- watcher.Event{Op: watcher.OpCreate, Path: "sub/cafe2.txt"}
	<-out
	if len(nc.Paths()) != 0 || len(sets) != 2 {
		t.Fatalf("after the rename paths = %q, set updates = %d (want 0 paths, 2 updates)", nc.Paths(), len(sets))
	}
	close(src)
	if _, ok := <-out; ok {
		t.Fatal("output channel not closed with the input")
	}
}

// The start-up scan finds a clash that already exists, in a nested folder,
// skips ignored folders and symlinks, and honours the folder limit.
func TestNameClashScan(t *testing.T) {
	d := t.TempDir()
	for _, dir := range []string{"a/b", "skipme", "linked"} {
		if err := os.MkdirAll(filepath.Join(d, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"a/b/" + nfcName, "a/b/" + nfdName, "skipme/" + nfcName, "skipme/" + nfdName} {
		if err := os.WriteFile(filepath.Join(d, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Symlink(filepath.Join(d, "a"), filepath.Join(d, "linked", "loop"))
	var warns []string
	nc := newNameClashes(d, func(dir, name string) { warns = append(warns, dir) }, nil)
	nc.Scan(context.Background(), []string{"skipme"}, 100, time.Minute)
	if len(warns) != 1 || warns[0] != "a/b" {
		t.Fatalf("warnings for %q, want only a/b", warns)
	}
	if want := []string{"a/b/" + nfdName, "a/b/" + nfcName}; !reflect.DeepEqual(nc.Paths(), want) {
		t.Fatalf("paths = %q, want %q", nc.Paths(), want)
	}
	// limit: 2 folders (root and one more) never reach a/b
	nc2 := newNameClashes(d, func(string, string) {}, nil)
	nc2.Scan(context.Background(), nil, 2, time.Minute)
	if len(nc2.Paths()) != 0 {
		t.Fatalf("scan went past its folder limit: %q", nc2.Paths())
	}
}
