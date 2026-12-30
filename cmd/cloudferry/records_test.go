package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A "[" in the path must not hide the listings that keep another account out.
func TestHasRecordsInASpecialFolder(t *testing.T) {
	work := filepath.Join(t.TempDir(), "state [1]")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	if hasRecords(work, false) {
		t.Fatal("an empty folder has records")
	}
	putFile(t, filepath.Join(work, "a..b.path1.lst"), "listing", 0o600)
	if !hasRecords(work, false) {
		t.Error("the listing is not found")
	}
}
