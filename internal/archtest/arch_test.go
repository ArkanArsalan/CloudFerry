// Package archtest enforces the import rules of the three seams (Provider,
// Engine, Platform) so code above a seam never names what is below it.
package archtest

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const mod = "github.com/ArkanArsalan/CloudFerry/"

type pkg struct {
	ImportPath string
	Imports    []string
}

// listPackages lists the packages as goos builds them.
func listPackages(t *testing.T, goos string) []pkg {
	t.Helper()
	cmd := exec.Command("go", "list", "-json", "./...")
	cmd.Dir = "../.."
	cmd.Env = append(os.Environ(), "GOOS="+goos)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, errb.String())
	}
	var pkgs []pkg
	dec := json.NewDecoder(&out)
	for dec.More() {
		var p pkg
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		p.ImportPath = strings.TrimPrefix(p.ImportPath, mod)
		pkgs = append(pkgs, p)
	}
	if len(pkgs) < 5 {
		t.Fatalf("go list found only %d packages", len(pkgs))
	}
	return pkgs
}

// under reports whether path is dir or inside it.
func under(path, dir string) bool { return path == dir || strings.HasPrefix(path, dir+"/") }

func anyUnder(path string, dirs ...string) bool {
	for _, d := range dirs {
		if under(path, d) {
			return true
		}
	}
	return false
}

// isStd reports whether an import path is in the standard library (no dot in the first element).
func isStd(imp string) bool { return !strings.Contains(strings.SplitN(imp, "/", 2)[0], ".") }

func TestImportRules(t *testing.T) {
	core := []string{"internal/syncer", "internal/journal", "internal/watcher", "internal/config", "internal/history", "internal/ipc"}
	// The files of one system do not show in the other's list: check both.
	for _, p := range append(listPackages(t, "linux"), listPackages(t, "windows")...) {
		for _, imp := range p.Imports {
			bad := func(why string) { t.Errorf("%s imports %s: %s", p.ImportPath, imp, why) }
			rel := strings.TrimPrefix(imp, mod)
			isInternal := rel != imp

			if rel == "internal/engine/rclonecmd" &&
				anyUnder(p.ImportPath, append(core, "internal/engine", "internal/provider")...) &&
				p.ImportPath != "internal/engine/rclonecmd" {
				bad("only cmd may use the rclone engine directly")
			}
			if imp == "os/exec" && anyUnder(p.ImportPath, append(core, "internal/engine")...) &&
				!under(p.ImportPath, "internal/engine/rclonecmd") {
				bad("only internal/engine/rclonecmd may start processes")
			}
			if under(p.ImportPath, "api") && (isInternal || !isStd(imp)) {
				bad("package api must use only the standard library (the desktop app imports it)")
			}
			if isInternal && under(p.ImportPath, "internal/config") {
				bad("internal/config must not import internal packages")
			}
			if rel == "internal/platform/linux" && !anyUnder(p.ImportPath, "internal/platform", "cmd") {
				bad("only cmd and internal/platform may use the Linux platform")
			}
			if rel == "internal/platform/windows" && !anyUnder(p.ImportPath, "internal/platform", "cmd") {
				bad("only cmd and internal/platform may use the Windows platform")
			}
		}
	}
}

// TestNoProviderNames: only cmd and internal/provider may name a cloud.
func TestNoProviderNames(t *testing.T) {
	root := "../.."
	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if under(rel, "internal/provider") || under(rel, "internal/archtest") {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, cloud := range []string{"icloud", "onedrive"} {
			// The Windows platform names OneDrive as a program of the system,
			// whose folders are never synced; it is not a cloud of a pair there.
			if cloud == "onedrive" && rel == "internal/platform/windows/onedrive_windows.go" {
				continue
			}
			if strings.Contains(strings.ToLower(string(b)), cloud) {
				t.Errorf("%s mentions %q: provider names belong in internal/provider", rel, cloud)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
