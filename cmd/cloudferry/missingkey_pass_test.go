package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// The password command prints the marker only when the key is gone and the
// keyring works (probe), never for a locked or failing store.
func TestRcloneConfigPassMarker(t *testing.T) {
	const cfg = "/x/rclone.conf"
	args := []string{"rclone-config-pass", "--rclone-config", cfg}
	cases := []struct {
		label  string
		store  *testStore
		marker bool
	}{
		{"key missing, keyring works", &testStore{}, true},
		{"locked", &testStore{err: platform.ErrSecretsUnavailable}, false},
		{"other error", &testStore{err: errors.New("dbus exploded")}, false},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			withStore(t, c.store)
			var out, errb bytes.Buffer
			if code := cmdInternal(args, &out, &errb); code != 1 || out.Len() != 0 {
				t.Fatalf("code %d out %q", code, out.String())
			}
			if got := strings.Contains(errb.String(), keyMissingMarker); got != c.marker {
				t.Fatalf("marker printed=%v, want %v; stderr %q", got, c.marker, errb.String())
			}
		})
	}
}

// keyring status says so when the key is missing from a working keyring, and
// finds a key that is still under the old shared name.
func TestKeyringStatusKeyMissing(t *testing.T) {
	e := newTestEnv(t)
	rc := filepath.Join(e.root, "xc", "cloudferry", "rclone.conf") // the own config of this test environment
	if err := os.MkdirAll(filepath.Dir(rc), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rc, []byte(encryptedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf("[[pair]]\nname = \"t\"\nlocal = %q\nprovider = \"icloud\"\n", e.local)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &testStore{}
	withStore(t, store)
	status := func() string {
		var out, errb bytes.Buffer
		run([]string{"keyring", "status", "--config", e.cfg}, &out, &errb)
		return out.String()
	}
	out := status()
	if !strings.Contains(out, onWindows("key: missing although the keyring works; sign in again", "key: missing from Windows Credential Manager; sign in again")) {
		t.Fatalf("status: %q", out)
	}
	store.vals = map[string]string{rclonecmd.KeyName: "OLD"}
	if out = status(); !strings.Contains(out, "key: stored in "+onWindows("the Secret Service", "Windows Credential Manager")+" and readable") {
		t.Fatalf("status with the old key: %q", out)
	}
}

// An upgraded install (encrypted config, only the old shared key in the keyring)
// must never be set aside, even if opening the config fails for another reason.
func TestOldSharedKeyOnlyNeverSetsAside(t *testing.T) {
	r := newMKRig(t, &testStore{vals: map[string]string{rclonecmd.KeyName: "old"}})
	if err := r.o.editConfig(context.Background(), "OBSCURED"); err == nil {
		t.Fatal("editConfig succeeded")
	}
	r.untouched(t)
	if _, _, err := r.o.signOutConfig(context.Background()); err == nil {
		t.Fatal("signOutConfig succeeded")
	}
	r.untouched(t)
	if r.store.vals[rclonecmd.KeyName] != "old" {
		t.Fatal("old key was changed or deleted")
	}
}
