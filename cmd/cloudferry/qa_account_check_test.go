package main

// QA of the account check and the cloud switch (FR-43, FR-44, invariants §4.1).
// SAFETY: temp directories, fake rclone scripts and a stub engine only.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// A config without the pair's section, as after D-064 set an unreadable config
// aside: nobody can name the account the records belong to.
const qaNoSectionConf = "[other]\ntype = local\n"

// qaAbandon starts an Apple ID sign-in and never answers the 2FA question.
func qaAbandon(t *testing.T, r *signoutRig, id string) {
	t.Helper()
	if st, err := r.cl.LoginStart("t", api.LoginStartRequest{AppleID: id, Password: "pw"}); err != nil || st.Done {
		t.Fatalf("start: %+v %v", st, err)
	}
}

// Records of an unknown account, a sign-in that is abandoned, then a second try
// with the same new account: the config now names that account, but the records
// still are not its own. The folder must be switched off, not synced.
func TestQAAccountUnknownRecordsStayUnknownAfterAbandonedSignIn(t *testing.T) {
	r := newSignoutRig(t)
	if err := os.WriteFile(r.conf, []byte(qaNoSectionConf), 0o600); err != nil {
		t.Fatal(err)
	}
	qaAbandon(t, r, "other@example.com")
	if s, _ := readState(r.state); !s.Unchecked {
		t.Fatalf("not held after the first try: %+v", s)
	}
	r.login(t, "other@example.com")
	if u := r.docs(t); u.On || u.Linked {
		t.Errorf("records of an unknown account are synced with the new one: %+v", u)
	}
}

// The same hole through "Sign out" between the two tries.
func TestQAAccountUnknownRecordsSurviveSignOutOfAbandonedSignIn(t *testing.T) {
	r := newSignoutRig(t)
	if err := os.WriteFile(r.conf, []byte(qaNoSectionConf), 0o600); err != nil {
		t.Fatal(err)
	}
	qaAbandon(t, r, "other@example.com")
	if _, err := r.cl.SignOut("t"); err != nil {
		t.Fatal(err)
	}
	r.login(t, "other@example.com")
	if u := r.docs(t); u.On || u.Linked {
		t.Errorf("records of an unknown account are synced with the new one: %+v", u)
	}
}

// The same for "cloudferry login" without a daemon.
func TestQAAccountCLIUnknownRecordsStayUnknownAfterAbandonedSignIn(t *testing.T) {
	r := newSignoutRig(t)
	if err := os.WriteFile(r.conf, []byte(qaNoSectionConf), 0o600); err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(t.TempDir(), "rclone")
	if err := os.WriteFile(fake, []byte(fakeRcloneScript), 0o755); err != nil {
		t.Fatal(err)
	}
	pr, _ := provider.Get("icloud")
	try := func(answer func(loginQuestion) (string, error)) error {
		st, err := readState(r.state)
		if err != nil {
			t.Fatal(err)
		}
		if !st.Unchecked {
			st.Linked = true
		}
		l := &localLogin{pr: pr, pp: pairPaths{State: r.state, WorkDir: r.workDir}, st: st,
			o: loginOpts{Rclone: fake, Config: r.conf, Remote: "cf-t"}}
		return l.apple(context.Background(), "other@example.com", "pw", answer)
	}
	if err := try(func(loginQuestion) (string, error) { return "", errors.New("closed") }); err == nil {
		t.Fatal("the abandoned sign-in succeeded")
	}
	if s, _ := readState(r.state); !s.Unchecked {
		t.Fatalf("not held after the first try: %+v", s)
	}
	if err := try(func(loginQuestion) (string, error) { return "123456", nil }); err != nil {
		t.Fatal(err)
	}
	if u := r.docs(t); u.On || u.Linked {
		t.Errorf("records of an unknown account are synced with the new one: %+v", u)
	}
}

// A locked keyring leaves the config untouched, so after unlocking the pair
// must sync again with the sign-in it had ("unlock, then Try again").
func TestQAAccountLockedKeyringBrowserSignInDoesNotHoldThePair(t *testing.T) {
	r := newSwitchRig(t, "onedrive", encryptedBody)
	pp := r.a.paths("x")
	r.d.sw.st.AccountID = accountID("onedrive", "DRIVE1")
	if err := writeState(pp.State, r.d.sw.st); err != nil {
		t.Fatal(err)
	}
	ctx := testCtx(t)
	st, err := r.b.LoginStart(ctx, "x", api.LoginStartRequest{})
	for err == nil && !st.Done {
		st, err = r.b.LoginContinue(ctx, "x", api.LoginContinueRequest{State: browserState})
	}
	if !errors.Is(err, api.ErrKeyringLocked) {
		t.Fatalf("sign-in: %v", err)
	}
	if got := readFile(t, r.a.setup.cfg.Daemon.RcloneConfig); got != encryptedBody {
		t.Fatalf("config changed: %q", got)
	}
	if s, _ := readState(pp.State); s.Unchecked || r.d.isSignedOut() {
		t.Errorf("pair is held although nothing changed: %+v", s)
	}
}

// Switching away and back before signing in resumes: same account, folders stay.
func TestQAAccountSwitchBackBeforeSignInKeepsFolders(t *testing.T) {
	r := newSwitchRig(t, "icloud", "[cf-x]\ntype = iclouddrive\napple_id = me@example.com\ntrust_token = T\n")
	ctx := testCtx(t)
	pp := r.a.paths("x")
	filters := readFile(t, pp.Filters)
	for _, cloud := range []string{"onedrive", "icloud"} {
		if _, err := r.b.SwitchProvider(ctx, "x", cloud); err != nil {
			t.Fatalf("switch to %s: %v", cloud, err)
		}
	}
	if got := readFile(t, r.a.cfgPath); got != r.cfgText {
		t.Errorf("config:\n%s", got)
	}
	if readFile(t, pp.Filters) != filters {
		t.Error("iCloud filters are not byte-identical after switching back")
	}
	if s, _ := readState(pp.State); !s.SignedOut {
		t.Fatalf("not signed out: %+v", s)
	}
	if err := r.b.SyncNow("x"); !errors.Is(err, api.ErrConflict) {
		t.Errorf("sync while signed out: %v", err)
	}
	if err := os.WriteFile(r.rclone, []byte(fakeRcloneScript), 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := r.b.LoginStart(ctx, "x", api.LoginStartRequest{AppleID: "me@example.com", Password: "pw"})
	if err == nil && !st.Done {
		st, err = r.b.LoginContinue(ctx, "x", api.LoginContinueRequest{State: st.State, Answer: "123456"})
	}
	if err != nil || !st.Done {
		t.Fatalf("sign-in: %+v %v", st, err)
	}
	u, err := (units.Store{Dir: pp.WorkDir}).Load()
	if err != nil || !u.Units[0].On || !u.Units[0].Linked {
		t.Errorf("folder switched off after switching back: %+v %v", u.Units, err)
	}
}

// A crash between the config write and the filters rewrite of a switch must not
// stop the next start, but a changed ignore rule is still refused (D-034).
func TestQAAccountRelaxedFiltersCheckStillRefusesRuleChanges(t *testing.T) {
	r := newSwitchRig(t, "icloud", "")
	pp := r.a.paths("x")
	od, _ := provider.Get("onedrive")
	switched := r.d.pair
	switched.Provider, switched.ProviderIgnore = "onedrive", od.ExtraIgnores()

	whole := switched
	whole.HomeMode = false
	if err := pp.prepare(whole, true); err == nil {
		t.Error("a linked whole pair accepted other filters")
	}
	changed := switched
	changed.ExtraIgnore = append(append([]string{}, switched.ExtraIgnore...), "*.keep-me-out")
	if err := pp.prepare(changed, true); err == nil {
		t.Error("a provider change hid a changed ignore rule")
	}
	if err := pp.prepare(switched, true); err != nil {
		t.Fatalf("interrupted switch: %v", err)
	}
	want, _ := rclonecmd.FiltersContent(switched.IgnorePatterns())
	if readFile(t, pp.Filters) != string(want) {
		t.Error("filters not rewritten for the new cloud")
	}
}

// A daemon restarted after a crash in the middle of a sign-in: the pair must not
// run, whatever asks the engine.
func TestQAAccountHeldPairNeverRunsAfterRestart(t *testing.T) {
	r := newSwitchRig(t, "icloud", "")
	pp := r.a.paths("x")
	if err := writeState(pp.State, pairState{Linked: true, AccountID: appleIDHash("a@b.c"), Unchecked: true}); err != nil {
		t.Fatal(err)
	}
	g := homeGuard{a: r.a} // no inner engine: reaching it would panic
	ctx := context.Background()
	if _, err := g.Sync(ctx, engine.Request{WorkDir: pp.WorkDir}); !errors.Is(err, engine.ErrCannotRun) {
		t.Errorf("Sync: %v", err)
	}
	if _, err := g.ApplyLink(ctx, engine.LinkRequest{WorkDir: pp.WorkDir}, engine.Preview{}); !errors.Is(err, engine.ErrCannotRun) {
		t.Errorf("ApplyLink: %v", err)
	}
}
