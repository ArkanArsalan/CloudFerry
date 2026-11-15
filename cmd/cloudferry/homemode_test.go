package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// SAFETY: a fake home, a fake rclone script that finds no cloud folder; no real rclone or remote.

// Home mode through the API on a freshly added pair, nothing linked: AddPair
// writes home_mode and starts the pair in folder mode with nothing on; the list
// shows the visible folders with where, suggested (also a localized XDG name),
// sizes that go from -1 to known, and the top-level files; hidden folders never.
func TestHomeModeAddPairAndList(t *testing.T) {
	root := t.TempDir()
	fake := filepath.Join(root, "rclone")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := config.Env{
		Dirs:         config.Dirs{Home: filepath.Join(root, "h"), Config: filepath.Join(root, "c"), State: filepath.Join(root, "s"), Data: filepath.Join(root, "d"), Runtime: filepath.Join(root, "r")},
		Providers:    provider.Names(),
		CheckSyncDir: func(string) error { return nil },
	}
	home := env.Dirs.Home
	for _, d := range []string{"Dokumente", "Videos", "Zebra", ".hidden", ".config"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	os.WriteFile(filepath.Join(home, "Dokumente", "a.txt"), []byte("12345"), 0o644)
	os.WriteFile(filepath.Join(home, "top.txt"), []byte("xyz"), 0o644)
	os.WriteFile(filepath.Join(home, ".config", "user-dirs.dirs"), []byte("XDG_DOCUMENTS_DIR=\"$HOME/Dokumente\"\n"), 0o644)
	cfgPath := filepath.Join(env.Dirs.Config, "config.toml")
	os.MkdirAll(env.Dirs.Config, 0o755)
	os.WriteFile(cfgPath, []byte("[daemon]\nnotifications = true\n"), 0o600)
	cl, a := onboardingBackend(t, env, cfgPath, &daemonBackend{})
	a.runner = &rclonecmd.Runner{RclonePath: fake}

	if _, err := cl.AddPair(api.AddPairRequest{Name: "h", Local: filepath.Join(home, "x"), RemotePath: "Fedora Link", HomeMode: true}); err == nil {
		t.Fatal("home_mode with a local was accepted")
	}
	p, err := cl.AddPair(api.AddPairRequest{Name: "h", RemotePath: "Fedora Link", HomeMode: true})
	if err != nil || !p.HomeMode || !p.Linked || p.Local != home {
		t.Fatalf("AddPair: %+v %v", p, err)
	}
	if b, _ := os.ReadFile(cfgPath); !strings.Contains(string(b), "home_mode = true") || strings.Contains(string(b), "local") {
		t.Fatalf("config:\n%s", b)
	}
	st, err := (units.Store{Dir: a.paths("h").WorkDir}).Load()
	if err != nil || st.Mode != units.ModeUnits || !st.HomeMode || st.Root.On || len(st.Units) != 0 {
		t.Fatalf("state: %+v %v", st, err)
	}
	var l api.HomeFolderList
	var sizeOK bool
	for i := 0; i < 100 && !sizeOK; i++ {
		if l, err = cl.HomeFolders("h"); err != nil {
			t.Fatal(err)
		}
		for _, f := range l.Folders {
			sizeOK = sizeOK || (f.Name == "Dokumente" && f.SizeBytes == 5)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sizeOK || !l.HomeMode || l.RootFiles == nil || l.RootFiles.State != "off" || l.RootFiles.Count != 1 || l.RootFiles.SizeBytes != 3 {
		t.Fatalf("list: %+v root %+v", l, l.RootFiles)
	}
	got := map[string]bool{}
	for _, f := range l.Folders {
		got[f.Name] = f.Suggested
		if f.State != "off" || f.Where != "local" {
			t.Errorf("%+v", f)
		}
	}
	if len(got) != 3 || !got["Dokumente"] || !got["Videos"] || got["Zebra"] {
		t.Fatalf("folders/suggested: %v", got)
	}
}

// The size cache never blocks: -1 first, then the counted size, kept.
func TestSizeCacheCountsInBackground(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "f"), []byte("1234567"), 0o644)
	c := newSizeCache()
	if c.Get(d) != -1 {
		t.Fatal("first answer should be -1")
	}
	waitCond(t, "the size", func() bool { return c.Get(d) == 7 })
}
