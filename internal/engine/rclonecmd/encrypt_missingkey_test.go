package rclonecmd

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// Issue #4, spec docs/specs/4-missing-keyring-key.md, tests 1, 7 (Ensure part)
// and 8. API assumed from the spec: CheckKey(ctx, store, name) KeyStatus with
// KeyOK, KeyMissing, KeyLocked, KeyError; KeyNameFor(cfgPath) string.
// SAFETY: in-memory stores and temp dirs only.

// keyStore fakes the keyring. Any name other than keyName is the probe secret.
type keyStore struct {
	keyName   string
	vals      map[string]string
	keyErr    error // returned for lookups of keyName
	foundAt   int   // keyName lookup number (1-based) from which it is found; 0 = never
	keyGets   int
	probeSet  error // Set of the probe fails with this
	dropProbe bool  // Set of the probe "works" but nothing is stored
}

func (k *keyStore) Get(_ context.Context, n string) (string, error) {
	if n == k.keyName {
		k.keyGets++
		if k.keyErr != nil {
			return "", k.keyErr
		}
		if k.foundAt > 0 && k.keyGets >= k.foundAt {
			return "K", nil
		}
		return "", platform.ErrSecretNotFound
	}
	if v, ok := k.vals[n]; ok {
		return v, nil
	}
	return "", platform.ErrSecretNotFound
}

func (k *keyStore) Set(_ context.Context, n, v string) error {
	if k.probeSet != nil {
		return k.probeSet
	}
	if k.dropProbe {
		return nil
	}
	if k.vals == nil {
		k.vals = map[string]string{}
	}
	k.vals[n] = v
	return nil
}

func (k *keyStore) Delete(context.Context, string) error { return nil }

func TestCheckKeyMissingOnlyWhenProbeWorks(t *testing.T) {
	const name = "rclone-config-key-test"
	cases := []struct {
		label string
		st    *keyStore
		want  KeyStatus
	}{
		{"missing, probe works", &keyStore{keyName: name}, KeyMissing},
		{"present", &keyStore{keyName: name, foundAt: 1}, KeyOK},
		{"lookup unavailable", &keyStore{keyName: name, keyErr: platform.ErrSecretsUnavailable}, KeyLocked},
		{"probe set fails", &keyStore{keyName: name, probeSet: errors.New("boom")}, KeyError},
		{"probe set says unavailable", &keyStore{keyName: name, probeSet: platform.ErrSecretsUnavailable}, KeyLocked},
		{"probe written but not readable", &keyStore{keyName: name, dropProbe: true}, KeyError},
		{"other lookup error", &keyStore{keyName: name, keyErr: errors.New("weird")}, KeyError},
		{"second lookup finds the key", &keyStore{keyName: name, foundAt: 2}, KeyOK},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			got := CheckKey(context.Background(), c.st, name)
			if c.label == "probe written but not readable" || c.label == "probe set fails" {
				// Locked or Error are both fine; never Missing, never OK.
				if got != KeyLocked && got != KeyError {
					t.Fatalf("got %v, want KeyLocked or KeyError", got)
				}
				return
			}
			if c.label == "second lookup finds the key" {
				if got == KeyMissing {
					t.Fatalf("got KeyMissing although the second lookup found the key")
				}
				return
			}
			if got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

// Ensure on a plain config only reads or creates the per-config entry; it
// never reuses the old shared entry (spec D, test 7).
func TestEnsurePlainConfigNeverUsesOldSharedKey(t *testing.T) {
	e := newFake(t, scenario{})
	cfg, _ := plainConfig(t)
	st := &memStore{vals: map[string]string{KeyName: "OLD-SHARED"}}
	c := ConfigCrypt{RclonePath: e.runner.RclonePath, Config: cfg, PassCmd: "x", Store: st}
	_, _ = c.Ensure(context.Background()) // the fake does not encrypt: the state does not matter here
	got := st.vals[KeyNameFor(cfg)]
	if got == "" || got == "OLD-SHARED" {
		t.Fatalf("per-config key %q: want a new key, not the old shared one", got)
	}
	if st.vals[KeyName] != "OLD-SHARED" {
		t.Fatalf("old shared entry changed: %q", st.vals[KeyName])
	}
}

func TestKeyNameForIsPerConfigAndStable(t *testing.T) {
	a, b := KeyNameFor("/h/a/rclone.conf"), KeyNameFor("/h/b/rclone.conf")
	if a == b || a == KeyName || !strings.HasPrefix(a, KeyName+"-") || len(a) != len(KeyName)+1+16 {
		t.Fatalf("names %q %q", a, b)
	}
	if KeyNameFor("/h/a/../a/rclone.conf") != a {
		t.Fatal("path is not cleaned before hashing")
	}
}

// scripts/uninstall.sh hashes the path in the shell; it must give the same
// name as Go (spec D and test 8).
func TestUninstallShellHashMatchesKeyNameFor(t *testing.T) {
	testutil.NeedsShell(t) // uninstall.sh is the Linux uninstaller
	if _, err := exec.LookPath("sha256sum"); err != nil {
		t.Skip("sha256sum not installed")
	}
	const path = "/home/someone/.config/cloudferry/rclone.conf"
	out, err := exec.Command("sh", "-c", `printf %s "$1" | sha256sum | cut -c1-16`, "sh", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := KeyName + "-" + strings.TrimSpace(string(out)); KeyNameFor(path) != want {
		t.Fatalf("KeyNameFor = %q, shell gives %q", KeyNameFor(path), want)
	}
	script, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "uninstall.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "sha256sum") {
		t.Fatal("uninstall.sh does not hash the config path with sha256sum")
	}
}
