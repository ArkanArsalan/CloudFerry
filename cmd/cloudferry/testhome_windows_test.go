package main

import (
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform/windows"
)

// testHome makes Windows keep the usual folders in the home folder of the test,
// where it would keep them if that were the user's.
func testHome(t testing.TB, home string) {
	t.Helper()
	old := windows.KnownFolderLookup
	windows.KnownFolderLookup = func() (map[string]string, error) {
		folders, err := old()
		for name := range folders {
			folders[name] = filepath.Join(home, name)
		}
		return folders, err
	}
	t.Cleanup(func() { windows.KnownFolderLookup = old })
}
