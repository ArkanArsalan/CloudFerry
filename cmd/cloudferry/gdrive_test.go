package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
)

// SAFETY: a fake home and a fake rclone script; no real rclone or remote.

func TestAddPairGoogleDrive(t *testing.T) {
	root := t.TempDir()
	fake := filepath.Join(root, "rclone")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	env.Dirs.Home, env.Dirs.Config = filepath.Join(root, "h"), filepath.Join(root, "c")
	env.Dirs.State, env.Dirs.Data, env.Dirs.Runtime = filepath.Join(root, "s"), filepath.Join(root, "d"), filepath.Join(root, "r")
	env.CheckSyncDir = func(string) error { return nil }
	for _, d := range []string{env.Dirs.Home, env.Dirs.Config} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(env.Dirs.Config, "config.toml")
	cl, a := onboardingBackend(t, env, cfgPath, &daemonBackend{})
	a.runner = &rclonecmd.Runner{RclonePath: fake}

	for _, bad := range []string{"dropbox", "rclone"} {
		_, err := cl.AddPair(api.AddPairRequest{Name: "h", RemotePath: "CF", HomeMode: true, Provider: bad})
		if !errors.Is(err, api.ErrBadRequest) || !strings.Contains(err.Error(), "icloud, onedrive or gdrive") {
			t.Errorf("%s: %v", bad, err)
		}
	}
	p, err := cl.AddPair(api.AddPairRequest{Name: "h", RemotePath: "CF", HomeMode: true, Provider: "gdrive"})
	if err != nil || p.Provider != "gdrive" || p.ProviderLabel != "Google Drive" || p.AuthFlow != "browser" || p.Remote != "cf-h.drive:CF" {
		t.Fatalf("AddPair: %+v %v", p, err)
	}
}

// Switching away and back before any sign-in leaves the iCloud pair as it was.
func TestSwitchToGoogleDriveAndBack(t *testing.T) {
	r := newSwitchRig(t, "icloud", "")
	ctx := testCtx(t)
	filters := r.a.paths("x").Filters
	before := readFile(t, filters)

	p, err := r.b.SwitchProvider(ctx, "x", "gdrive")
	if err != nil || p.Provider != "gdrive" || p.ProviderLabel != "Google Drive" || p.Remote != "cf-x.drive:CF" {
		t.Fatalf("to gdrive: %+v %v", p, err)
	}
	p, err = r.b.SwitchProvider(ctx, "x", "icloud")
	if err != nil || p.Provider != "icloud" || p.Remote != "cf-x:CF" {
		t.Fatalf("back: %+v %v", p, err)
	}
	if got := readFile(t, r.a.cfgPath); got != r.cfgText {
		t.Errorf("config:\n%s", got)
	}
	if got := readFile(t, filters); got != before {
		t.Errorf("filters:\n%s", got)
	}
}

func TestBrowserFailureNamesTheCloud(t *testing.T) {
	for _, c := range []struct{ cloud, code, raw, want string }{
		{"onedrive", codeOffline, "no such host", "CloudFerry could not reach Microsoft. Check your internet connection and try again."},
		{"onedrive", codeOther, "boom", "The sign-in with Microsoft did not finish. Nothing was changed. Try again."},
		{"gdrive", codeOffline, "no such host", "CloudFerry could not reach Google. Check your internet connection and try again."},
		{"gdrive", codeOther, "boom", "The sign-in with Google did not finish. Nothing was changed. Try again."},
	} {
		f := classifyBrowser(c.cloud, c.raw)
		if f.Code != c.code || f.Msg != c.want {
			t.Errorf("%s: %s %q", c.cloud, f.Code, f.Msg)
		}
	}
}
