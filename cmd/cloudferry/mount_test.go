package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fakeMounts(t *testing.T, points ...string) {
	t.Helper()
	old := mountTable
	mountTable = func() (map[string]bool, error) {
		m := map[string]bool{}
		for _, p := range points {
			m[filepath.Clean(p)] = true
		}
		return m, nil
	}
	t.Cleanup(func() { mountTable = old })
}

func countSize(c *sizeCache, dir string) int64 {
	e := &sizeEntry{busy: true}
	c.count(dir, e)
	return e.size
}

// A mount point nested inside a folder is not walked; a folder that is itself
// a mount point is not walked at all and sized 0.
func TestSizeCacheSkipsMountPoints(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Docs", "mnt"), 0o755)
	os.WriteFile(filepath.Join(root, "Docs", "a"), []byte("12345"), 0o644)
	os.WriteFile(filepath.Join(root, "Docs", "mnt", "big"), []byte("0123456789"), 0o644)
	fakeMounts(t, filepath.Join(root, "Docs", "mnt"), filepath.Join(root, "Drive"))
	os.MkdirAll(filepath.Join(root, "Drive"), 0o755)
	os.WriteFile(filepath.Join(root, "Drive", "x"), []byte("xxxx"), 0o644)
	c := newSizeCache()
	c.limit = time.Minute
	if n := countSize(c, filepath.Join(root, "Docs")); n != 5 {
		t.Fatalf("nested mount was walked: size %d, want 5", n)
	}
	if n := countSize(c, filepath.Join(root, "Drive")); n != 0 {
		t.Fatalf("mount point was walked: size %d, want 0", n)
	}
	b := &daemonBackend{}
	if n := b.sizeOf(filepath.Join(root, "Drive")); n != 0 {
		t.Fatalf("sizeOf mount point = %d, want 0 at once", n)
	}
	// an unreadable mount table fails closed
	mountTable = func() (map[string]bool, error) { return nil, os.ErrPermission }
	if n := countSize(c, filepath.Join(root, "Docs")); n != 0 {
		t.Fatalf("size with unreadable table = %d, want 0", n)
	}
}
