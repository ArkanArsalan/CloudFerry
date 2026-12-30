package windows

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestKnownFolders(t *testing.T) {
	got, err := KnownFolders()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 6 {
		t.Errorf("got %v", got)
	}
	for _, name := range []string{"Desktop", "Documents", "Pictures", "Music", "Videos", "Downloads"} {
		p := got[name]
		if !filepath.IsAbs(p) || !strings.EqualFold(filepath.Base(p), name) {
			t.Errorf("%s: %q", name, p)
		}
		inner, err := InnerMounts(p)
		t.Logf("%s: %s, junctions inside: %v %v", name, p, inner, err)
	}
}
