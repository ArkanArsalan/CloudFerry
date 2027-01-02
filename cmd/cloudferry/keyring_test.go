package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// testStore is an in-memory credential store; the real Secret Service is
// never used by tests.
type testStore struct {
	vals map[string]string
	err  error
}

func (s *testStore) Get(_ context.Context, n string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	if v, ok := s.vals[n]; ok {
		return v, nil
	}
	return "", platform.ErrSecretNotFound
}
func (s *testStore) Set(_ context.Context, n, v string) error {
	if s.err != nil {
		return s.err
	}
	if s.vals == nil {
		s.vals = map[string]string{}
	}
	s.vals[n] = v
	return nil
}
func (s *testStore) Delete(context.Context, string) error { return nil }

// TestMain keeps every test away from the real Secret Service and systemctl.
func TestMain(m *testing.M) {
	if runFake() {
		return
	}
	if testutil.ProgramName() == "rclone-stop" {
		rcloneToStop()
		return
	}
	newSecrets = func() platform.Secrets { return &testStore{err: platform.ErrSecretsUnavailable} }
	newService = func() (serviceOps, error) { return nil, platform.ErrUnsupported }
	os.Exit(m.Run())
}

func withStore(t *testing.T, s platform.Secrets) {
	t.Helper()
	old := newSecrets
	newSecrets = func() platform.Secrets { return s }
	t.Cleanup(func() { newSecrets = old })
}

// The hidden password command prints only the key, and fails (exit 1, text on
// stderr, nothing on stdout) when the keyring cannot give it.
func TestRcloneConfigPass(t *testing.T) {
	var out, errb bytes.Buffer
	if code := rcloneConfigPass(&testStore{vals: map[string]string{rclonecmd.KeyName: "K3Y"}}, "", &out, &errb); code != 0 || out.String() != "K3Y\n" || errb.Len() != 0 {
		t.Fatalf("code %d out %q err %q", code, out.String(), errb.String())
	}
	out.Reset()
	if code := rcloneConfigPass(&testStore{err: platform.ErrSecretsUnavailable}, "", &out, &errb); code != 1 || out.Len() != 0 || errb.Len() == 0 {
		t.Fatalf("locked: code %d out %q err %q", code, out.String(), errb.String())
	}
	if code := cmdInternal([]string{"nope"}, &out, &errb); code != 2 {
		t.Fatalf("unknown internal command: %d", code)
	}
}

// Login edits an encrypted own config (decrypt, edit, encrypt again) and a
// config with no keyring stays plain; the status line and API flag follow.
func TestLoginEditsEncryptedConfig(t *testing.T) {
	rpath, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone not installed")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "xdg"))
	script := fakeProgram(t, dir, "pass", fakeSpec{Kind: "script", Steps: [][]string{prints("KEYVALUE")}})
	cfg := filepath.Join(dir, "rclone.conf")
	if err := os.WriteFile(cfg, []byte("[other]\ntype = local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &testStore{vals: map[string]string{rclonecmd.KeyName: "KEYVALUE"}}
	crypt := &rclonecmd.ConfigCrypt{RclonePath: rpath, Config: cfg, PassCmd: rclonecmd.PasswordCommand(script), Store: store}
	if st, err := crypt.Ensure(context.Background()); st != rclonecmd.Encrypted || err != nil {
		t.Fatalf("Ensure %v %v", st, err)
	}
	o := loginOpts{Rclone: rpath, Config: cfg, Remote: "cf-p", AppleID: "me@example.com", Crypt: crypt}
	if err := o.editConfig(context.Background(), "OBSCURED"); err != nil {
		t.Fatal(err)
	}
	if enc, _ := rclonecmd.ConfigIsEncrypted(cfg); !enc {
		t.Fatal("config is not encrypted after the login edit")
	}
	dump := exec.Command(rpath, "--config", cfg, "--password-command", crypt.PassCmd, "config", "dump")
	var dumpErr bytes.Buffer
	dump.Stderr = &dumpErr
	b, err := dump.Output()
	if err != nil || !strings.Contains(string(b), "OBSCURED") || !strings.Contains(string(b), `"other"`) {
		t.Fatalf("dump %v: %s (stderr: %s)", err, b, dumpErr.String())
	}
	// Status line and API field.
	if l := encryptionLine(true, cfg); !strings.Contains(l, "encrypted (key in "+onWindows("the Secret Service", "Windows Credential Manager")+")") {
		t.Fatalf("line %q", l)
	}
	ac := apiConfig(&config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: cfg}}, "/c.toml")
	js, _ := json.Marshal(ac.Daemon)
	if ac.Daemon.RcloneConfigEncrypted == nil || !*ac.Daemon.RcloneConfigEncrypted || !strings.Contains(string(js), `"rclone_config_encrypted":true`) {
		t.Fatalf("api %s", js)
	}
	// No keyring: stays plain and says so; advanced mode says nothing.
	plain := filepath.Join(dir, "plain.conf")
	os.WriteFile(plain, []byte("[a]\ntype = local\n"), 0o600)
	nk := &rclonecmd.ConfigCrypt{RclonePath: rpath, Config: plain, PassCmd: "x", Store: &testStore{err: platform.ErrSecretsUnavailable}}
	if st, _ := nk.Ensure(context.Background()); st != rclonecmd.NoKeyring {
		t.Fatalf("state %v", st)
	}
	if l := encryptionLine(true, plain); !strings.Contains(l, "not encrypted (no "+onWindows("keyring", "Windows Credential Manager")+")") || encryptionLine(false, plain) != "" {
		t.Fatalf("line %q", l)
	}
	adv := apiConfig(&config.Config{Daemon: config.Daemon{RcloneConfig: plain}}, "/c.toml")
	if adv.Daemon.RcloneConfigEncrypted != nil {
		t.Fatal("advanced mode reports encryption")
	}
}
