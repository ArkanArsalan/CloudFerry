package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// SAFETY: a shell script stands in for rclone; no real rclone, no remotes.
func signInRig(t *testing.T) (*daemonBackend, *pairDaemon, *fakeNotifier, func(body string)) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "rclone")
	answer := func(body string) {
		if err := os.WriteFile(script, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w, err := watcher.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rules, notes, _ := newRules()
	d, _ := stubDaemon(t, "t", engine.Result{Outcome: engine.OK})
	d.pair = config.Pair{Name: "t", Provider: "icloud", Remote: "fake", OwnRemote: true}
	d.w = w
	d.sw = &stateWriter{log: slog.Default(), path: filepath.Join(dir, "t.json"), name: "t", w: w, logged: map[string]bool{}, rules: rules}
	b := &daemonBackend{ds: []*pairDaemon{d}, onb: &onboarder{a: &app{runner: &rclonecmd.Runner{RclonePath: script}}}}
	return b, d, notes, answer
}

const authFails = "echo 'ERROR : invalid_grant' >&2; exit 1"

func TestCloudCallFlagsPairOnceAndSuccessClears(t *testing.T) {
	b, d, notes, answer := signInRig(t)
	ctx := context.Background()
	answer(authFails)
	for range 2 {
		_, err := b.CloudList(ctx, "t", "")
		if !errors.Is(err, api.ErrAuthRequired) || err.Error() != "sign in required: "+authRequiredText {
			t.Fatalf("CloudList: %v", err)
		}
	}
	p := pairOf(d)
	if p.State != string(syncer.StateAuthRequired) || p.Outcome != "AuthRequired" || !p.CanSignIn {
		t.Fatalf("pair: %+v", p)
	}
	if notes.count() != 1 {
		t.Fatalf("%d notifications, want 1", notes.count())
	}
	answer("echo '[]'")
	if _, err := b.CloudList(ctx, "t", ""); err != nil {
		t.Fatal(err)
	}
	if p := pairOf(d); p.State == string(syncer.StateAuthRequired) {
		t.Fatalf("flag not cleared: %+v", p)
	}
}

func TestLockedKeyringSetsNoFlag(t *testing.T) {
	b, d, notes, answer := signInRig(t)
	answer("echo 'CRITICAL: Failed to load config file: unable to decrypt configuration' >&2; exit 1")
	if _, err := b.CloudList(context.Background(), "t", ""); !errors.Is(err, api.ErrKeyringLocked) {
		t.Fatalf("CloudList: %v", err)
	}
	if p := pairOf(d); p.State == string(syncer.StateAuthRequired) || notes.count() != 0 {
		t.Fatalf("pair %+v, %d notifications", p, notes.count())
	}
}

func TestSignInFailureDropsTheQueuesAndKeepsFoldersOn(t *testing.T) {
	b, d, _, _ := signInRig(t)
	work := t.TempDir()
	on := units.State{Mode: units.ModeUnits, Root: units.Unit{ID: units.RootID},
		Units: []units.Unit{{Folder: "Docs", ID: units.FolderID("Docs"), On: true, Linked: true}}}
	if err := (units.Store{Dir: work}).Save(on); err != nil {
		t.Fatal(err)
	}
	job := func(key, state string) *checkJob {
		ctx, cancel := context.WithCancel(context.Background())
		return &checkJob{key: key, state: state, existed: true, ctx: ctx, cancel: cancel}
	}
	d.checks.jobs = []*checkJob{job("A", checkRunning), job("B", checkQueued), job("C", checkDone), job("D", checkQueued)}
	lctx, lcancel := context.WithCancel(context.Background())
	d.links.jobs = []*linkJob{{key: "E", ctx: lctx, cancel: lcancel}}

	b.stopForSignIn(d, engine.AuthFailure(engine.AuthRequired, "x"))

	checks := d.checks.snapshot()
	for _, k := range []string{"B", "D"} {
		if checks[k].state != "" || checks[k].note != signInThenCheck {
			t.Errorf("%s: %+v", k, checks[k])
		}
	}
	if checks["A"].state != checkRunning || checks["C"].state != checkDone {
		t.Errorf("running and finished checks changed: %+v", checks)
	}
	if len(d.links.jobs) != 0 || d.links.notes["E"] != signInThenCheck || lctx.Err() == nil {
		t.Errorf("queued first sync not dropped: %+v", d.links.notes)
	}
	if st, err := (units.Store{Dir: work}).Load(); err != nil || !st.Units[0].On {
		t.Errorf("folder switched off: %+v %v", st, err)
	}
}

func TestFailedFirstLinkOutcomeIsASignInFailure(t *testing.T) {
	le := &units.LinkError{Result: engine.Result{Outcome: engine.KeyMissing}}
	if ae := authFailureOf(le); ae == nil || ae.Outcome != engine.KeyMissing {
		t.Fatalf("%+v", ae)
	}
	if ae := authFailureOf(&units.LinkError{Result: engine.Result{Outcome: engine.Offline}}); ae != nil {
		t.Fatalf("offline: %+v", ae)
	}
}

func TestSignOutWithLockedKeyringIsKeyringLocked(t *testing.T) {
	r := newMKRig(t, &testStore{err: platform.ErrSecretsUnavailable})
	if _, _, err := r.o.signOutConfig(context.Background()); !errors.Is(err, engine.ErrKeyLocked) {
		t.Fatalf("signOutConfig: %v", err)
	}
	r.untouched(t)
}
