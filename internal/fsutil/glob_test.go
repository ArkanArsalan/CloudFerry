package fsutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGlobEscape(t *testing.T) {
	names := []string{"a[1]b", "a]b", "a[b", "plain"}
	if runtime.GOOS != "windows" { // Windows forbids these in a name
		names = append(names, "a*b", "a?b", `a\b`, `a\[b]*`)
	}
	for _, name := range names {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "x.lck"), "")
		got, err := filepath.Glob(filepath.Join(GlobEscape(dir), "*.lck"))
		if err != nil || len(got) != 1 || got[0] != filepath.Join(dir, "x.lck") {
			t.Errorf("%q: %v %v", name, got, err)
		}
	}
}
