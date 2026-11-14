package linux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

var testExt = platform.FileManagerExt{
	Script: []byte("# Managed by CloudFerry. v1\nprint('x')\n"),
	Icons:  map[string][]byte{"emblem-cloudferry-synced.svg": []byte("<!-- Managed by CloudFerry -->\n<svg/>\n")},
}

func newTestNautilus(t *testing.T) (*Nautilus, *int) {
	t.Helper()
	root := t.TempDir()
	calls := 0
	return &Nautilus{DataHome: root, HostLibs: []string{filepath.Join(root, "nolib.so")},
		UpdateIconCache: func(string) error { calls++; return nil }}, &calls
}

func TestNautilusInstallStatusUninstall(t *testing.T) {
	n, cache := newTestNautilus(t)
	if st, _ := n.Status(testExt); st.State != "not installed" || st.Host {
		t.Fatalf("status = %+v", st)
	}
	steps, err := n.Install(testExt)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(steps, "\n")
	if !strings.Contains(all, "sudo dnf install nautilus-python") || !strings.Contains(all, "nautilus -q") {
		t.Errorf("steps = %q", steps)
	}
	if *cache != 1 {
		t.Errorf("icon cache refreshed %d times", *cache)
	}
	if st, _ := n.Status(testExt); st.State != "installed" {
		t.Errorf("status = %+v", st)
	}
	// nautilus-python present: no dnf step
	lib := filepath.Join(n.DataHome, "lib.so")
	os.WriteFile(lib, nil, 0o644)
	n.HostLibs = []string{lib}
	steps, _ = n.Install(testExt)
	if strings.Contains(strings.Join(steps, "\n"), "dnf") {
		t.Errorf("steps = %q", steps)
	}
	// a newer embedded copy makes the installed one outdated
	newer := testExt
	newer.Script = []byte("# Managed by CloudFerry. v2\n")
	if st, _ := n.Status(newer); st.State != "outdated" || !st.Host {
		t.Errorf("status = %+v", st)
	}
	removed, skipped, err := n.Uninstall(testExt)
	if err != nil || len(removed) != 2 || len(skipped) != 0 {
		t.Fatalf("uninstall = %v %v %v", removed, skipped, err)
	}
	if _, err := os.Stat(n.scriptPath()); !os.IsNotExist(err) {
		t.Error("script still there")
	}
}

func TestNautilusNeverTouchesForeignFiles(t *testing.T) {
	n, _ := newTestNautilus(t)
	foreign := n.scriptPath()
	os.MkdirAll(filepath.Dir(foreign), 0o755)
	os.WriteFile(foreign, []byte("# mine\n"), 0o644)
	if _, err := n.Install(testExt); err == nil || !strings.Contains(err.Error(), "not written by CloudFerry") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(n.iconDir()); !os.IsNotExist(err) {
		t.Error("icons were written although the script is foreign")
	}
	removed, skipped, err := n.Uninstall(testExt)
	if err != nil || len(removed) != 0 || len(skipped) != 1 {
		t.Fatalf("uninstall = %v %v %v", removed, skipped, err)
	}
	if b, _ := os.ReadFile(foreign); string(b) != "# mine\n" {
		t.Error("foreign file changed")
	}
	if st, _ := n.Status(testExt); st.State != "not installed" || len(st.Foreign) != 1 {
		t.Errorf("status = %+v", st)
	}
}

func TestNewNautilusDataHome(t *testing.T) {
	n, err := NewNautilus(func(k string) string { return map[string]string{"HOME": "/h", "XDG_DATA_HOME": "rel"}[k] })
	if err != nil || n.DataHome != "/h/.local/share" {
		t.Errorf("%v %v", n, err)
	}
	n, _ = NewNautilus(func(k string) string { return map[string]string{"XDG_DATA_HOME": "/x"}[k] })
	if n.DataHome != "/x" {
		t.Errorf("DataHome = %s", n.DataHome)
	}
}

// A symlinked target must never let install or uninstall touch the link's destination file.
func TestNautilusSymlinkedTargets(t *testing.T) {
	n, _ := newTestNautilus(t)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(n.scriptPath()), 0o755); err != nil {
		t.Fatal(err)
	}
	// 1. link to a foreign (unmarked) file: install refuses, file intact.
	foreign := filepath.Join(outside, "mine.py")
	os.WriteFile(foreign, []byte("print('mine')\n"), 0o644)
	if err := os.Symlink(foreign, n.scriptPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := n.Install(testExt); err == nil {
		t.Fatal("install replaced a link to a foreign file")
	}
	if b, _ := os.ReadFile(foreign); string(b) != "print('mine')\n" {
		t.Fatalf("foreign file changed: %q", b)
	}
	// 2. link to a marked file: install and uninstall act on the link, not the destination.
	os.Remove(n.scriptPath())
	marked := filepath.Join(outside, "dev.py")
	os.WriteFile(marked, []byte("# Managed by CloudFerry. dev\n"), 0o644)
	os.Symlink(marked, n.scriptPath())
	if _, err := n.Install(testExt); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(marked); string(b) != "# Managed by CloudFerry. dev\n" {
		t.Fatalf("install wrote through the link: %q", b)
	}
	os.Remove(n.scriptPath())
	os.Symlink(marked, n.scriptPath())
	if _, _, err := n.Uninstall(testExt); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marked); err != nil {
		t.Fatalf("uninstall removed the link destination: %v", err)
	}
}
