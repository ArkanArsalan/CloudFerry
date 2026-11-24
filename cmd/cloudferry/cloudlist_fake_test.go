package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

// SAFETY: a shell script stands in for rclone and answers from canned JSON; no
// real rclone, no remotes, no config.
func fakeListBackend(t *testing.T, remotePath string) *daemonBackend {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "rclone")
	body := "#!/bin/sh\nfor a; do last=\"$a\"; done\ncase \"$last\" in\n" +
		"'fake:Work')  echo '[{\"Name\":\"fedora link 2\",\"IsDir\":true},{\"Name\":\"Fedora Link\",\"IsDir\":true},{\"Name\":\"Fedora Linked\",\"IsDir\":true},{\"Name\":\"b.txt\",\"Size\":3,\"IsDir\":false},{\"Name\":\"Ünï café\",\"IsDir\":true}]';;\n" +
		"'fake:Work/Fedora Link 2'|'fake:Work/Fedora Linked'|'fake:Work/Fedora Link/Sub') echo '[{\"Name\":\"x\",\"IsDir\":true}]';;\n" +
		"'fake:Work/gone') exit 3;;\n*) exit 1;;\nesac\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	d := &pairDaemon{pair: config.Pair{Name: "t", Remote: "fake", RemotePath: remotePath}}
	a := &app{runner: &rclonecmd.Runner{RclonePath: script}}
	return &daemonBackend{ds: []*pairDaemon{d}, onb: &onboarder{a: a}}
}

func TestCloudListNestedCloudFolderMarksAndSiblings(t *testing.T) {
	b := fakeListBackend(t, "Work/Fedora Link")
	ctx := context.Background()
	l, err := b.CloudList(ctx, "t", "Work")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	marks := map[string]string{}
	for _, e := range l.Entries {
		names = append(names, e.Name)
		marks[e.Name] = e.Sync
	}
	if l.InsideCloudFolder || marks["Fedora Link"] != "cloud_folder" || marks["Fedora Linked"] != "" || marks["fedora link 2"] != "" {
		t.Errorf("marks %v inside=%v", marks, l.InsideCloudFolder)
	}
	// folders first, then case-insensitive name
	want := []string{"Fedora Link", "fedora link 2", "Fedora Linked", "Ünï café", "b.txt"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order %v, want %v", names, want)
		}
	}
	for rel, inside := range map[string]bool{"Work/Fedora Link 2": false, "Work/Fedora Linked": false, "Work/Fedora Link/Sub": true} {
		l, err := b.CloudList(ctx, "t", rel)
		if err != nil || l.InsideCloudFolder != inside {
			t.Errorf("%s: inside=%v err=%v, want %v", rel, l.InsideCloudFolder, err, inside)
		}
		for _, e := range l.Entries {
			if e.Sync != "" {
				t.Errorf("%s: mark %q", rel, e.Sync)
			}
		}
	}
	if _, err := b.CloudList(ctx, "t", "Work/gone"); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("missing folder: %v", err)
	}
	if _, err := b.CloudList(ctx, "nope", ""); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("unknown pair: %v", err)
	}
}

func TestCloudListWholeDriveIsInsideCloudFolder(t *testing.T) {
	b := fakeListBackend(t, "")
	l, err := b.CloudList(context.Background(), "t", "Work")
	if err != nil || !l.InsideCloudFolder {
		t.Fatalf("inside=%v err=%v, want true", l.InsideCloudFolder, err)
	}
	for _, e := range l.Entries {
		if e.Sync == "cloud_folder" {
			t.Errorf("%s: cloud_folder mark without a cloud folder", e.Name)
		}
	}
}
