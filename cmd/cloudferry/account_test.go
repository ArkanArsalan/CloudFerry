package main

// The account check and the cloud switch (FR-43, FR-44).
// SAFETY: temp directories, fake rclone scripts and a stub engine only.

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

func (r *signoutRig) docs(t *testing.T) units.Unit { return r.units(t).Units[0] }

// An expired (not signed-out) pair that signs in with another Apple ID is held
// from the start and its folders are switched off before it may sync.
func TestOtherAccountWithoutSignOut(t *testing.T) {
	r := newSignoutRig(t)
	st, err := r.cl.LoginStart("t", api.LoginStartRequest{AppleID: "other@example.com", Password: "pw"})
	if err != nil || st.Done {
		t.Fatalf("start: %+v %v", st, err)
	}
	if s, _ := readState(r.state); !s.Unchecked || s.AccountID != appleIDHash("me@example.com") {
		t.Fatalf("not held: %+v", s)
	}
	if err := r.cl.Sync("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("Sync during the sign-in: %v", err)
	}
	if st, err = r.cl.LoginContinue("t", api.LoginContinueRequest{State: st.State, Answer: "123456"}); err != nil || !st.Done {
		t.Fatalf("continue: %+v %v", st, err)
	}
	s, _ := readState(r.state)
	if s.Unchecked || s.AccountID != appleIDHash("other@example.com") {
		t.Errorf("state: %+v", s)
	}
	if u := r.docs(t); u.On || u.Linked {
		t.Errorf("the folder is still on: %+v", u)
	}
}

func TestSameAccountWithoutSignOutKeepsFolders(t *testing.T) {
	r := newSignoutRig(t)
	r.login(t, "me@example.com")
	s, _ := readState(r.state)
	if u := r.docs(t); !u.On || !u.Linked || s.Unchecked || s.AccountID != appleIDHash("me@example.com") {
		t.Errorf("folder %+v state %+v", u, s)
	}
}

// wholeRig is a linked pair that syncs as a whole, with one listing.
func wholeRig(t *testing.T) *signoutRig {
	r := newSignoutRig(t)
	if err := os.RemoveAll(r.workDir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(r.workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.workDir, "a.lst"), []byte("listing"), 0o600); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWholePairRefusesAnotherAccount(t *testing.T) {
	r := wholeRig(t)
	_, err := r.cl.LoginStart("t", api.LoginStartRequest{AppleID: "other@example.com", Password: "pw"})
	if !errors.Is(err, api.ErrBadRequest) {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.ReadFile(r.conf); string(got) != signedInConf {
		t.Errorf("config changed:\n%s", got)
	}
}

func TestWholePairUnknownAccountIsLinkedAgain(t *testing.T) {
	r := wholeRig(t)
	if err := os.WriteFile(r.conf, []byte("[other]\ntype = local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.login(t, "other@example.com")
	s, _ := readState(r.state)
	if s.Linked || s.Unchecked {
		t.Errorf("state: %+v", s)
	}
	if m, _ := filepath.Glob(filepath.Join(r.workDir, "whole-old-*", "a.lst")); len(m) != 1 {
		t.Errorf("the listing was not kept aside: %v", m)
	}
}

type switchRig struct {
	b       *daemonBackend
	d       *pairDaemon
	a       *app
	rclone  string
	cfgText string
}

// newSwitchRig is a signed-in home pair "x" with the folder Docs on.
func newSwitchRig(t *testing.T, cloud, conf string) *switchRig {
	t.Helper()
	_, fakeDir := browserFixture(t, "", conf)
	root := t.TempDir()
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	env.Dirs = config.Dirs{Home: root + "/h", Config: root + "/c", State: root + "/s", Data: root + "/d", Runtime: root + "/r"}
	env.CheckSyncDir = func(string) error { return nil }
	if err := os.MkdirAll(env.Dirs.Home, 0o700); err != nil {
		t.Fatal(err)
	}
	r := &switchRig{rclone: filepath.Join(fakeDir, "rclone"),
		cfgText: "# mine\n[[pair]]\nname = \"x\"\nhome_mode = true\nprovider = \"" + cloud + "\"\nremote_path = \"CF\"\n"}
	cfgPath := filepath.Join(root, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(r.cfgText), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse([]byte(r.cfgText), env)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Daemon.RcloneConfig = filepath.Join(fakeDir, "rclone.conf")
	r.a = &app{setup: &setup{env: env, cfgPath: cfgPath, cfg: cfg}, resolvedCfg: cfg, runner: &rclonecmd.Runner{RclonePath: r.rclone}}
	w, err := watcher.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.d, _ = stubDaemon(t, "x", engine.Result{Outcome: engine.OK})
	pp := r.a.paths("x")
	r.d.pair, r.d.w, r.d.workDir = cfg.Pairs[0], w, pp.WorkDir
	r.d.sw = &stateWriter{log: slog.Default(), path: pp.State, name: "x", w: w, logged: map[string]bool{}, st: pairState{Linked: true}}
	if err := pp.prepare(r.d.pair, false); err != nil {
		t.Fatal(err)
	}
	docs := units.Unit{Folder: "Docs", ID: units.FolderID("Docs"), On: true, Linked: true}
	if err := (units.Store{Dir: pp.WorkDir}).Save(units.State{Mode: units.ModeUnits, HomeMode: true, Root: units.Unit{ID: units.RootID}, Units: []units.Unit{docs}}); err != nil {
		t.Fatal(err)
	}
	r.b = &daemonBackend{ds: []*pairDaemon{r.d}, onb: &onboarder{a: r.a, log: slog.Default(), ctx: testCtx(t)}}
	return r
}

func TestSwitchProvider(t *testing.T) {
	r := newSwitchRig(t, "icloud", "[cf-x]\ntype = iclouddrive\napple_id = me@example.com\ntrust_token = T\n")
	ctx := testCtx(t)
	if _, err := r.b.SwitchProvider(ctx, "x", "dropbox"); !errors.Is(err, api.ErrBadRequest) {
		t.Fatalf("unknown: %v", err)
	}
	if p, err := r.b.SwitchProvider(ctx, "x", "icloud"); err != nil || p.SignedOut {
		t.Fatalf("same: %+v %v", p, err)
	}
	p, err := r.b.SwitchProvider(ctx, "x", "onedrive")
	if err != nil || !p.SignedOut || p.Provider != "onedrive" || p.ProviderLabel != "OneDrive" || p.AuthFlow != "browser" ||
		p.Remote != "cf-x.onedrive:CF" || p.Reason != signedOutText("onedrive") {
		t.Fatalf("switch: %+v %v", p, err)
	}
	want := strings.Replace(r.cfgText, `"icloud"`, `"onedrive"`, 1)
	if got := readFile(t, r.a.cfgPath); got != want {
		t.Errorf("config:\n%s", got)
	}
	if conf := readFile(t, r.a.setup.cfg.Daemon.RcloneConfig); strings.Contains(conf, "trust_token") {
		t.Errorf("still signed in:\n%s", conf)
	}
	pp := r.a.paths("x")
	if !strings.Contains(readFile(t, pp.Filters), "[Cc][Oo][Nn]") {
		t.Error("the filters were not rewritten")
	}
	if u, _ := (units.Store{Dir: pp.WorkDir}).Load(); !u.Units[0].On {
		t.Error("a folder was switched off before the sign-in")
	}

	// The next sign-in is always another account.
	st, err := r.b.LoginStart(ctx, "x", api.LoginStartRequest{})
	for err == nil && !st.Done {
		st, err = r.b.LoginContinue(ctx, "x", api.LoginContinueRequest{State: browserState})
	}
	if err != nil {
		t.Fatalf("sign-in: %v", err)
	}
	s, _ := readState(pp.State)
	if s.SignedOut || s.Unchecked || s.AccountID != accountID("onedrive", "DRIVE1") {
		t.Errorf("state: %+v", s)
	}
	if u, _ := (units.Store{Dir: pp.WorkDir}).Load(); u.Units[0].On {
		t.Error("the folder is still on with another account")
	}
}

func TestSwitchProviderRefusals(t *testing.T) {
	r := newSwitchRig(t, "icloud", "")
	r.d.checks.jobs = []*checkJob{{key: "Docs", state: checkQueued}}
	if _, err := r.b.SwitchProvider(testCtx(t), "x", "onedrive"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("queued check: %v", err)
	}
	r.d.checks.jobs = nil
	r.d.pair.HomeMode = false
	if _, err := r.b.SwitchProvider(testCtx(t), "x", "onedrive"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("not a home pair: %v", err)
	}
	if got := readFile(t, r.a.cfgPath); got != r.cfgText {
		t.Errorf("config changed:\n%s", got)
	}
}

func TestBrowserSignInThroughDaemon(t *testing.T) {
	r := newSwitchRig(t, "onedrive", "")
	ctx := testCtx(t)
	if _, err := r.b.LoginStart(ctx, "x", api.LoginStartRequest{AppleID: "a@b.c", Password: "p"}); !errors.Is(err, api.ErrBadRequest) {
		t.Fatalf("password for a browser sign-in: %v", err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(r.rclone), "mode"), []byte("hang"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := r.b.LoginStart(ctx, "x", api.LoginStartRequest{})
	if err != nil || !st.Waiting || st.BrowserURL != testAuthURL {
		t.Fatalf("start: %+v %v", st, err)
	}
	if p := pairOf(r.d); p.SignedOut {
		t.Errorf("shown as signed out while waiting: %+v", p)
	}
	if _, err := r.b.LoginCancel(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	// Nothing changed: the pair is not held and keeps its folders.
	s, _ := readState(r.a.paths("x").State)
	if s.Unchecked || r.d.isSignedOut() {
		t.Errorf("still held: %+v", s)
	}
	_, err = r.b.LoginContinue(ctx, "x", api.LoginContinueRequest{State: browserState})
	var ae *api.APIError
	if !errors.As(err, &ae) || ae.Code != api.CodeCancelled || ae.HTTPStatus != 409 {
		t.Errorf("after cancel: %v", err)
	}
}
