package rclonecmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeListing(t *testing.T, dir string, entries int) {
	t.Helper()
	var b strings.Builder
	b.WriteString("# bisync listing v1 from 2026-11-15T00:00:00+0000\n")
	for i := 0; i < entries; i++ {
		fmt.Fprintf(&b, "- 1 - - 2026-11-15T00:00:00.0+0000 \"f%d\"\n", i)
	}
	for _, n := range []string{"a..b.path1.lst", "a..b.path2.lst"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func listingDir(t *testing.T, n int) string {
	d := t.TempDir()
	writeListing(t, d, n)
	return d
}

// bisync's rule, measured on rclone 1.75.2: trips when 100*deletes/entries > percent.
func trips(deletes, entries, pct int) bool { return 100*deletes > pct*entries }

func TestEffectiveMaxDelete(t *testing.T) {
	cases := []struct{ entries, configured, want int }{
		{5, 25, 60},   // 4 files + marker: 3 deletes pass (k=3), all 4 trip
		{10, 25, 40},  // 4 of 10 = 40 % passes
		{3, 25, 34},   // 2 files + marker: k=1
		{2, 25, 25},   // k<1: configured
		{400, 25, 25}, // large folder keeps the configured percent
		{10, 60, 60},  // never lowered
	}
	for _, c := range cases {
		if got := effectiveMaxDelete(listingDir(t, c.entries), c.configured); got != c.want {
			t.Errorf("entries=%d configured=%d: got %d want %d", c.entries, c.configured, got, c.want)
		}
	}
	if p := effectiveMaxDelete(listingDir(t, 5), 25); trips(3, 5, p) || !trips(4, 5, p) {
		t.Error("4 files + marker: 3 deletes pass, deleting all 4 trips")
	}
	if !trips(5, 10, effectiveMaxDelete(listingDir(t, 10), 25)) {
		t.Error("5 deletes of 10 files must trip")
	}
	if p := effectiveMaxDelete(listingDir(t, 3), 25); trips(1, 3, p) || !trips(2, 3, p) {
		t.Error("2 files + marker: 1 delete passes, both trip")
	}
	if p := effectiveMaxDelete(listingDir(t, 400), 25); !trips(101, 400, p) || trips(100, 400, p) {
		t.Error("large folder: 25 % applies")
	}
}

func TestEffectiveMaxDeleteNoListing(t *testing.T) {
	dir := t.TempDir()
	if got := effectiveMaxDelete(dir, 25); got != 25 {
		t.Errorf("no listing: got %d", got)
	}
	if got := effectiveMaxDelete(filepath.Join(dir, "missing"), 30); got != 30 {
		t.Errorf("missing workdir: got %d", got)
	}
	os.WriteFile(filepath.Join(dir, "a..b.path1.lst"), nil, 0o600) // empty listing
	if got := effectiveMaxDelete(dir, 25); got != 25 {
		t.Errorf("empty listing: got %d", got)
	}
}

func TestSyncPassesEffectivePercent(t *testing.T) {
	e := newFake(t, scenario{})
	if err := os.MkdirAll(e.req.WorkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeListing(t, e.req.WorkDir, 10)
	e.sync(context.Background())
	args, _ := e.dumped()
	found := false
	for i, a := range args {
		if a == "--max-delete" {
			found = true
			if args[i+1] != "40" {
				t.Errorf("--max-delete = %s, want 40", args[i+1])
			}
		}
		if a == "--force" {
			t.Error("--force must not appear")
		}
	}
	if !found {
		t.Error("no --max-delete")
	}
}

// A work dir with characters that a glob reads as a pattern: the listings are
// still found (the delete guard) and rewritten (newest wins).
func TestListingsInAFolderWithGlobCharacters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state [1]")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeListing(t, dir, 10)
	if got := effectiveMaxDelete(dir, 25); got != 40 {
		t.Errorf("effective percent %d, want 40", got)
	}
	dropFromListings(dir, []string{"f1"})
	b, err := os.ReadFile(filepath.Join(dir, "a..b.path1.lst"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"f1"`) || !strings.Contains(string(b), `"f2"`) {
		t.Errorf("listing not rewritten:\n%s", b)
	}
}
