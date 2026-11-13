package trash

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestList(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "20240101T000000Z-1", "a", "b.txt"), "12345")
	write(t, filepath.Join(root, "20240102T000000Z-1", "z.txt"), "1")
	write(t, filepath.Join(root, "20240102T000000Z-1", "c.txt"), "12")
	write(t, filepath.Join(root, "notes", "x.txt"), "x")
	if err := os.Symlink("/etc/hostname", filepath.Join(root, "20240102T000000Z-1", "link")); err != nil {
		t.Fatal(err)
	}
	items, err := Trash{Root: root}.List()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		got = append(got, it.RunID+" "+it.Path)
	}
	want := []string{"20240102T000000Z-1 c.txt", "20240102T000000Z-1 z.txt", "20240101T000000Z-1 a/b.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if items[0].Size != 2 || items[2].Size != 5 || !items[2].RunTime.Equal(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("bad items: %+v", items)
	}
}

func TestRestore(t *testing.T) {
	root, local := t.TempDir(), t.TempDir()
	tr := Trash{Root: root}
	write(t, filepath.Join(root, "20240101T000000Z-1", "d", "f.txt"), "trashed")
	write(t, filepath.Join(root, "20240101T000000Z-1", "g.txt"), "trashed2")
	write(t, filepath.Join(local, "g.txt"), "current")

	got, err := tr.Restore(Item{RunID: "20240101T000000Z-1", Path: "d/f.txt"}, local)
	if err != nil || got != filepath.Join(local, "d", "f.txt") {
		t.Fatalf("restore: %q %v", got, err)
	}
	if b, _ := os.ReadFile(got); string(b) != "trashed" {
		t.Errorf("content %q", b)
	}
	if exists(filepath.Join(root, "20240101T000000Z-1", "d")) || !exists(filepath.Join(root, "20240101T000000Z-1")) {
		t.Error("empty parent dir must go, run dir with content must stay")
	}
	got, err = tr.Restore(Item{RunID: "20240101T000000Z-1", Path: "g.txt"}, local)
	if err != nil || got != filepath.Join(local, "g.restored.txt") {
		t.Fatalf("restore occupied: %q %v", got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(local, "g.txt")); string(b) != "current" {
		t.Error("original was touched")
	}
	if exists(filepath.Join(root, "20240101T000000Z-1")) {
		t.Error("empty run dir not removed")
	}
}

func TestPurgeAndEmpty(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "trash")
	now := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	old, recent := "20240121T120000Z-1", "20240229T120000Z-1" // 40 and 1 days
	write(t, filepath.Join(root, old, "a.txt"), "a")
	write(t, filepath.Join(root, recent, "b.txt"), "b")
	write(t, filepath.Join(root, "keep", "c.txt"), "c")
	write(t, filepath.Join(base, "outside.txt"), "o")
	tr := Trash{Root: root}
	n, err := tr.Purge(func(age time.Duration) bool { return age > 30*24*time.Hour }, now)
	if err != nil || n != 1 {
		t.Fatalf("purge: %d %v", n, err)
	}
	if exists(filepath.Join(root, old)) || !exists(filepath.Join(root, recent, "b.txt")) {
		t.Error("wrong runs purged")
	}
	if n, err = tr.Empty(); err != nil || n != 1 {
		t.Fatalf("empty: %d %v", n, err)
	}
	if exists(filepath.Join(root, recent)) || !exists(filepath.Join(root, "keep", "c.txt")) || !exists(filepath.Join(base, "outside.txt")) {
		t.Error("empty touched the wrong things")
	}
}

func TestPathSafety(t *testing.T) {
	base, local := t.TempDir(), t.TempDir()
	root := filepath.Join(base, "trash")
	write(t, filepath.Join(root, "20240101T000000Z-1", "a.txt"), "a")
	tr := Trash{Root: root}
	for _, p := range []string{"../../etc/x", "/etc/passwd", "..", "", "a/../../x"} {
		if _, err := tr.Restore(Item{RunID: "20240101T000000Z-1", Path: p}, local); err == nil {
			t.Errorf("path %q was accepted", p)
		}
	}
	if _, err := tr.Restore(Item{RunID: "../x", Path: "a.txt"}, local); err == nil {
		t.Error("bad run id accepted")
	}
	// A symlinked Root must be refused and its target left alone.
	target := filepath.Join(base, "target")
	write(t, filepath.Join(target, "20240101T000000Z-1", "a.txt"), "a")
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := (Trash{Root: link}).Purge(func(time.Duration) bool { return true }, time.Now()); err == nil {
		t.Error("purge through a symlinked root was accepted")
	}
	if _, err := (Trash{Root: link}).Empty(); err == nil || !exists(filepath.Join(target, "20240101T000000Z-1", "a.txt")) {
		t.Error("empty through a symlinked root")
	}
}
