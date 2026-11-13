package rclonecmd

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// trashHolds reports whether any file under the trash root has this content.
func trashHolds(t *testing.T, root, content string) bool {
	found := false
	filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); string(b) == content {
				found = true
			}
		}
		return nil
	})
	return found
}

// A local file edited after Apply's compare (so not renamed) and a rename
// target that appeared in the cloud after the plan: the resync must not lose
// the local bytes (they must land in the trash dir).
func TestQALinkResyncKeepsLocalLoser(t *testing.T) {
	e, req := newLinkEnv(t)
	if _, err := e.runner.PreviewLink(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	// 1: differs on both sides, local not renamed (edited inside the window).
	e.write(e.local, "late.txt", "LOCAL-LATE-EDIT")
	e.write(e.remote, "late.txt", "cloud late")
	// 2: renamed local copy collides with a cloud file that just appeared.
	e.write(e.local, "doc.local-copy.txt", "LOCAL-RENAMED-COPY")
	e.write(e.remote, "doc.local-copy.txt", "cloud appeared")
	if _, err := e.runner.resyncOnce(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"LOCAL-LATE-EDIT", "LOCAL-RENAMED-COPY"} {
		if !trashHolds(t, e.trash, c) && !trashHolds(t, e.local, c) && !trashHolds(t, e.remote, c) {
			t.Errorf("DATA LOSS: local content %q is nowhere (trash %s)", c, e.trash)
		}
	}
}

// Rename succeeded, then the resync step fails: files stay renamed but intact,
// and the error must tell the user which were renamed.
func TestQALinkFailureAfterRenameIsReported(t *testing.T) {
	e, req := newLinkEnv(t)
	p := previewWithRemote(t, e, req)
	blocker := filepath.Join(t.TempDir(), "file")
	os.WriteFile(blocker, nil, 0o600)
	req.WorkDir = filepath.Join(blocker, "w") // MkdirAll fails after the rename
	_, err := e.runner.ApplyLink(context.Background(), req, p)
	if err == nil {
		t.Fatal("expected an error")
	}
	if e.read(e.local, "doc.local-copy.txt") != "local version" {
		t.Fatal("renamed local file is not intact")
	}
	if !strings.Contains(err.Error(), "doc.local-copy.txt") {
		t.Errorf("error does not say files were renamed: %v", err)
	}
}

func TestQAParseCombinedNames(t *testing.T) {
	c, err := parseCombined("* a differ\n+ sub/.cloudferry-marker\n= .cloudferry-marker\n+ x: file not in y\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.differ) != 1 || len(c.onlyLocal) != 2 || c.same != 0 {
		t.Fatalf("%+v", c)
	}
	if _, err := parseCombined("! bad\n"); err == nil {
		t.Fatal("! must abort")
	}
	if _, bad := checkErrors("ERROR : x differ: failed to open\n"); bad == "" {
		t.Fatal("real error hidden by a name ending in differ")
	}
}
