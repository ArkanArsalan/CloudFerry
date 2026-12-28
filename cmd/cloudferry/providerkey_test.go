package main

// The user's own Google key (FR-46, D-074): PUT /v1/pairs/{name}/provider-key.
// SAFETY: a shell script stands in for rclone; temp directories and an
// in-memory credential store only. No browser, no real remote, no user config.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

const (
	testKeyID     = "1234-own.apps.googleusercontent.com"
	testKeySecret = "GOCSPX-Own_Secret-9"
)

// newKeyRig is a Google Drive rig without a key, with what prepareDaemon gives a real pair: the path
// of the own rclone config.
func newKeyRig(t *testing.T, root string) *qaODRig {
	t.Helper()
	withStore(t, &testStore{err: platform.ErrSecretsUnavailable})
	r := newDriveRigWith(t, root, "")
	r.d.sw.rcloneConf = r.conf
	return r
}

func (r *qaODRig) section(t *testing.T) string {
	t.Helper()
	s, err := readSection(r.conf, "cf-t.drive")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(s, "\n")
}

func (r *qaODRig) setKey(t *testing.T, id, secret string) api.Pair {
	t.Helper()
	p, err := r.cl.SetProviderKey("t", id, secret)
	if err != nil {
		t.Fatalf("SetProviderKey: %v", err)
	}
	return p
}

// noKey checks that neither value left the rclone config.
func (r *qaODRig) noKey(t *testing.T, p api.Pair) {
	t.Helper()
	answer, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	calls, _ := os.ReadFile(filepath.Join(r.fakeDir, "calls.log"))
	state, _ := os.ReadFile(r.state)
	for where, s := range map[string]string{"argv": string(calls), "daemon log": r.logs.String(),
		"answer": string(answer), "state file": string(state)} {
		if strings.Contains(s, testKeyID) || strings.Contains(s, testKeySecret) {
			t.Errorf("the own key is in the %s:\n%s", where, s)
		}
	}
}

func (r *qaODRig) status(t *testing.T) api.Pair {
	t.Helper()
	p, ok := r.be.Pair("t")
	if !ok {
		t.Fatal("no pair")
	}
	return p
}

// A pair that never signed in gets the section with the key only.
func TestOwnKeyWithoutASection(t *testing.T) {
	r := newKeyRig(t, "")
	qaWrite(t, r.conf, otherSection, 0o600)
	p := r.setKey(t, "  "+testKeyID+" ", " "+testKeySecret)
	if !p.OwnKey || !p.SignedOut {
		t.Fatalf("pair %+v", p)
	}
	want := "type = drive\nclient_id = " + testKeyID + "\nclient_secret = " + testKeySecret
	if got := r.section(t); got != want {
		t.Errorf("section:\n%s", got)
	}
	if !strings.Contains(readFile(t, r.conf), otherSection) {
		t.Errorf("config:\n%s", readFile(t, r.conf))
	}
	if s, err := readState(r.state); err != nil || !s.OwnKey || !s.SignedOut {
		t.Errorf("state %+v %v", s, err)
	}
	if !strings.Contains(r.logs.String(), "set an own Google key") {
		t.Errorf("log:\n%s", r.logs.String())
	}
	r.noKey(t, p)

	p = r.setKey(t, "", "")
	if p.OwnKey || !p.SignedOut || r.section(t) != "type = drive" {
		t.Fatalf("removed: %+v\n%s", p, r.section(t))
	}
	if !strings.Contains(r.logs.String(), "removed the own Google key") {
		t.Errorf("log:\n%s", r.logs.String())
	}
}

// Saving a key signs out; signing in, signing out, another account and a cloud
// switch keep it; only removing clears it.
func TestOwnKeyStaysUntilItIsRemoved(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	p := r.setKey(t, testKeyID, testKeySecret)
	got := r.section(t)
	if !p.OwnKey || !p.SignedOut || strings.Contains(got, "token") || !strings.Contains(got, "root_folder_id = ROOT-A") {
		t.Fatalf("set: %+v\n%s", p, got)
	}
	if s, _ := readState(r.state); s.SignedOutID != accountID("gdrive", "ROOT-A") {
		t.Errorf("signed out id %q", s.SignedOutID)
	}

	want := func(when string) {
		t.Helper()
		got := r.section(t)
		if !strings.Contains(got, "client_id = "+testKeyID) || !strings.Contains(got, "client_secret = "+testKeySecret) {
			t.Fatalf("%s lost the key:\n%s", when, got)
		}
		if p := r.status(t); !p.OwnKey {
			t.Fatalf("%s: own_key false", when)
		}
	}
	qaWrite(t, filepath.Join(r.fakeDir, "root"), "ROOT-B", 0o600) // another account
	r.signInDrive(t)
	want("a sign-in with another account")

	// The same values change nothing: still signed in.
	p = r.setKey(t, testKeyID, testKeySecret)
	if p.SignedOut || !p.OwnKey || !strings.Contains(r.section(t), "token") {
		t.Fatalf("same values: %+v\n%s", p, r.section(t))
	}

	waitCond(t, "no queued check", func() bool { return !r.d.hasWork() })
	if _, err := r.cl.SignOut("t"); err != nil {
		t.Fatal(err)
	}
	want("a sign-out")
	if strings.Contains(r.section(t), "token") {
		t.Errorf("sign-out kept the token:\n%s", r.section(t))
	}

	qaWrite(t, r.cfgPath, "[[pair]]\nname = \"t\"\nhome_mode = true\nprovider = \"gdrive\"\nremote_path = \"Fedora Link\"\n", 0o600)
	if err := os.MkdirAll(r.a.env.Dirs.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, cloud := range []string{"onedrive", "gdrive"} {
		p, err := r.be.SwitchProvider(testCtx(t), "t", cloud)
		if err != nil || p.OwnKey != (cloud == "gdrive") {
			t.Fatalf("switch to %s: %+v %v", cloud, p, err)
		}
	}
	want("a switch away and back")
}

// Removing when none is set succeeds and signs nothing out.
func TestOwnKeyRemoveWhenNoneIsSet(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	before := readFile(t, r.conf)
	p := r.setKey(t, "", "")
	if p.OwnKey || p.SignedOut || p.Paused || readFile(t, r.conf) != before {
		t.Fatalf("pair %+v\n%s", p, readFile(t, r.conf))
	}
}

func TestOwnKeyBadRequests(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	before := readFile(t, r.conf)
	long := strings.Repeat("a", 513)
	for name, c := range map[string][2]string{
		"only the ID":           {testKeyID, ""},
		"only the secret":       {"", testKeySecret},
		"blank secret":          {testKeyID, "   "},
		"line break":            {testKeyID, testKeySecret + "\ntoken = x"},
		"trailing line break":   {testKeyID + "\n", testKeySecret},
		"leading tab":           {"\t" + testKeyID, testKeySecret},
		"trailing next line":    {testKeyID, testKeySecret + "\u0085"},
		"trailing separator":    {testKeyID, testKeySecret + "\u2028"},
		"carriage return":       {testKeyID, "a\rb"},
		"control character":     {testKeyID, "a\x00b"},
		"too long":              {testKeyID, long},
		"starts a quoted value": {testKeyID, "`" + testKeySecret},
		"starts a long quote":   {`"""` + testKeyID, testKeySecret},
	} {
		_, err := r.cl.SetProviderKey("t", c[0], c[1])
		if !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(err.Error(), testKeyID) || strings.Contains(err.Error(), testKeySecret) || strings.Contains(err.Error(), long) {
			t.Errorf("%s repeats a value: %v", name, err)
		}
	}
	if readFile(t, r.conf) != before || r.status(t).SignedOut {
		t.Fatalf("something changed:\n%s", readFile(t, r.conf))
	}
	if _, err := r.cl.SetProviderKey("t", testKeyID, strings.Repeat("é", 512)); err != nil {
		t.Errorf("512 characters: %v", err)
	}
	if _, err := r.cl.SetProviderKey("nope", testKeyID, testKeySecret); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("unknown pair: %v", err)
	}

	od := newQAODRig(t, "onedrive", qaODSignedIn)
	if _, err := od.cl.SetProviderKey("t", testKeyID, testKeySecret); !errors.Is(err, api.ErrBadRequest) {
		t.Errorf("onedrive: %v", err)
	}
	if readFile(t, od.conf) != qaODSignedIn || od.status(t).SignedOut || od.status(t).OwnKey {
		t.Errorf("the onedrive pair changed")
	}
}

func TestOwnKeyConflicts(t *testing.T) {
	for name, spoil := range map[string]func(r *qaODRig){
		"a check is queued":      func(r *qaODRig) { r.d.checks.jobs = []*checkJob{{key: "Docs", state: checkQueued}} },
		"a check is running":     func(r *qaODRig) { r.d.checks.jobs = []*checkJob{{key: "Docs", state: checkRunning}} },
		"the folder is changing": func(r *qaODRig) { r.d.changingCloud.Store(true) },
		"a rename is unfinished": func(r *qaODRig) { r.d.sw.st.CloudMove = &cloudMove{Old: "a", New: "b"} },
		"own rclone remote":      func(r *qaODRig) { r.d.pair.OwnRemote = false },
	} {
		t.Run(name, func(t *testing.T) {
			r := newKeyRig(t, "ROOT-A")
			before := readFile(t, r.conf)
			spoil(r)
			_, err := r.cl.SetProviderKey("t", testKeyID, testKeySecret)
			if !errors.Is(err, api.ErrConflict) {
				t.Fatalf("err = %v", err)
			}
			if readFile(t, r.conf) != before || r.status(t).SignedOut {
				t.Fatalf("something changed:\n%s", readFile(t, r.conf))
			}
		})
	}
}

// A write that fails after the sign-out leaves the old key and never claims one.
func TestOwnKeyWriteFails(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	r.setKey(t, testKeyID, testKeySecret)
	before := readFile(t, r.conf)
	dir := filepath.Dir(r.conf)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	_, err := r.cl.SetProviderKey("t", "other-id", "other-secret")
	if readFile(t, r.conf) != before {
		t.Skip("the config directory could be written although it is read-only (root?)")
	}
	if err == nil || strings.Contains(err.Error(), "other-") || strings.Contains(r.logs.String(), "other-") {
		t.Fatalf("err = %v", err)
	}
	if p := r.status(t); p.OwnKey || !p.SignedOut {
		t.Errorf("pair %+v", p)
	}
}

// A config that was set aside (D-064) took the key with it, also when another
// pair's sign-in did that.
func TestOwnKeyGoneWithASetAsideConfig(t *testing.T) {
	withStore(t, &testStore{err: platform.ErrSecretsUnavailable})
	_, dir := driveFixture(t, "", "")
	env := qaEnv(t.TempDir())
	cfgPath := filepath.Join(env.Dirs.Config, "config.toml")
	qaWrite(t, cfgPath, "", 0o600)
	if err := os.MkdirAll(env.Dirs.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	conf := filepath.Join(env.Dirs.Config, "rclone.conf")
	be := &daemonBackend{}
	cl, a := onboardingBackend(t, env, cfgPath, be)
	a.runner = &rclonecmd.Runner{RclonePath: filepath.Join(dir, "rclone")}
	a.setup.cfg.Daemon.OwnConfig, a.setup.cfg.Daemon.RcloneConfig = true, conf
	if _, err := cl.AddPair(api.AddPairRequest{Name: "h", RemotePath: "CF", HomeMode: true, Provider: "gdrive"}); err != nil {
		t.Fatal(err)
	}
	p, err := cl.SetProviderKey("h", testKeyID, testKeySecret)
	if err != nil || !p.OwnKey {
		t.Fatalf("set: %+v %v", p, err)
	}
	if _, err := setAsideUnreadable(conf); err != nil {
		t.Fatal(err)
	}
	if p, _ := be.Pair("h"); p.OwnKey {
		t.Fatal("own_key after the config was set aside")
	}
	// A key saved afterwards counts again.
	if p, err = cl.SetProviderKey("h", testKeyID, testKeySecret); err != nil || !p.OwnKey {
		t.Fatalf("set again: %+v %v", p, err)
	}
}

func TestOwnKeyWithAnEncryptedConfig(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	withStore(t, &testStore{vals: map[string]string{}})
	crypt, err := newCrypt(r.a.runner.RclonePath, r.conf)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := crypt.Ensure(context.Background()); st != rclonecmd.Encrypted {
		t.Fatalf("Ensure: %v %v", st, err)
	}
	encrypted := func() {
		t.Helper()
		if enc, _ := rclonecmd.ConfigIsEncrypted(r.conf); !enc {
			t.Fatal("the config was left decrypted")
		}
	}
	p := r.setKey(t, testKeyID, testKeySecret)
	encrypted()
	r.noKey(t, p)
	r.signInDrive(t) // the whole sign-in with the own key
	encrypted()
	p = r.status(t)
	if !p.OwnKey || p.SignedOut {
		t.Fatalf("pair %+v", p)
	}
	r.noKey(t, p)
	calls := readFile(t, filepath.Join(r.fakeDir, "calls.log"))
	if !strings.Contains(calls, "config update cf-t.drive skip_gdocs=true use_trash=true skip_shortcuts=true --non-interactive") || strings.Contains(calls, "config_shared_client_id") {
		t.Errorf("calls:\n%s", calls)
	}
	if err := crypt.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := r.section(t)
	for _, want := range []string{"client_id = " + testKeyID, "client_secret = " + testKeySecret,
		"root_folder_id = 0AFakeRootId", "SECRET-TOKEN"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in:\n%s", want, got)
		}
	}
}

// Only a Google Drive sign-out keeps the client secret; the others remove what
// they removed before.
func TestSignOutKeepsOnlyTheGoogleKey(t *testing.T) {
	for _, c := range []struct{ typ, want, account string }{
		{"drive", "[r]\ntype = drive\nclient_id = I\nclient_secret = S\nroot_folder_id = R\n", "R"},
		{"onedrive", "[r]\ntype = onedrive\nclient_id = I\nroot_folder_id = R\n", ""},
	} {
		path := filepath.Join(t.TempDir(), "rclone.conf")
		qaWrite(t, path, "[r]\ntype = "+c.typ+"\nclient_id = I\nclient_secret = S\ntoken = T\nroot_folder_id = R\n", 0o600)
		account, err := removeSession(path, "r")
		if err != nil || account != c.account || readFile(t, path) != c.want {
			t.Errorf("%s: %q %v\n%s", c.typ, account, err, readFile(t, path))
		}
	}
}

// The client secret is taken out of rclone's text like a token.
func TestScrubClientSecret(t *testing.T) {
	got := scrubTokens(`client_secret = S3CRET {"client_secret":"S3CRET"} ?client_secret=S3CRET&x=1`)
	if strings.Contains(got, "S3CRET") {
		t.Fatal(got)
	}
}

// Spaces of any kind around a pasted value are not part of it, so the same
// paste again is "the same key".
func TestOwnKeyTrimsAnySpace(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	id, secret := " \u00a0"+testKeyID+"\u00a0", "\u3000"+testKeySecret+" "
	r.setKey(t, id, secret)
	want := "client_id = " + testKeyID + "\nclient_secret = " + testKeySecret
	if got := r.section(t); !strings.HasSuffix(got, want) {
		t.Fatalf("section:\n%q", got)
	}
	r.signInDrive(t)
	if p := r.setKey(t, id, secret); p.SignedOut || !p.OwnKey {
		t.Fatalf("the same paste signed out: %+v", p)
	}
}

const lostConfig = "# Encrypted rclone configuration File\n\nRCLONE_ENCRYPT_V0:\nLOST\n"

// Saving or removing a key that has to put an unreadable config aside (D-064)
// leaves the pair signed out and says why.
func TestOwnKeyWithAMissingConfigKey(t *testing.T) {
	for _, c := range []struct {
		name, id, secret string
		signedOut        bool
	}{
		{name: "set", id: testKeyID, secret: testKeySecret},
		{name: "set, signed out already", id: testKeyID, secret: testKeySecret, signedOut: true},
		{name: "remove"},
		{name: "remove, signed out already", signedOut: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newKeyRig(t, "ROOT-A")
			withStore(t, &testStore{vals: map[string]string{}})
			qaWrite(t, r.conf, lostConfig, 0o600)
			r.d.sw.st.SignedOut, r.d.sw.st.Paused = c.signedOut, c.signedOut
			p := r.setKey(t, c.id, c.secret)
			if !p.SignedOut || p.Reason != signedOutSetAsideNote || p.OwnKey != (c.id != "") {
				t.Fatalf("pair %+v", p)
			}
			aside, _ := filepath.Glob(r.conf + unreadableInfix + "*")
			if len(aside) != 1 || readFile(t, aside[0]) != lostConfig {
				t.Fatalf("set aside: %v", aside)
			}
			if c.id == "" {
				if _, err := os.Stat(r.conf); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("a config was made for a removal: %v", err)
				}
				return
			}
			if enc, _ := rclonecmd.ConfigIsEncrypted(r.conf); !enc {
				t.Fatal("the new config is not encrypted")
			}
			crypt, err := newCrypt(r.a.runner.RclonePath, r.conf)
			if err != nil {
				t.Fatal(err)
			}
			if err := crypt.Remove(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := r.section(t); got != "type = drive\nclient_id = "+c.id+"\nclient_secret = "+c.secret {
				t.Errorf("section:\n%s", got)
			}
		})
	}
}

func TestOwnKeyWithALockedKeyring(t *testing.T) {
	for name, c := range map[string][2]string{"set": {testKeyID, testKeySecret}, "remove": {"", ""}} {
		t.Run(name, func(t *testing.T) {
			r := newKeyRig(t, "ROOT-A") // its credential store is unavailable
			qaWrite(t, r.conf, lostConfig, 0o600)
			_, err := r.cl.SetProviderKey("t", c[0], c[1])
			if !errors.Is(err, api.ErrKeyringLocked) {
				t.Fatalf("err = %v", err)
			}
			aside, _ := filepath.Glob(r.conf + unreadableInfix + "*")
			if readFile(t, r.conf) != lostConfig || len(aside) != 0 || r.status(t).SignedOut {
				t.Fatalf("something changed: %v", aside)
			}
		})
	}
}

// The config is shared with the running sync, which may be saving a token: it
// is only opened while the pair is idle.
func TestOwnKeyWaitsForARunningSync(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	withStore(t, &testStore{vals: map[string]string{}})
	crypt, err := newCrypt(r.a.runner.RclonePath, r.conf)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := crypt.Ensure(context.Background()); st != rclonecmd.Encrypted {
		t.Fatalf("Ensure: %v %v", st, err)
	}
	log := filepath.Join(r.fakeDir, "calls.log")
	before := readFile(t, log)
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 2)
	go func() {
		done <- r.d.s.RunIdle(context.Background(), func() error { close(held); <-release; return nil })
	}()
	<-held
	go func() {
		_, err := r.cl.SetProviderKey("t", testKeyID, testKeySecret)
		done <- err
	}()
	select {
	case err := <-done:
		t.Errorf("did not wait: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if got := readFile(t, log); got != before {
		t.Errorf("the config was touched during the sync:\n%s", strings.TrimPrefix(got, before))
	}
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// A key that is saved while the state cannot record it: the error says where
// things stand.
func TestOwnKeySavedButNotRecorded(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	if err := os.Mkdir(r.conf+configGenSuffix, 0o700); err != nil { // cannot be read
		t.Fatal(err)
	}
	_, err := r.cl.SetProviderKey("t", testKeyID, testKeySecret)
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"signed out", "key was saved", "signing in again uses it"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no %q in: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), testKeySecret) || strings.Contains(err.Error(), testKeyID) {
		t.Errorf("the error repeats a value: %v", err)
	}
	if !strings.Contains(r.section(t), "client_secret = "+testKeySecret) || !r.status(t).SignedOut {
		t.Errorf("section:\n%s", r.section(t))
	}
}
