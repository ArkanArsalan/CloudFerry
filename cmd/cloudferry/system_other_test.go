//go:build !windows

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// "service uninstall" leaves the start-at-login choice alone here: a removed
// unit cannot be enabled by a later daemon start.
func TestUninstallKeepsStartupChoice(t *testing.T) {
	newTestEnv(t)
	old := newService
	newService = func() (serviceOps, error) { return &fakeSvc{}, nil }
	t.Cleanup(func() { newService = old })
	var out, errb bytes.Buffer
	if code := run([]string{"service", "uninstall"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(env.Dirs.State, startupFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s: %v", startupFile, err)
	}
}

func TestLockedKeyText(t *testing.T) {
	err := (&daemonBackend{}).signInError(&pairDaemon{}, engine.AuthFailure(engine.KeyUnavailable, "x"))
	const want = "keyring locked: your keyring is locked: unlock it (log in to the desktop session or unlock the Secret Service), then try again. Nothing was changed."
	if !errors.Is(err, api.ErrKeyringLocked) || err.Error() != want {
		t.Fatalf("err %v", err)
	}
}
