package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Issue #4, spec docs/specs/4-missing-keyring-key.md, tests 4, 5, 6, 7 and 9.
//
// Names I picked where the spec leaves them open (the developer must use them):
//   - signOutConfig now returns (appleID, note string, err error); note is
//     signedOutSetAsideNote when the config was set aside, "" otherwise.
//   - const signedOutSetAsideNote = the plain message of spec C4.
//   - purgeUnreadableConfigs(dir string, now time.Time, log *slog.Logger):
//     removes rclone.conf.unreadable-<ts> files in dir older than 30 days.
//   - rcloneConfigPass is tested through cmdInternal with the args
//     {"rclone-config-pass", "--rclone-config", path}.
//
// SAFETY: fake store, fake rclone program, temp dirs only. Never the real keyring.

// fakeEncryptedRclone fails "config encryption remove" like rclone does when its
// password command fails, and "encrypts" on "config encryption set". With
// P["obscure"] it answers that command too.
func fakeEncryptedRclone(f fakeRun) {
	cfg := ""
	for i, a := range f.args {
		if i > 0 && f.args[i-1] == "--config" {
			cfg = a
		}
	}
	switch {
	case f.P["obscure"] != "" && f.has("obscure"):
		fmt.Println("OBSCURED")
	case f.has("encryption remove"):
		die(1, "Failed to load config file: password command failed: exit status 1")
	case f.has("encryption set"):
		writeOrDie(cfg, encryptedHead+"ZZZ\n")
	}
}

const encryptedBody = "# Encrypted rclone configuration File\n\nRCLONE_ENCRYPT_V0:\nOLD-SECRET-BYTES\n"

type mkRig struct {
	o     loginOpts
	cfg   string
	store *testStore
}

func newMKRig(t *testing.T, store *testStore) *mkRig {
	t.Helper()
	dir := t.TempDir()
	fake := fakeProgram(t, dir, "rclone", fakeSpec{Kind: "answerEncrypted"})
	cfgDir := filepath.Join(dir, "conf")
	if err := os.Mkdir(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(cfgDir, "rclone.conf")
	if err := os.WriteFile(cfg, []byte(encryptedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	crypt := &rclonecmd.ConfigCrypt{RclonePath: fake, Config: cfg, PassCmd: "x", Store: store}
	return &mkRig{o: loginOpts{Rclone: fake, Config: cfg, Remote: "cf-p", AppleID: "me@example.com", Crypt: crypt}, cfg: cfg, store: store}
}

func (r *mkRig) setAside(t *testing.T) []string {
	t.Helper()
	m, _ := filepath.Glob(r.cfg + ".unreadable-*")
	return m
}

func (r *mkRig) untouched(t *testing.T) {
	t.Helper()
	if b, err := os.ReadFile(r.cfg); err != nil || string(b) != encryptedBody {
		t.Fatalf("config changed: %v %q", err, b)
	}
	if m := r.setAside(t); len(m) != 0 {
		t.Fatalf("something was set aside: %v", m)
	}
}

// Test 4: key really missing -> set aside (bytes unchanged), new config, new per-config key.
func TestEditConfigKeyMissingSetsAsideAndStartsFresh(t *testing.T) {
	r := newMKRig(t, &testStore{})
	if err := r.o.editConfig(context.Background(), "OBSCURED"); err != nil {
		t.Fatal(err)
	}
	m := r.setAside(t)
	if len(m) != 1 {
		t.Fatalf("set-aside files: %v", m)
	}
	if b, _ := os.ReadFile(m[0]); string(b) != encryptedBody {
		t.Fatalf("set-aside bytes changed: %q", b)
	}
	ts := strings.TrimPrefix(m[0], r.cfg+".unreadable-")
	if _, err := time.Parse("20060102T150405Z", ts); err != nil {
		t.Fatalf("timestamp %q: %v", ts, err)
	}
	if enc, err := rclonecmd.ConfigIsEncrypted(r.cfg); err != nil || !enc {
		t.Fatalf("new config encrypted=%v err=%v", enc, err)
	}
	if v := r.store.vals[rclonecmd.KeyNameFor(r.cfg)]; v == "" {
		t.Fatalf("no per-config key stored; store %v", r.store.vals)
	}
	if _, old := r.store.vals[rclonecmd.KeyName]; old {
		t.Fatal("the old shared key name was used")
	}
}

// Test 5: locked keyring or another error -> error, file untouched, nothing renamed.
func TestEditAndSignOutLockedOrErrorLeaveConfigUntouched(t *testing.T) {
	for name, serr := range map[string]error{
		"locked": platform.ErrSecretsUnavailable,
		"other":  errors.New("dbus exploded"),
	} {
		t.Run(name, func(t *testing.T) {
			r := newMKRig(t, &testStore{err: serr})
			if err := r.o.editConfig(context.Background(), "OBSCURED"); err == nil {
				t.Fatal("editConfig succeeded")
			}
			r.untouched(t)
			if _, _, err := r.o.signOutConfig(context.Background()); err == nil {
				t.Fatal("signOutConfig succeeded")
			}
			r.untouched(t)
		})
	}
}

// Test 6: sign-out with the key missing succeeds with the plain message and sets the file aside.
func TestSignOutKeyMissingSetsAside(t *testing.T) {
	r := newMKRig(t, &testStore{})
	_, note, err := r.o.signOutConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := "Your saved sign-in could not be opened, so it was put aside. You are signed out."; note != want || signedOutSetAsideNote != want {
		t.Fatalf("note %q", note)
	}
	m := r.setAside(t)
	if len(m) != 1 {
		t.Fatalf("set-aside files: %v", m)
	}
	if b, _ := os.ReadFile(m[0]); string(b) != encryptedBody {
		t.Fatalf("set-aside bytes changed: %q", b)
	}
}

// Test 6, second part: if the rename target exists, error and both files stay as they were.
func TestSignOutKeyMissingRenameTargetExists(t *testing.T) {
	r := newMKRig(t, &testStore{})
	const other = "somebody else's file\n"
	var targets []string
	now := time.Now().UTC()
	for d := -2; d <= 6; d++ { // every second the set-aside name could be stamped with
		p := r.cfg + ".unreadable-" + now.Add(time.Duration(d)*time.Second).Format("20060102T150405Z")
		if err := os.WriteFile(p, []byte(other), 0o600); err != nil {
			t.Fatal(err)
		}
		targets = append(targets, p)
	}
	if _, _, err := r.o.signOutConfig(context.Background()); err == nil {
		t.Fatal("signOutConfig succeeded although the target exists")
	}
	if b, err := os.ReadFile(r.cfg); err != nil || string(b) != encryptedBody {
		t.Fatalf("config changed: %v %q", err, b)
	}
	for _, p := range targets {
		if b, _ := os.ReadFile(p); string(b) != other {
			t.Fatalf("%s changed: %q", p, b)
		}
	}
	if m := r.setAside(t); len(m) != len(targets) {
		t.Fatalf("extra set-aside files: %v", m)
	}
}

// setAsideUnreadable itself: renames, keeps bytes, and refuses to overwrite.
func TestSetAsideUnreadableRenamesAndNeverOverwrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "rclone.conf")
	if err := os.WriteFile(p, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	to, err := setAsideUnreadable(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatal("original still there")
	}
	if b, _ := os.ReadFile(to); string(b) != "abc" || filepath.Dir(to) != filepath.Dir(p) || !strings.Contains(to, ".unreadable-") {
		t.Fatalf("set-aside %s %q", to, b)
	}
}

// Test 7: an encrypted config whose key is only under the old shared name is
// still readable, and daemon start copies the key to the per-config name
// without deleting the old one.
func TestMigrationOldSharedKeyFallbackAndCopy(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "rclone.conf")
	if err := os.WriteFile(cfg, []byte(encryptedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &testStore{vals: map[string]string{rclonecmd.KeyName: "OLDKEY"}}
	withStore(t, store)

	// Password command, new style (with --rclone-config) and old style (no flag).
	for _, args := range [][]string{
		{"rclone-config-pass", "--rclone-config", cfg},
		{"rclone-config-pass"},
	} {
		var out, errb bytes.Buffer
		if code := cmdInternal(args, &out, &errb); code != 0 || out.String() != "OLDKEY\n" {
			t.Fatalf("%v: code %d out %q err %q", args, code, out.String(), errb.String())
		}
	}
	// The per-config name wins when both exist.
	store.vals[rclonecmd.KeyNameFor(cfg)] = "NEWKEY"
	var out, errb bytes.Buffer
	if code := cmdInternal([]string{"rclone-config-pass", "--rclone-config", cfg}, &out, &errb); code != 0 || out.String() != "NEWKEY\n" {
		t.Fatalf("per-config first: code %d out %q", code, out.String())
	}
	delete(store.vals, rclonecmd.KeyNameFor(cfg))

	a := &app{
		setup:  &setup{cfg: &config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: cfg}}},
		runner: &rclonecmd.Runner{RclonePath: "/nonexistent/rclone", RcloneConfig: cfg, PasswordCommand: "x"},
	}
	a.ensureEncrypted(context.Background(), func(string, ...any) {})
	if store.vals[rclonecmd.KeyNameFor(cfg)] != "OLDKEY" {
		t.Fatalf("key not copied to the per-config name: %v", store.vals)
	}
	if store.vals[rclonecmd.KeyName] != "OLDKEY" {
		t.Fatal("the old shared entry was removed or changed")
	}
}

// Test 9: retention of set-aside files, judged by the timestamp in the name.
func TestPurgeUnreadableConfigsRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ts := func(d time.Duration) string { return now.Add(-d).Format("20060102T150405Z") }
	day := 24 * time.Hour
	write := func(name string, mtime time.Time) {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	// Old by name but fresh by mtime: must go. Fresh by name but old by mtime: must stay.
	write("rclone.conf.unreadable-"+ts(31*day), now)
	keep := []string{
		"rclone.conf.unreadable-" + ts(29*day),
		"rclone.conf.unreadable-" + ts(-2*day), // future
		"rclone.conf.unreadable-notatime",
		"rclone.conf.unreadable-" + ts(60*day) + ".bak", // not the exact pattern
		"rclone.conf",
		"other.unreadable-" + ts(60*day),
	}
	for _, n := range keep {
		write(n, now.Add(-90*day))
	}
	oldDir := "rclone.conf.unreadable-" + ts(45*day) // a directory is not a regular file
	if err := os.Mkdir(filepath.Join(dir, oldDir), 0o700); err != nil {
		t.Fatal(err)
	}
	keep = append(keep, oldDir)

	var logs bytes.Buffer
	purgeUnreadableConfigs(dir, now, slog.New(slog.NewTextHandler(io.MultiWriter(&logs), nil)))

	if _, err := os.Stat(filepath.Join(dir, "rclone.conf.unreadable-"+ts(31*day))); !os.IsNotExist(err) {
		t.Fatal("the 31-day-old set-aside file was not removed")
	}
	for _, n := range keep {
		if _, err := os.Stat(filepath.Join(dir, n)); err != nil {
			t.Fatalf("%s was removed: %v", n, err)
		}
	}
	if !strings.Contains(logs.String(), ts(31*day)) {
		t.Fatalf("removal not logged: %q", logs.String())
	}
}
