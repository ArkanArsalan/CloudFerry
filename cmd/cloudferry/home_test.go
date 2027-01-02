package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
)

// SAFETY: a fake HOME in a temp dir; no rclone, no remotes.

// checkHome refuses every unsafe home folder with a clear reason.
func TestCheckHomeRefusals(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	pairLocal := filepath.Join(home, "Fedora Link")
	otherLocal := filepath.Join(home, "OtherPair")
	for _, d := range []string{"Fedora Link", "OtherPair", "Documents", "Mounted", "HasMount", ".hidden", "cfgdir", "Real"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	os.WriteFile(filepath.Join(home, "file"), nil, 0o644)
	os.Symlink(filepath.Join(home, "Real"), filepath.Join(home, "LinkToReal"))
	env := config.Env{
		Dirs: config.Dirs{Home: home, Config: filepath.Join(home, "cfgdir"), State: filepath.Join(base, "st"),
			Data: filepath.Join(base, "da"), Runtime: filepath.Join(base, "rt")},
		Providers: []string{"icloud"},
		CheckSyncDir: func(p string) error {
			if filepath.Base(p) == "Mounted" {
				return os.ErrPermission // stands for "is a mount point"
			}
			return nil
		},
	}
	cfg := &config.Config{Pairs: []config.Pair{{Name: "a", Local: pairLocal}, {Name: "b", Local: otherLocal}}}
	a := &app{setup: &setup{env: env, cfg: cfg, inner: func(p string) ([]string, error) {
		if filepath.Base(p) == "HasMount" {
			return []string{p + "/mnt"}, nil
		}
		return nil, nil
	}}, resolvedCfg: cfg, rcloneConfig: filepath.Join(base, "rc.conf")}
	wd := a.paths("a").WorkDir

	// The answer is the long name; a temporary folder of Windows can be a short one.
	if real, err := a.checkHome(wd, "Documents"); err != nil || !config.SamePath(config.LongPath(real), config.LongPath(filepath.Join(home, "Documents"))) {
		t.Fatalf("a good folder was refused: %q %v", real, err)
	}
	for name, want := range map[string]string{
		".hidden":     "visible folder",
		"file":        "not a folder",
		"LinkToReal":  "symbolic link",
		"Mounted":     "not usable as a sync folder",
		"HasMount":    "mount point lies inside",
		"Fedora Link": "overlaps pair",
		"OtherPair":   "overlaps pair",
		"cfgdir":      "config directory",
		"missing":     "cannot use",
		"a/b":         "visible folder",
	} {
		_, err := a.checkHome(wd, name)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", name, want, err)
		}
	}
}
