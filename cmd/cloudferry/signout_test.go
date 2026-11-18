package main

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
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// SAFETY: temp directories, a fake rclone script and a stub engine only; no
// real remote, no user config.

const signedInConf = `[other]
type = local
foo = bar

[cf-t]
type = iclouddrive
apple_id = Me@Example.com
password = OBSC-pw
trust_token = TT-secret
cookies = COOKIE-secret
client_id = keep-me

[after]
type = local
password = not-ours
`

type signoutRig struct {
	cl      *api.Client
	d       *pairDaemon
	eng     *stubEngine
	conf    string
	state   string
	workDir string
}

// newSignoutRig serves a signed-in pair "t" in units mode with one folder (Docs)
// that is on and linked, with a record file in its work dir.
func newSignoutRig(t *testing.T) *signoutRig {
	t.Helper()
	dir := t.TempDir()
	fake := filepath.Join(dir, "rclone")
	if err := os.WriteFile(fake, []byte(fakeRcloneScript), 0o755); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	env := config.Env{
		Dirs:         config.Dirs{Home: filepath.Join(root, "h"), Config: filepath.Join(root, "c"), State: filepath.Join(root, "s"), Data: filepath.Join(root, "d"), Runtime: filepath.Join(root, "r")},
		Providers:    provider.Names(),
		CheckSyncDir: func(string) error { return nil },
	}
	d, eng := stubDaemon(t, "t", engine.Result{Outcome: engine.OK})
	w, err := watcher.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := &signoutRig{d: d, eng: eng, state: filepath.Join(root, "t.json"), workDir: filepath.Join(root, "work"), conf: filepath.Join(root, "own-rclone.conf")}
	d.pair = config.Pair{Name: "t", Provider: "icloud", Remote: "cf-t", OwnRemote: true}
	d.workDir, d.w = r.workDir, w
	d.sw = &stateWriter{log: slog.Default(), path: r.state, name: "t", w: w, logged: map[string]bool{}, st: pairState{Linked: true}}
	docs := units.Unit{Folder: "Docs", ID: units.FolderID("Docs"), On: true, Linked: true, LastOutcome: "ok"}
	if err := (units.Store{Dir: r.workDir}).Save(units.State{Mode: units.ModeUnits, Root: units.Unit{ID: units.RootID}, Units: []units.Unit{docs}}); err != nil {
		t.Fatal(err)
	}
	rec := filepath.Join(r.workDir, "units", docs.ID, "records.lst")
	if err := os.MkdirAll(filepath.Dir(rec), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rec, []byte("old listing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(r.conf, []byte(signedInConf), 0o600); err != nil {
		t.Fatal(err)
	}
	cl, a := onboardingBackend(t, env, filepath.Join(root, "config.toml"), &daemonBackend{ds: []*pairDaemon{d}})
	a.runner = &rclonecmd.Runner{RclonePath: fake}
	a.setup.cfg = &config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: r.conf}}
	r.cl = cl
	return r
}

func (r *signoutRig) login(t *testing.T, id string) {
	t.Helper()
	st, err := r.cl.LoginStart("t", api.LoginStartRequest{AppleID: id, Password: "pw-Z9"})
	if err != nil || st.Done {
		t.Fatalf("start: %+v %v", st, err)
	}
	if st, err = r.cl.LoginContinue("t", api.LoginContinueRequest{State: st.State, Answer: "123456"}); err != nil || !st.Done {
		t.Fatalf("continue: %+v %v", st, err)
	}
}

func (r *signoutRig) units(t *testing.T) units.State {
	t.Helper()
	st, err := (units.Store{Dir: r.workDir}).Load()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// Sign-out removes only the session keys of the pair's section; the section,
// apple_id, other keys and every other section stay. The file is the same
// otherwise (decrypted config compared before and after).
func TestSignOutRemovesOnlyTheSession(t *testing.T) {
	r := newSignoutRig(t)
	p, err := r.cl.SignOut("t")
	if err != nil || !p.SignedOut || !p.Paused || p.State != string(syncer.StateAuthRequired) || p.Reason != signedOutReason {
		t.Fatalf("SignOut: %+v %v", p, err)
	}
	const want = `[other]
type = local
foo = bar

[cf-t]
type = iclouddrive
apple_id = Me@Example.com
client_id = keep-me

[after]
type = local
password = not-ours
`
	if got, _ := os.ReadFile(r.conf); string(got) != want {
		t.Fatalf("config after sign-out:\n%s", got)
	}
	st, err := readState(r.state)
	if err != nil || !st.SignedOut || !st.Paused || st.SignedOutID != appleIDHash("me@example.com") || strings.Contains(st.SignedOutID, "example") {
		t.Fatalf("state: %+v %v", st, err)
	}
}

// While signed out nothing syncs, and files, units and records stay.
func TestSignedOutNeverSyncsAndKeepsEverything(t *testing.T) {
	r := newSignoutRig(t)
	if _, err := r.cl.SignOut("t"); err != nil {
		t.Fatal(err)
	}
	before := len(r.eng.calls())
	if err := r.cl.Sync("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("Sync while signed out: %v", err)
	}
	if _, err := r.cl.Resume("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("Resume while signed out: %v", err)
	}
	if err := r.cl.ConfirmDeletes("t"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("ConfirmDeletes while signed out: %v", err)
	}
	for _, f := range []func(string, string) (api.Pair, error){r.cl.CloudFolderRename, r.cl.CloudFolderSwitch} {
		if _, err := f("t", "Other"); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "signed out") {
			t.Errorf("cloud-folder change while signed out: %v", err)
		}
	}
	if n := len(r.eng.calls()); n != before {
		t.Errorf("%d sync(s) ran while signed out", n-before)
	}
	// the generic engine fails closed even if something asked it to run
	a := &app{setup: &setup{cfg: &config.Config{Pairs: []config.Pair{r.d.pair}}, env: config.Env{Dirs: config.Dirs{State: filepath.Dir(r.state)}}}}
	pp := a.paths("t")
	if err := os.MkdirAll(filepath.Dir(pp.State), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(pp.State, pairState{SignedOut: true}); err != nil {
		t.Fatal(err)
	}
	if err := (homeGuard{a: a}).check(pp.WorkDir); !errors.Is(err, engine.ErrCannotRun) {
		t.Errorf("guard: %v", err)
	}
	st := r.units(t)
	if len(st.Units) != 1 || !st.Units[0].On || !st.Units[0].Linked {
		t.Errorf("units changed: %+v", st)
	}
	if b, err := os.ReadFile(filepath.Join(r.workDir, "units", st.Units[0].ID, "records.lst")); err != nil || string(b) != "old listing" {
		t.Errorf("records changed: %q %v", b, err)
	}
}

// The same Apple ID signs in again: signed_out is cleared, the pair resumes
// (un-paused, a sync runs) and the folder choices stay.
func TestSameAppleIDResumes(t *testing.T) {
	r := newSignoutRig(t)
	if _, err := r.cl.SignOut("t"); err != nil {
		t.Fatal(err)
	}
	r.login(t, " ME@example.com ") // case and spaces do not make another account
	p, err := r.cl.Pair("t")
	if err != nil || p.SignedOut || p.Paused {
		t.Fatalf("pair after sign-in: %+v %v", p, err)
	}
	st, _ := readState(r.state)
	if st.SignedOut || st.Paused || st.SignedOutID != "" || st.LoginID != "" {
		t.Errorf("state: %+v", st)
	}
	if u := r.units(t).Units[0]; !u.On || !u.Linked {
		t.Errorf("the folder choice changed: %+v", u)
	}
	waitCond(t, "the sync after the sign-in", func() bool { return len(r.eng.calls()) > 0 })
}

// Another Apple ID: switched-on folders are switched off and their sync
// records moved aside (never deleted), so each needs a new check; nothing in
// the user's folders is touched.
func TestDifferentAppleIDNeedsNewChecks(t *testing.T) {
	r := newSignoutRig(t)
	userFile := filepath.Join(t.TempDir(), "mine.txt")
	if err := os.WriteFile(userFile, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := r.cl.SignOut("t"); err != nil {
		t.Fatal(err)
	}
	r.login(t, "other@example.com")
	p, _ := r.cl.Pair("t")
	if p.SignedOut {
		t.Fatal("still signed out")
	}
	u := r.units(t).Units[0]
	if u.On || u.Linked || u.LastOutcome != "" {
		t.Errorf("the folder is still on: %+v", u)
	}
	ents, _ := os.ReadDir(filepath.Join(r.workDir, "units"))
	moved := false
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), u.ID+".account-") {
			b, err := os.ReadFile(filepath.Join(r.workDir, "units", e.Name(), "records.lst"))
			moved = err == nil && string(b) == "old listing"
		}
		if e.Name() == u.ID {
			t.Error("the old sync records are still in place")
		}
	}
	if !moved {
		t.Errorf("the old records were not kept aside: %v", ents)
	}
	if b, _ := os.ReadFile(userFile); string(b) != "mine" {
		t.Error("a user file changed")
	}
}

// Wiring: the CLI asks the daemon and says what happened; without a daemon it says how to start one.
func TestSignOutCLIAndSessionKeys(t *testing.T) {
	e := newTestEnv(t)
	var out, errb strings.Builder
	if code := run([]string{"signout", "--config", e.cfg, "t"}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "not running") {
		t.Errorf("no daemon: code %d, %q", code, errb.String())
	}
	if code := run([]string{"signout", "--help"}, &out, &errb); code != 0 || !strings.Contains(out.String(), signoutSynopsis) {
		t.Errorf("help: code %d, %q", code, out.String())
	}
	for k, want := range map[string]bool{"password": true, "trust_token": true, "cookies": true, "session_id": true, "apple_id": false, "type": false, "client_id": false} {
		if sessionKey(k) != want {
			t.Errorf("sessionKey(%q) = %v", k, !want)
		}
	}
}
