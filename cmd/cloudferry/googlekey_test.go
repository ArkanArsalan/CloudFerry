package main

// The user's own Google key is required (D-077): no sign-in without it, the
// "cloudferry login" prompt and a key Google refuses.
// SAFETY: shell scripts stand in for rclone; temp directories and an in-memory
// credential store only. No browser, no real remote, no user config.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

const keyRequiredMsg = "Google Drive needs your own Google key. Add it first, then sign in."

func (r *qaODRig) calls() string {
	b, _ := os.ReadFile(filepath.Join(r.fakeDir, "calls.log"))
	return string(b)
}

func wantAPIError(t *testing.T, err error, status int, code, msg string) {
	t.Helper()
	var ae *api.APIError
	if !errors.As(err, &ae) || ae.HTTPStatus != status || ae.Code != code || ae.Message != msg {
		t.Fatalf("err = %#v, want %d %s %q", err, status, code, msg)
	}
}

func TestGoogleSignInIsRefusedWithoutAKey(t *testing.T) {
	for name, conf := range map[string]string{
		"no section":   "",
		"no key":       "[cf-x.drive]\ntype = drive\ntoken = OLD\n",
		"only the ID":  "[cf-x.drive]\ntype = drive\nclient_id = OWNID\ntoken = OLD\n",
		"empty secret": "[cf-x.drive]\ntype = drive\nclient_id = OWNID\nclient_secret = \n",
	} {
		t.Run(name, func(t *testing.T) {
			req, dir := driveFixture(t, "", conf)
			_, err := signInDrive(t, req)
			wantCode(t, err, codeGoogleKeyRequired)
			if err.Error() != keyRequiredMsg || readFile(t, req.Opts.Config) != conf {
				t.Errorf("%v\n%s", err, readFile(t, req.Opts.Config))
			}
			if _, err := os.Stat(filepath.Join(dir, "calls.log")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("rclone ran:\n%s", readFile(t, filepath.Join(dir, "calls.log")))
			}
		})
	}
}

// The daemon refuses before it holds, signs out or changes the pair.
func TestDaemonRefusesAGoogleSignInWithoutAKey(t *testing.T) {
	for name, key := range map[string]string{"no key": "", "only the secret": "client_secret = OWNSECRET\n"} {
		t.Run(name, func(t *testing.T) {
			r := newDriveRigWith(t, "ROOT-A", key)
			r.d.sw.st.OwnKey = true // the config decides, not the state
			before := readFile(t, r.conf)
			_, err := r.cl.LoginStart("t", api.LoginStartRequest{})
			wantAPIError(t, err, 400, api.CodeGoogleKeyRequired, keyRequiredMsg)
			r.unchanged(t, before)
			if calls := r.calls(); calls != "" {
				t.Errorf("rclone ran:\n%s", calls)
			}
		})
	}
}

// unchanged: the config, the pair and its folders are as before, and no
// browser sign-in started rclone.
func (r *qaODRig) unchanged(t *testing.T, conf string) {
	t.Helper()
	if got := readFile(t, r.conf); got != conf {
		t.Errorf("config:\n%s", got)
	}
	if s := r.d.sw.st; s.Unchecked || s.SignedOut || s.Paused || r.d.s.Status().State == syncer.StatePaused {
		t.Errorf("state %+v", s)
	}
	if !r.docsOn(t) {
		t.Error("the folder was switched off")
	}
	if calls := r.calls(); strings.Contains(calls, "config create") || strings.Contains(calls, "config update") || strings.Contains(calls, "lsf") {
		t.Errorf("calls:\n%s", calls)
	}
}

func TestGoogleSignInWithoutAKeyAndAnEncryptedConfig(t *testing.T) {
	withStore(t, &testStore{vals: map[string]string{}})
	r := newDriveRigWith(t, "ROOT-A", "")
	crypt, err := newCrypt(r.a.runner.RclonePath, r.conf)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := crypt.Ensure(context.Background()); st != rclonecmd.Encrypted {
		t.Fatalf("Ensure: %v %v", st, err)
	}
	_, err = r.cl.LoginStart("t", api.LoginStartRequest{})
	wantAPIError(t, err, 400, api.CodeGoogleKeyRequired, keyRequiredMsg)
	if enc, _ := rclonecmd.ConfigIsEncrypted(r.conf); !enc {
		t.Fatal("the config was left decrypted")
	}
	r.unchanged(t, readFile(t, r.conf))
}

// With the config's key gone the Google key is gone too; the check alone does
// not put the config aside (D-064).
func TestGoogleSignInWithALostOrLockedConfigKey(t *testing.T) {
	for name, c := range map[string]struct {
		store *testStore
		code  string
	}{
		"the key is gone":       {&testStore{vals: map[string]string{}}, api.CodeGoogleKeyRequired},
		"the keyring is locked": {&testStore{err: platform.ErrSecretsUnavailable}, api.CodeKeyringLocked},
	} {
		t.Run(name, func(t *testing.T) {
			r := newDriveRig(t, "ROOT-A")
			withStore(t, c.store)
			qaWrite(t, r.conf, lostConfig, 0o600)
			_, err := r.cl.LoginStart("t", api.LoginStartRequest{})
			var ae *api.APIError
			if !errors.As(err, &ae) || ae.Code != c.code {
				t.Fatalf("err = %v", err)
			}
			if aside, _ := filepath.Glob(r.conf + unreadableInfix + "*"); len(aside) != 0 {
				t.Errorf("set aside: %v", aside)
			}
			r.unchanged(t, lostConfig)
		})
	}
}

// A key for a pair that syncs one folder as a whole: it ends signed out and
// held, keeps its records and resumes with the next sign-in.
func TestOwnKeyForAPairThatIsNotTheHomePair(t *testing.T) {
	for name, linked := range map[string]bool{"linked": true, "not linked": false} {
		t.Run(name, func(t *testing.T) {
			r := newKeyRig(t, "ROOT-A")
			r.d.pair.HomeMode = false
			r.a.setup.cfg.Pairs[0].HomeMode = false
			if err := os.RemoveAll(r.workDir); err != nil {
				t.Fatal(err)
			}
			records := filepath.Join(r.workDir, "path1.lst")
			if linked {
				qaWrite(t, records, "listing", 0o600)
			}
			r.d.sw.st = pairState{Linked: linked}

			p := r.setKey(t, testKeyID, testKeySecret)
			if !p.OwnKey || !p.SignedOut || !p.Paused || strings.Contains(r.section(t), "token") {
				t.Fatalf("pair %+v\n%s", p, r.section(t))
			}
			if !r.d.isSignedOut() || r.d.s.Status().State != syncer.StatePaused {
				t.Errorf("not held: %+v", r.d.s.Status())
			}
			r.noKey(t, p)

			qaWrite(t, filepath.Join(r.fakeDir, "root"), "ROOT-A", 0o600) // the same account
			r.signInDrive(t)
			p = r.status(t)
			if p.SignedOut || p.Paused {
				t.Fatalf("after the sign-in: %+v", p)
			}
			s, err := readState(r.state)
			if err != nil || s.Unchecked || s.Linked != linked || s.AccountID != accountID("gdrive", "ROOT-A") {
				t.Fatalf("state %+v %v", s, err)
			}
			if linked && readFile(t, records) != "listing" {
				t.Error("the records changed")
			}
		})
	}
}

func TestGoogleRefusesTheKey(t *testing.T) {
	const msg = "Google did not accept your Google key. Check the client ID and secret, then try again. Nothing was changed."
	for _, raw := range []string{"oauth2: \"invalid_client\"", "unauthorized_client", "Error 401: deleted_client",
		"The OAuth client was not found."} {
		if f := classifyStep("gdrive", raw); f.Code != codeGoogleKeyRefused || f.Msg != msg {
			t.Errorf("%s: %s %q", raw, f.Code, f.Msg)
		}
		if f := classifyStep("onedrive", raw); f.Code != codeOther {
			t.Errorf("onedrive, %s: %s", raw, f.Code)
		}
	}
	for mode, code := range map[string]string{"errstate": codeGoogleKeyRefused, "lsfile": codeOther} {
		req, _ := driveFixture(t, mode, driveOld) // lsfile: only a file name in the -vv listing says it
		_, err := signInDrive(t, req)
		wantCode(t, err, code)
	}

	r := newDriveRig(t, "ROOT-A")
	r.mode(t, "badkey")
	before := readFile(t, r.conf)
	st, err := r.cl.LoginStart("t", api.LoginStartRequest{})
	if err == nil && !st.Done {
		_, err = r.finish()
	}
	wantAPIError(t, err, 400, api.CodeGoogleKeyRefused, msg)
	if got := readFile(t, r.conf); strings.TrimSpace(got) != strings.TrimSpace(before) || r.d.sw.st.Unchecked {
		t.Errorf("state %+v, config:\n%s", r.d.sw.st, got)
	}
	log := r.logs.String()
	if !strings.Contains(log, "invalid_client") || strings.Contains(log, "OWNID") || strings.Contains(log, "OWNSECRET") {
		t.Errorf("log:\n%s", log)
	}
}

// fakeKeyInput answers the two key prompts. secret "-" means: it must not be asked.
func fakeKeyInput(t *testing.T, id, secret string) (asked *int) {
	t.Helper()
	oldIn, oldSecret := stdin, askSecret
	t.Cleanup(func() { stdin, askSecret = oldIn, oldSecret })
	stdin = strings.NewReader(id)
	asked = new(int)
	askSecret = func(prompt string) (string, error) {
		*asked++
		if secret == "-" || prompt != "Client secret: " {
			return "", errors.New("unexpected secret prompt " + prompt)
		}
		return secret, nil
	}
	return asked
}

func wantKeyHelp(t *testing.T, out string) {
	t.Helper()
	for _, want := range []string{"https://rclone.org/drive/#making-your-own-client-id", `"Desktop app"`, "publish",
		`"Testing"`, "after a week", "Client ID: "} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

type cliKey struct {
	dir, cfg, conf, state string
}

// newCLIKey is a linked pair "x" without a running daemon, with this section
// lines after "type" in the config.
func newCLIKey(t *testing.T, cloud, mode, lines string) cliKey {
	t.Helper()
	withStore(t, &testStore{err: platform.ErrSecretsUnavailable})
	_, dir := driveFixture(t, mode, "")
	if cloud != "gdrive" {
		_, dir = browserFixture(t, mode, "")
	}
	e := newTestEnv(t)
	body := "[daemon]\nrclone_path = \"" + filepath.Join(dir, "rclone") + "\"\n\n[[pair]]\nname = \"x\"\nlocal = \"" +
		e.local + "\"\nprovider = \"" + cloud + "\"\n"
	writeFile(t, e.cfg, body)
	s, c := loadSetup("t", e.cfg, io.Discard)
	if c != 0 {
		t.Fatalf("setup: %d", c)
	}
	k := cliKey{dir: dir, cfg: e.cfg, conf: s.cfg.Daemon.RcloneConfig, state: s.paths("x").State}
	if !strings.HasPrefix(k.conf, e.root) {
		t.Fatalf("the config is outside the test directory: %s", k.conf)
	}
	if lines != "" {
		qaWrite(t, k.conf, "[cf-x.drive]\ntype = drive\n"+lines, 0o600)
	}
	qaWrite(t, k.state, "{}", 0o600)
	if err := writeState(k.state, pairState{Linked: true, AccountID: accountID("gdrive", "0AFakeRootId")}); err != nil {
		t.Fatal(err)
	}
	return k
}

func (k cliKey) login(t *testing.T, flags ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cmdLogin(append(append([]string{"--config", k.cfg}, flags...), "x"), &out, &errb)
	return code, out.String() + errb.String()
}

func (k cliKey) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(k.dir, name))
	return string(b)
}

// noKeyShown checks that neither value was printed, passed to rclone or stored
// outside the rclone config.
func (k cliKey) noKeyShown(t *testing.T, out string) {
	t.Helper()
	state, _ := os.ReadFile(k.state)
	for where, s := range map[string]string{"output": out, "argv": k.read("calls.log"), "state file": string(state)} {
		if strings.Contains(s, testKeyID) || strings.Contains(s, testKeySecret) {
			t.Errorf("the own key is in the %s:\n%s", where, s)
		}
	}
}

func TestCLILoginAsksForTheGoogleKey(t *testing.T) {
	k := newCLIKey(t, "gdrive", "", "")
	asked := fakeKeyInput(t, "  "+testKeyID+" \n", testKeySecret)
	code, out := k.login(t)
	if code != 0 || *asked != 1 {
		t.Fatalf("exit %d, asked %d:\n%s", code, *asked, out)
	}
	wantKeyHelp(t, out)
	k.noKeyShown(t, out)
	conf := readFile(t, k.conf)
	for _, want := range []string{"client_id = " + testKeyID + "\n", "client_secret = " + testKeySecret + "\n", "SECRET-TOKEN"} {
		if !strings.Contains(conf, want) {
			t.Errorf("no %q in:\n%s", want, conf)
		}
	}
	if s, err := readState(k.state); err != nil || !s.OwnKey || s.Unchecked || !s.Linked {
		t.Errorf("state %+v %v", s, err)
	}
}

func TestCLILoginKeepsTheGoogleKey(t *testing.T) {
	k := newCLIKey(t, "gdrive", "", driveKey+"token = OLD\n")
	asked := fakeKeyInput(t, "", "-")
	code, out := k.login(t)
	if code != 0 || *asked != 0 || strings.Contains(out, "Client ID") {
		t.Fatalf("exit %d, asked %d:\n%s", code, *asked, out)
	}
}

func TestCLILoginNewKey(t *testing.T) {
	k := newCLIKey(t, "gdrive", "", driveKey+"token = OLD\nroot_folder_id = 0AFakeRootId\n")
	fakeKeyInput(t, testKeyID+"\n", testKeySecret)
	code, out := k.login(t, "--new-key")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	wantKeyHelp(t, out)
	k.noKeyShown(t, out)
	// The sign-in of the old key was gone before rclone started.
	if at := k.read("at-update"); strings.Contains(at, "OLD") || strings.Contains(at, "OWNID") || !strings.Contains(at, "client_id = "+testKeyID) {
		t.Errorf("config at the start:\n%s", at)
	}
	if s, err := readState(k.state); err != nil || !s.OwnKey || s.Unchecked || !s.Linked {
		t.Errorf("state %+v %v", s, err)
	}
}

// A sign-in that fails after the key changed says that the old sign-in is gone,
// and a refused key says how to replace it. The linked pair stays held only if
// the config does not name the account any more.
func TestCLILoginNewKeyRefused(t *testing.T) {
	for name, c := range map[string]struct {
		root string
		held bool
	}{
		"the config names the account": {"root_folder_id = 0AFakeRootId\n", false},
		"the config names no account":  {"", true},
	} {
		t.Run(name, func(t *testing.T) {
			k := newCLIKey(t, "gdrive", "badkey", driveKey+"token = OLD\n"+c.root)
			fakeKeyInput(t, testKeyID+"\n", testKeySecret)
			code, out := k.login(t, "--new-key")
			if code == 0 || strings.Contains(out, "Nothing was changed") {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			wantOldSignInGone(t, out, "cloudferry login --new-key x")
			if !strings.Contains(out, "Google did not accept your Google key") {
				t.Errorf("output:\n%s", out)
			}
			if conf := readFile(t, k.conf); !strings.Contains(conf, "client_id = "+testKeyID) || strings.Contains(conf, "OLD") {
				t.Errorf("config:\n%s", conf)
			}
			if s, err := readState(k.state); err != nil || s.Unchecked != c.held || s.SignedOut || !s.Linked {
				t.Errorf("state %+v %v", s, err)
			}
		})
	}
}

func wantOldSignInGone(t *testing.T, msg, command string) {
	t.Helper()
	for _, want := range []string{"any previous sign-in was removed", "Syncing is stopped", `Run "` + command + `"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("no %q in:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "Nothing was changed") {
		t.Errorf("message: %s", msg)
	}
}

// cancelAtPage presses Ctrl+C once the sign-in page is shown.
type cancelAtPage struct{ cancel context.CancelFunc }

func (w cancelAtPage) Write(p []byte) (int, error) {
	if strings.Contains(string(p), testAuthURL) {
		w.cancel()
	}
	return len(p), nil
}

// local is the sign-in of the pair without a daemon.
func (k cliKey) local(t *testing.T) *localLogin {
	t.Helper()
	s, c := loadSetup("t", k.cfg, io.Discard)
	if c != 0 {
		t.Fatalf("setup: %d", c)
	}
	p, err := s.pair("x")
	if err != nil {
		t.Fatal(err)
	}
	pr, _ := provider.Get("gdrive")
	l, err := newLocalLogin(s, p, pr)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestCLILoginNewKeyThenCancelled(t *testing.T) {
	for name, c := range map[string]struct {
		id, secret string
		changed    bool
	}{"another key": {testKeyID, testKeySecret, true}, "the same key again": {"OWNID", "OWNSECRET", false}} {
		check := func(t *testing.T, err error, pair string) {
			t.Helper()
			if err == nil || !strings.HasPrefix(err.Error(), "The sign-in was cancelled.") {
				t.Fatalf("err = %v", err)
			}
			if c.changed {
				wantOldSignInGone(t, err.Error(), "cloudferry login "+pair)
				if strings.Contains(err.Error(), "--new-key") {
					t.Errorf("message: %v", err)
				}
			} else if err.Error() != "The sign-in was cancelled. Nothing was changed." {
				t.Errorf("message: %v", err)
			}
		}
		t.Run("local, "+name, func(t *testing.T) {
			k := newCLIKey(t, "gdrive", "hang", driveKey+"token = OLD\n")
			fakeKeyInput(t, c.id+"\n", c.secret)
			ctx, cancel := context.WithCancel(testCtx(t))
			defer cancel()
			check(t, k.local(t).signIn(ctx, true, cancelAtPage{cancel}), "x")
		})
		t.Run("daemon, "+name, func(t *testing.T) {
			r := newDriveRig(t, "ROOT-A")
			r.d.sw.rcloneConf = r.conf
			r.mode(t, "hang")
			fakeKeyInput(t, c.id+"\n", c.secret)
			ctx, cancel := context.WithCancel(testCtx(t))
			defer cancel()
			check(t, daemonSignIn(ctx, r.cl, "t", true, cancelAtPage{cancel}), "t")
		})
	}
}

// The same key again saves nothing, so a refusal changed nothing.
func TestCLILoginSameKeyRefused(t *testing.T) {
	const want = "Google did not accept your Google key. Check the client ID and secret, then try again. Nothing was changed."
	check := func(t *testing.T, msg, pair string) {
		t.Helper()
		if !strings.Contains(msg, want+` To replace the key, run "cloudferry login --new-key `+pair+`".`) ||
			strings.Contains(msg, "saved") || strings.Contains(msg, "removed") {
			t.Errorf("message: %s", msg)
		}
	}
	t.Run("local", func(t *testing.T) {
		k := newCLIKey(t, "gdrive", "badkey", driveKey+"token = OLD\n")
		fakeKeyInput(t, "OWNID\n", "OWNSECRET")
		code, out := k.login(t, "--new-key")
		if code != 1 || !strings.Contains(readFile(t, k.conf), "token = OLD") {
			t.Fatalf("exit %d:\n%s", code, out)
		}
		check(t, out, "x")
	})
	t.Run("local, stored key", func(t *testing.T) {
		k := newCLIKey(t, "gdrive", "badkey", driveKey+"token = OLD\n")
		fakeKeyInput(t, "", "-")
		_, out := k.login(t)
		check(t, out, "x")
	})
	t.Run("daemon, stored key", func(t *testing.T) {
		r := newDriveRig(t, "ROOT-A")
		r.mode(t, "badkey")
		fakeKeyInput(t, "", "-")
		err := daemonSignIn(testCtx(t), r.cl, "t", false, io.Discard)
		if err == nil {
			t.Fatal("no error")
		}
		check(t, err.Error(), "t")
	})
	t.Run("daemon", func(t *testing.T) {
		r := newDriveRig(t, "ROOT-A")
		r.d.sw.rcloneConf = r.conf
		r.mode(t, "badkey")
		fakeKeyInput(t, "OWNID\n", "OWNSECRET")
		err := daemonSignIn(testCtx(t), r.cl, "t", true, io.Discard)
		if err == nil || r.status(t).SignedOut {
			t.Fatalf("err = %v", err)
		}
		check(t, err.Error(), "t")
	})
}

// A failure between the removal of the old sign-in and the end of the save.
func TestCLILoginNewKeyNotFullySaved(t *testing.T) {
	k := newCLIKey(t, "gdrive", "", driveKey+"token = OLD\n")
	if err := os.Mkdir(k.conf+configGenSuffix, 0o700); err != nil { // cannot be read
		t.Fatal(err)
	}
	fakeKeyInput(t, testKeyID+"\n", testKeySecret)
	code, out := k.login(t, "--new-key")
	if code != 1 || k.read("calls.log") != "" || strings.Contains(readFile(t, k.conf), "OLD") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, want := range []string{"any previous sign-in was removed", "syncing is stopped", `run "cloudferry login x"`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	k.noKeyShown(t, out)
}

// The account of the removed sign-in is kept, as the daemon keeps it, without
// marking the pair signed out.
func TestCLILoginNewKeyKeepsTheAccount(t *testing.T) {
	k := newCLIKey(t, "gdrive", "badkey", driveKey+"token = OLD\nroot_folder_id = ROOT-A\n")
	if err := writeState(k.state, pairState{Linked: true}); err != nil {
		t.Fatal(err)
	}
	fakeKeyInput(t, testKeyID+"\n", testKeySecret)
	if code, out := k.login(t, "--new-key"); code != 1 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if s, err := readState(k.state); err != nil || s.SignedOutID != accountID("gdrive", "ROOT-A") || s.SignedOut {
		t.Errorf("state %+v %v", s, err)
	}
}

// With a daemon the CLI says when saving the key put the config aside.
func TestCLILoginKeyThroughTheDaemonSetsTheConfigAside(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	withStore(t, &testStore{vals: map[string]string{}})
	qaWrite(t, r.conf, lostConfig, 0o600)
	fakeKeyInput(t, testKeyID+"\n", testKeySecret)
	var out bytes.Buffer
	if err := daemonSignIn(testCtx(t), r.cl, "t", false, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), signedOutSetAsideNote) {
		t.Errorf("output:\n%s", out.String())
	}
}

// Ctrl+C while the daemon saves the key: no browser sign-in is started.
func TestCLILoginCancelledWhileTheKeyIsSaved(t *testing.T) {
	r := newKeyRig(t, "ROOT-A")
	held, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 2)
	go func() {
		done <- r.d.s.RunIdle(context.Background(), func() error { close(held); <-release; return nil })
	}()
	<-held
	fakeKeyInput(t, testKeyID+"\n", testKeySecret)
	ctx, cancel := context.WithCancel(testCtx(t))
	defer cancel()
	go func() { done <- daemonSignIn(ctx, r.cl, "t", true, io.Discard) }()
	waitCond(t, "the key being saved", r.d.changingCloud.Load)
	cancel()
	close(release)
	var err error
	for range 2 {
		if e := <-done; e != nil {
			err = e
		}
	}
	if err == nil || !strings.HasPrefix(err.Error(), "The sign-in was cancelled.") {
		t.Fatalf("err = %v", err)
	}
	wantOldSignInGone(t, err.Error(), "cloudferry login t")
	time.Sleep(300 * time.Millisecond) // a start that was sent anyway would arrive
	if r.be.logins.Job("t") != nil || strings.Contains(r.calls(), "config update") {
		t.Errorf("a sign-in was started:\n%s", r.calls())
	}
}

// A missing key is refused before a finished check of the pair is cancelled.
func TestGoogleSignInWithoutAKeyKeepsAFinishedCheck(t *testing.T) {
	r := newDriveRigWith(t, "ROOT-A", "")
	r.d.checks.jobs = []*checkJob{{key: "Docs", state: checkDone, existed: true, cancel: func() {}}}
	_, err := r.cl.LoginStart("t", api.LoginStartRequest{})
	wantAPIError(t, err, 400, api.CodeGoogleKeyRequired, keyRequiredMsg)
	if !r.d.checks.has("Docs") {
		t.Error("the check was cancelled")
	}
}

// An empty, unreadable or unusable input changes nothing.
func TestCLILoginKeyNotGiven(t *testing.T) {
	for name, c := range map[string]struct{ id, secret string }{
		"end of input": {"", "-"},
		"empty ID":     {"\n", "-"},
		"empty secret": {testKeyID + "\n", ""},
		"no terminal":  {testKeyID + "\n", "-"},
		"a quote":      {testKeyID + "\n", "`x"},
		"control":      {testKeyID + "\x00\n", testKeySecret},
	} {
		for _, flag := range []string{"", "--new-key"} {
			t.Run(name+flag, func(t *testing.T) {
				lines := "token = OLD\n" // no key yet: asked without the flag
				var flags []string
				if flag != "" {
					lines, flags = driveKey+lines, []string{flag}
				}
				k := newCLIKey(t, "gdrive", "", lines)
				conf, state := readFile(t, k.conf), readFile(t, k.state)
				fakeKeyInput(t, c.id, c.secret)
				code, out := k.login(t, flags...)
				if code != 1 || readFile(t, k.conf) != conf || readFile(t, k.state) != state || k.read("calls.log") != "" {
					t.Fatalf("exit %d, calls %q:\n%s\n%s", code, k.read("calls.log"), out, readFile(t, k.conf))
				}
				k.noKeyShown(t, out)
			})
		}
	}
}

func TestCLILoginNewKeyIsOnlyForGoogleDrive(t *testing.T) {
	k := newCLIKey(t, "onedrive", "", "")
	fakeKeyInput(t, "", "-")
	code, out := k.login(t, "--new-key")
	if code != 2 || !strings.Contains(out, "Usage: cloudferry login") || k.read("calls.log") != "" {
		t.Fatalf("exit %d, calls %q:\n%s", code, k.read("calls.log"), out)
	}
}

// The saved sign-in cannot be opened any more: the user is asked for the key
// again and told why.
func TestCLILoginKeyWithALostConfigKey(t *testing.T) {
	k := newCLIKey(t, "gdrive", "", "")
	withStore(t, &testStore{vals: map[string]string{}})
	qaWrite(t, k.conf, lostConfig, 0o600)
	fakeKeyInput(t, testKeyID+"\n", testKeySecret)
	code, out := k.login(t)
	if code != 0 || !strings.Contains(out, signedOutSetAsideNote) {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if aside, _ := filepath.Glob(k.conf + unreadableInfix + "*"); len(aside) != 1 || readFile(t, aside[0]) != lostConfig {
		t.Errorf("set aside: %v", aside)
	}
}

// With a running daemon the CLI saves the key through it, then signs in.
func TestCLILoginKeyThroughTheDaemon(t *testing.T) {
	t.Run("asks when the daemon needs one", func(t *testing.T) {
		r := newKeyRig(t, "")
		asked := fakeKeyInput(t, testKeyID+"\n", testKeySecret)
		var out bytes.Buffer
		if err := daemonSignIn(testCtx(t), r.cl, "t", false, &out); err != nil || *asked != 1 {
			t.Fatalf("asked %d: %v\n%s", *asked, err, out.String())
		}
		wantKeyHelp(t, out.String())
		r.noKey(t, r.status(t))
		if p := r.status(t); !p.OwnKey || p.SignedOut {
			t.Errorf("pair %+v", p)
		}
	})
	t.Run("does not ask with a key", func(t *testing.T) {
		r := newDriveRig(t, "ROOT-A")
		asked := fakeKeyInput(t, "", "-")
		if err := daemonSignIn(testCtx(t), r.cl, "t", false, io.Discard); err != nil || *asked != 0 {
			t.Fatalf("asked %d: %v", *asked, err)
		}
	})
	t.Run("a new key", func(t *testing.T) {
		r := newDriveRig(t, "ROOT-A")
		r.d.sw.rcloneConf = r.conf
		fakeKeyInput(t, testKeyID+"\n", testKeySecret)
		if err := daemonSignIn(testCtx(t), r.cl, "t", true, io.Discard); err != nil {
			t.Fatal(err)
		}
		if got := r.section(t); !strings.Contains(got, "client_id = "+testKeyID) || strings.Contains(got, "OWNID") {
			t.Errorf("section:\n%s", got)
		}
	})
	t.Run("nothing given", func(t *testing.T) {
		r := newDriveRigWith(t, "ROOT-A", "")
		before := readFile(t, r.conf)
		fakeKeyInput(t, "\n", "-")
		err := daemonSignIn(testCtx(t), r.cl, "t", false, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "Nothing was changed") {
			t.Fatalf("err = %v", err)
		}
		r.unchanged(t, before)
	})
	t.Run("a refused key", func(t *testing.T) {
		r := newKeyRig(t, "ROOT-A")
		r.mode(t, "badkey")
		fakeKeyInput(t, testKeyID+"\n", testKeySecret)
		err := daemonSignIn(testCtx(t), r.cl, "t", false, io.Discard)
		if err == nil || strings.Contains(err.Error(), "Nothing was changed") || !strings.Contains(err.Error(), "did not accept your Google key") ||
			!strings.Contains(err.Error(), "cloudferry login --new-key t") {
			t.Fatalf("err = %v", err)
		}
		r.noKey(t, r.status(t))
	})
}
