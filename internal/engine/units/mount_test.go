package units

import (
	"os"
	"path/filepath"
	"testing"
)

// A top-level home folder that is a mount point is refused from the mount
// table alone: the home check (which stats and resolves the path) is never
// called for it, and nothing is switched on, even in the cloud.
func TestHomeModeMountPointRefusedWithoutTouching(t *testing.T) {
	h := newHomeModePair(t)
	h.put(h.home, "Documents/a.txt", "a")
	os.MkdirAll(filepath.Join(h.home, "OneDrive"), 0o755)
	mount := filepath.Join(h.home, "OneDrive")
	old := IsMount
	IsMount = func(p string) bool { return p == mount }
	t.Cleanup(func() { IsMount = old })
	inner := h.m.HomeCheck
	h.m.HomeCheck = func(workDir, name string) (string, error) {
		if name == "OneDrive" {
			t.Error("HomeCheck called for a mount point")
		}
		return inner(workDir, name)
	}
	l, err := h.m.ListHomeMode(h.ctx, h.pr)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, f := range l.Folders {
		switch f.Name {
		case "OneDrive":
			found = true
			if f.Reason != mountReason || f.State != "off" {
				t.Fatalf("OneDrive: %+v", f)
			}
		case "Documents":
			if f.Reason != "" {
				t.Fatalf("Documents refused: %+v", f)
			}
		}
	}
	if !found {
		t.Fatal("OneDrive not listed")
	}
	if _, err := h.m.HomePreview(h.ctx, h.pr, "OneDrive"); err == nil {
		t.Fatal("preview of a mount point should be refused")
	}
	if (&Engine{HomeDir: h.home}).homeHas("OneDrive") != true {
		t.Fatal("homeHas should treat a mount point as present without a stat")
	}
}
