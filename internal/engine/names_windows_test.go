package engine

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// FoldName agrees with NTFS itself: a name that opens the file of another
// spelling is the same name.
func TestWindowsFoldNameAsNTFS(t *testing.T) {
	for _, p := range [][2]string{
		{"a", "A"}, {"ß", "ẞ"}, {"ß", "SS"}, {"ı", "I"}, {"ı", "i"}, {"İ", "i"}, {"İ", "I"},
		{"σ", "Σ"}, {"ς", "Σ"}, {"ς", "σ"}, {"é", "É"}, {"é", "e"}, {"é", "e\u0301"}, {"ǅ", "ǆ"}, {"ǅ", "Ǆ"},
		{"k", "\u212A"}, {"å", "\u212B"}, {"ﬀ", "FF"}, {"ÿ", "Ÿ"}, {"µ", "Μ"}, {"ſ", "S"}, {"𐐨", "𐐀"},
		{"ꭰ", "Ꭰ"}, {"ა", "Ა"},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, p[0]), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := os.Lstat(filepath.Join(dir, p[1]))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		one, fold := err == nil, FoldName(p[0]) == FoldName(p[1])
		t.Logf("%q and %q: one name on NTFS %v", p[0], p[1], one)
		if one != fold {
			t.Errorf("%q and %q: NTFS says one name %v, FoldName says %v", p[0], p[1], one, fold)
		}
	}
}
