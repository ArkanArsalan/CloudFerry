package main

// OneDrive browser sign-in and cloud switch through the daemon API (FR-43).
// SAFETY: a shell script stands in for rclone; temp directories and an
// in-memory credential store only. No browser, no real remote, no user config.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

const qaODToken = "QA-SECRET-ACCESS-TOKEN"

// fakeQAOneDriveRclone plays the OneDrive questions for any remote name, and
// rclone's "config encryption" with a reversible base64 body. "mode" beside it
// chooses what happens while the browser is open.
func fakeQAOneDriveRclone(f fakeRun) {
	f.logCall(f.path("calls.log"))
	cfg, mode := f.arg(2), strings.TrimSpace(f.read("mode"))
	// Like rclone, keep an encrypted config encrypted while changing it.
	encryptAgain := false
	defer func() {
		if encryptAgain {
			encryptFake(cfg)
		}
	}()
	if !f.has("config encryption") && f.has("config create", "config update") && isEncrypted(cfg) {
		writeOrDie(f.path("encrypted"), "")
		decryptFake(cfg)
		encryptAgain = true
	}
	switch {
	case f.has("config encryption remove"):
		decryptFake(cfg)
	case f.has("config encryption set"):
		encryptFake(cfg)
	case f.has("config create"):
		_, after, _ := strings.Cut(f.cmd(), "config create ")
		name, _, _ := strings.Cut(after, " ")
		writeOrDie(f.path("name"), name+"\n")
		b, _ := os.ReadFile(cfg)
		replaceText(cfg, withoutSection(string(b), name)+"["+name+"]\ntype = onedrive\n")
		ask("config_is_local", "true")
	case f.has("--state S-config_is_local --result true"):
		fmt.Fprintln(os.Stderr, "NOTICE: Please go to the following link: http://127.0.0.1:53682/auth?state=QaState_1")
		switch mode {
		case "hang":
			if !isEncrypted(cfg) && exists(f.path("encrypted")) {
				encryptFake(cfg)
			}
			encryptAgain = false
			time.Sleep(30 * time.Second)
		case "busy", "denied":
			msg := "failed to start auth webserver: listen tcp 127.0.0.1:53682: bind: address already in use"
			if mode == "denied" {
				msg = `No code returned by remote server: access_denied: {"refresh_token": "` + qaODToken + `"}`
			}
			if encryptAgain {
				encryptFake(cfg)
			}
			die(2, msg)
		default:
			appendFile(cfg, `token = {"access_token":"`+qaODToken+`"}`+"\n")
			ask("config_type", `"onedrive"`)
		}
	case f.has("--state S-config_type"):
		ask("config_driveid", `"DRIVE-QA"`)
	case f.has("--state S-config_driveid"):
		appendFile(cfg, "drive_id = DRIVE-QA\n")
		ask("config_drive_ok", "true")
	case f.has("--state S-config_drive_ok"):
		fmt.Println(signInDone)
	case f.has("lsjson", "lsd"):
		fmt.Println("[]")
	}
}

// qaODRig is a daemon serving one linked home pair "t" with folder Docs on.
type qaODRig struct {
	cl                                *api.Client
	be                                *daemonBackend
	a                                 *app
	d                                 *pairDaemon
	fakeDir, conf, state, cfgPath     string
	fake                              string // the fake rclone in fakeDir
	workDir, record, filters, journal string
	logs                              *lockedBuf
}

func qaEnv(root string) config.Env {
	env, _, _ := platformEnv()
	env.Dirs = config.Dirs{Home: filepath.Join(root, "h"), Config: filepath.Join(root, "c"), State: filepath.Join(root, "s"),
		Data: filepath.Join(root, "d"), Runtime: filepath.Join(root, "r")}
	env.Providers = provider.Names()
	env.CheckSyncDir = func(string) error { return nil }
	return env
}

func qaWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

const qaODSignedIn = "[other]\ntype = local\n\n[cf-t.onedrive]\ntype = onedrive\ntoken = OLD-TOKEN\ndrive_id = DRIVE-QA\n"

// newQAODRig builds the pair on the given cloud with the given own rclone config.
func newQAODRig(t *testing.T, cloud, conf string) *qaODRig {
	t.Helper()
	root := t.TempDir()
	env := qaEnv(root)
	remote := "cf-t"
	switch cloud {
	case "onedrive":
		remote = "cf-t.onedrive"
	case "gdrive":
		remote = "cf-t.drive"
	}
	r := &qaODRig{fakeDir: t.TempDir(), cfgPath: filepath.Join(root, "config.toml"),
		conf: filepath.Join(root, "own", "rclone.conf"), logs: &lockedBuf{}}
	fake := fakeProgram(t, r.fakeDir, "rclone", fakeSpec{Kind: "oneDriveQA"})
	r.fake = fake
	qaWrite(t, r.conf, conf, 0o600)
	pr, _ := provider.Get(cloud)
	pair := config.Pair{Name: "t", Provider: cloud, Remote: remote, RemotePath: "Fedora Link", OwnRemote: true, HomeMode: true,
		Local: env.Dirs.Home, ProviderIgnore: pr.ExtraIgnores()}

	d, _ := stubDaemon(t, "t", engine.Result{Outcome: engine.OK})
	w, err := watcher.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	be := &daemonBackend{ds: []*pairDaemon{d}}
	cl, a := onboardingBackend(t, env, r.cfgPath, be)
	be.onb.log = slog.New(slog.NewTextHandler(r.logs, nil))
	a.runner = &rclonecmd.Runner{RclonePath: fake}
	a.setup.cfg = &config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: r.conf}, Pairs: []config.Pair{pair}}
	a.cfg, a.resolvedCfg, be.cfg = a.setup.cfg, a.setup.cfg, a.setup.cfg
	pp := a.paths("t")
	r.state, r.workDir, r.filters = pp.State, pp.WorkDir, pp.Filters
	for _, dir := range []string{filepath.Dir(r.state), filepath.Dir(r.filters)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	d.pair, d.workDir, d.w = pair, pp.WorkDir, w
	d.sw = &stateWriter{log: slog.Default(), path: r.state, name: "t", w: w, logged: map[string]bool{}, provider: cloud,
		st: pairState{Linked: true}}
	docs := units.Unit{Folder: "Docs", ID: units.FolderID("Docs"), On: true, Linked: true, LastOutcome: "ok"}
	if err := (units.Store{Dir: pp.WorkDir}).Save(units.State{Mode: units.ModeUnits, HomeMode: true,
		Root: units.Unit{ID: units.RootID}, Units: []units.Unit{docs}}); err != nil {
		t.Fatal(err)
	}
	r.record = filepath.Join(pp.WorkDir, "units", docs.ID, "records.lst")
	qaWrite(t, r.record, "old listing", 0o600)
	r.cl, r.be, r.a, r.d = cl, be, a, d
	return r
}

func (r *qaODRig) mode(t *testing.T, m string) {
	qaWrite(t, filepath.Join(r.fakeDir, "mode"), m, 0o600)
}

func (r *qaODRig) start(t *testing.T) api.LoginStep {
	t.Helper()
	st, err := r.cl.LoginStart("t", api.LoginStartRequest{})
	if err != nil {
		t.Fatalf("LoginStart: %v", err)
	}
	return st
}

// finish long-polls the sign-in to its end.
func (r *qaODRig) finish() (api.LoginStep, error) {
	return r.cl.LoginContinue("t", api.LoginContinueRequest{State: "browser"})
}

func (r *qaODRig) waitJob(t *testing.T) *browserJob {
	t.Helper()
	j := r.be.logins.Job("t")
	if j == nil {
		t.Fatal("no sign-in job")
	}
	select {
	case <-j.done:
	case <-time.After(15 * time.Second):
		t.Fatal("the sign-in did not end")
	}
	return j
}

func (r *qaODRig) docsOn(t *testing.T) bool {
	t.Helper()
	st, err := (units.Store{Dir: r.workDir}).Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range st.Units {
		if u.Folder == "Docs" {
			return u.On
		}
	}
	return false
}

func (r *qaODRig) noSecrets(t *testing.T) {
	t.Helper()
	calls, _ := os.ReadFile(filepath.Join(r.fakeDir, "calls.log"))
	for where, s := range map[string]string{"argv": string(calls), "daemon log": r.logs.String()} {
		if strings.Contains(s, qaODToken) || strings.Contains(s, "OLD-TOKEN") {
			t.Errorf("a token is in the %s:\n%s", where, s)
		}
	}
}

func TestQAOneDriveSignInThroughTheAPI(t *testing.T) {
	r := newQAODRig(t, "onedrive", qaODSignedIn)
	if _, err := r.cl.LoginStart("t", api.LoginStartRequest{AppleID: "a@b.c", Password: "x"}); !errors.Is(err, api.ErrBadRequest) {
		t.Errorf("Apple ID for OneDrive: %v", err)
	}
	st := r.start(t)
	if !st.Done && (!st.Waiting || st.State != "browser" || st.BrowserURL != "http://127.0.0.1:53682/auth?state=QaState_1") {
		t.Fatalf("start: %+v", st)
	}
	st, err := r.finish()
	if err != nil || !st.Done {
		t.Fatalf("continue: %+v %v", st, err)
	}
	p, err := r.cl.Pair("t")
	if err != nil || p.ProviderLabel != "OneDrive" || p.AuthFlow != "browser" || !p.CanSignIn || p.SignedOut {
		t.Fatalf("pair: %+v %v", p, err)
	}
	s, err := readState(r.state)
	if err != nil || s.Unchecked || s.AccountID != accountID("onedrive", "DRIVE-QA") {
		t.Fatalf("state: %+v %v", s, err)
	}
	if !r.docsOn(t) {
		t.Error("the same account switched the folder off")
	}
	r.noSecrets(t)
	js, _ := json.Marshal([]any{st, p})
	if strings.Contains(string(js), "TOKEN") {
		t.Errorf("a token is in an API answer: %s", js)
	}
}

// Cancel answers 200, and the config is as it was before the sign-in.
func TestQAOneDriveCancelThroughTheAPI(t *testing.T) {
	r := newQAODRig(t, "onedrive", qaODSignedIn)
	r.mode(t, "hang")
	if st := r.start(t); !st.Waiting {
		t.Fatalf("start: %+v", st)
	}
	if st := r.start(t); !st.Waiting {
		t.Fatalf("second start of the same pair: %+v", st)
	}
	if _, err := r.cl.LoginCancel("t"); err != nil {
		t.Fatal(err)
	}
	_, err := r.finish()
	var ae *api.APIError
	if !errors.As(err, &ae) || ae.Code != api.CodeCancelled || ae.HTTPStatus != http.StatusConflict {
		t.Fatalf("after cancel: %v", err)
	}
	if b, _ := os.ReadFile(r.conf); strings.TrimSpace(string(b)) != strings.TrimSpace(qaODSignedIn) {
		t.Errorf("config after cancel:\n%s", b)
	}
	if s, _ := readState(r.state); s.Unchecked {
		t.Error("a cancelled sign-in left the pair stopped")
	}
	if !r.docsOn(t) {
		t.Error("folder switched off")
	}
	r.noSecrets(t)
}

func TestQAOneDriveErrorCodes(t *testing.T) {
	for _, c := range []struct {
		mode, code string
		status     int
		timeout    time.Duration
	}{
		{mode: "denied", code: api.CodeBrowserDenied, status: http.StatusBadRequest},
		{mode: "busy", code: api.CodePortBusy, status: http.StatusConflict},
		{mode: "hang", code: api.CodeBrowserTimeout, status: http.StatusInternalServerError, timeout: 500 * time.Millisecond},
	} {
		t.Run(c.mode, func(t *testing.T) {
			r := newQAODRig(t, "onedrive", qaODSignedIn)
			r.mode(t, c.mode)
			r.be.logins.timeout = c.timeout
			st, err := r.cl.LoginStart("t", api.LoginStartRequest{})
			if err == nil && !st.Done {
				_, err = r.finish()
			}
			var ae *api.APIError
			if !errors.As(err, &ae) || ae.Code != c.code || ae.HTTPStatus != c.status {
				t.Fatalf("err = %#v, want %s/%d", err, c.code, c.status)
			}
			if strings.Contains(ae.Message, "rclone") || strings.Contains(ae.Message, "53682/auth") {
				t.Errorf("rclone text reaches the user: %s", ae.Message)
			}
			if b, _ := os.ReadFile(r.conf); strings.TrimSpace(string(b)) != strings.TrimSpace(qaODSignedIn) {
				t.Errorf("config:\n%s", b)
			}
			if s, _ := readState(r.state); s.Unchecked {
				t.Error("a failed sign-in left the pair stopped")
			}
			r.noSecrets(t)
		})
	}
}

// Stopping the daemon while the browser is open must leave the previous,
// working sign-in in place and the pair free to sync at the next start. The
// config is encrypted, as on a desktop with a keyring.
func TestQAOneDriveShutdownMidSignInKeepsThePreviousSignIn(t *testing.T) {
	for _, encrypted := range []bool{false, true} {
		name := map[bool]string{false: "plain config", true: "encrypted config"}[encrypted]
		t.Run(name, func(t *testing.T) {
			if encrypted {
				withStore(t, &testStore{vals: map[string]string{}})
			} else {
				withStore(t, &testStore{err: platform.ErrSecretsUnavailable})
			}
			r := newQAODRig(t, "onedrive", qaODSignedIn)
			crypt, err := newCrypt(r.a.runner.RclonePath, r.conf)
			if err != nil {
				t.Fatal(err)
			}
			if encrypted {
				if st, err := crypt.Ensure(context.Background()); st != rclonecmd.Encrypted {
					t.Fatalf("Ensure: %v %v", st, err)
				}
			}
			// The daemon's own lifetime context, cancelled as at shutdown.
			ctx, shutdown := context.WithCancel(context.Background())
			defer shutdown()
			r.be.onb.ctx = ctx
			r.mode(t, "hang")
			if st := r.start(t); !st.Waiting || st.BrowserURL == "" {
				t.Fatalf("start: %+v", st)
			}
			shutdown()
			r.be.logins.stop()
			r.waitJob(t)

			if encrypted {
				if enc, _ := rclonecmd.ConfigIsEncrypted(r.conf); !enc {
					t.Fatal("the config was left decrypted")
				}
				if err := crypt.Remove(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if b, _ := os.ReadFile(r.conf); !strings.Contains(string(b), "token = OLD-TOKEN") {
				t.Errorf("the previous sign-in is gone:\n%s", b)
			}
			if s, _ := readState(r.state); s.Unchecked {
				t.Errorf("the pair stays stopped after a restart although the old sign-in is back: %+v", s)
			}
		})
	}
}

// Switching the cloud changes one config line, signs out, keeps every file and
// record; the next (OneDrive) sign-in moves the records aside, never deletes them.
func TestQAOneDriveSwitchFromICloud(t *testing.T) {
	const iconf = "[cf-t]\ntype = iclouddrive\napple_id = me@example.com\npassword = PW\ntrust_token = TT\n"
	r := newQAODRig(t, "icloud", iconf)
	const cfgText = "# my comment\n[daemon]\nnotifications = true\n\n[[pair]]\nname = \"t\"\nhome_mode = true\nprovider = \"icloud\" # cloud\nremote_path = \"Fedora Link\"\n"
	qaWrite(t, r.cfgPath, cfgText, 0o600)

	if _, err := r.cl.SwitchProvider("t", "dropbox"); !errors.Is(err, api.ErrBadRequest) {
		t.Errorf("unknown cloud: %v", err)
	}
	if p, err := r.cl.SwitchProvider("t", "icloud"); err != nil || p.SignedOut {
		t.Errorf("same cloud: %+v %v", p, err)
	}
	p, err := r.cl.SwitchProvider("t", "onedrive")
	if err != nil || !p.SignedOut || p.Provider != "onedrive" || p.ProviderLabel != "OneDrive" || p.AuthFlow != "browser" ||
		p.Remote != "cf-t.onedrive:Fedora Link" {
		t.Fatalf("switch: %+v %v", p, err)
	}
	got, _ := os.ReadFile(r.cfgPath)
	oldL, newL := strings.Split(cfgText, "\n"), strings.Split(string(got), "\n")
	changed := 0
	for i := range oldL {
		if i < len(newL) && oldL[i] != newL[i] {
			changed++
		}
	}
	if len(oldL) != len(newL) || changed != 1 || !strings.Contains(string(got), `"onedrive"`) {
		t.Errorf("more than the provider line changed:\n%s", got)
	}
	if b, _ := os.ReadFile(r.filters); !strings.Contains(string(b), "- [Cc][Oo][Nn]\n") {
		t.Errorf("no OneDrive filters:\n%s", b)
	}
	if b, _ := os.ReadFile(r.conf); !strings.Contains(string(b), "apple_id = me@example.com") || strings.Contains(string(b), "PW") {
		t.Errorf("iCloud section:\n%s", b)
	}
	if !r.docsOn(t) {
		t.Error("the switch alone switched the folder off")
	}
	if err := r.cl.Sync("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("sync while signed out: %v", err)
	}

	// Sign in to OneDrive: another account.
	st := r.start(t)
	if !st.Done {
		if st, err = r.finish(); err != nil || !st.Done {
			t.Fatalf("sign-in: %+v %v", st, err)
		}
	}
	if r.docsOn(t) {
		t.Error("the folder stays on with another cloud's records")
	}
	kept := false
	_ = filepath.WalkDir(filepath.Dir(r.workDir), func(path string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if b, _ := os.ReadFile(path); string(b) == "old listing" {
				kept = true
			}
		}
		return nil
	})
	if !kept {
		t.Error("the old records were deleted")
	}
	s, err := readState(r.state)
	if err != nil || s.SignedOut || s.Unchecked || s.AccountID != accountID("onedrive", "DRIVE-QA") {
		t.Errorf("state: %+v %v", s, err)
	}
	r.noSecrets(t)
}

// v1.0 upgrade: no account_id in the state; signing in again with the same
// Apple ID keeps the folders and records and the config section name.
func TestQAOneDriveUpgradedICloudPairSignsInWithoutReset(t *testing.T) {
	r := newSignoutRig(t)
	r.login(t, "me@example.com")
	st := r.units(t)
	if len(st.Units) != 1 || !st.Units[0].On || !st.Units[0].Linked {
		t.Fatalf("units changed by the first sign-in after the upgrade: %+v", st)
	}
	if b, err := os.ReadFile(filepath.Join(r.workDir, "units", st.Units[0].ID, "records.lst")); err != nil || string(b) != "old listing" {
		t.Errorf("records moved: %q %v", b, err)
	}
	s, err := readState(r.state)
	if err != nil || !s.Linked || s.Unchecked || s.AccountID != appleIDHash("me@example.com") {
		t.Errorf("state: %+v %v", s, err)
	}
	if b, _ := os.ReadFile(r.conf); !strings.Contains(string(b), "[cf-t]\n") || strings.Contains(string(b), "cf-t.icloud") {
		t.Errorf("config sections:\n%s", b)
	}
}
