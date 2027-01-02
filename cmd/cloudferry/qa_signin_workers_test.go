package main

// QA for FR-44 (spec #7 B, C): the daemon with its workers, sync and API.
// SAFETY: a wrapper over the real rclone, whose only remote "testremote:" is an
// alias of a temp dir in a private config. No keyring (TestMain locks it).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/ipc"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

const (
	qaExpired = "ERROR : invalid_grant: the token has expired"
	qaLocked  = "CRITICAL: Failed to load config file: unable to decrypt configuration"
)

// fakeFailingRclone fails a command while the file fail-<command> is beside it.
func fakeFailingRclone(f fakeRun) {
	if msg, err := os.ReadFile(f.path("fail-" + f.op())); err == nil {
		_, _ = os.Stderr.Write(msg)
		os.Exit(1)
	}
	f.passOn()
}

// qaGate wraps the daemon's rclone: while fail-<command> exists, that command
// prints the file to stderr and exits 1. Returns the setter ("" removes it).
func qaGate(t *testing.T, e *testEnv) func(cmd, msg string) {
	t.Helper()
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	dir := t.TempDir()
	path := fakeProgram(t, dir, "rclone-qa", fakeSpec{Kind: "failWhen", P: map[string]string{"real": real}})
	b, err := os.ReadFile(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.cfg, []byte(strings.Replace(string(b), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", path), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return func(cmd, msg string) {
		f := filepath.Join(dir, "fail-"+cmd)
		if msg == "" {
			os.Remove(f)
		} else if err := os.WriteFile(f, []byte(msg+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func qaDaemon(t *testing.T) (cl *api.Client, set func(cmd, msg string)) {
	t.Helper()
	e, _ := homeModeEnv(t)
	set = qaGate(t, e)
	stop, sock := e.startDaemon(t)
	t.Cleanup(func() { stop() })
	return &api.Client{SocketPath: sock}, set
}

func qaPair(t *testing.T, cl *api.Client) api.Pair {
	t.Helper()
	st, err := cl.Status()
	if err != nil || len(st.Pairs) != 1 {
		t.Fatalf("status: %+v %v", st, err)
	}
	return st.Pairs[0]
}

func qaStatus(err error) (int, string) {
	var ae *api.APIError
	if errors.As(err, &ae) {
		return ae.HTTPStatus, ae.Code
	}
	return 0, ""
}

// A background check that fails on the sign-in flags the pair and leaves the
// note; a later OK sync clears the flag.
func TestQASignInBackgroundCheckFlagsPairAndOKSyncClears(t *testing.T) {
	cl, set := qaDaemon(t)
	set("lsf", qaExpired)
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "auth-required", func() bool { return qaPair(t, cl).State == string(syncer.StateAuthRequired) })
	if p := qaPair(t, cl); p.Outcome != "AuthRequired" {
		t.Errorf("pair: %+v", p)
	}
	set("lsf", "")
	if err := cl.Sync("t"); err != nil { // no listing in between: only the sync can clear it
		t.Fatal(err)
	}
	waitCond(t, "the OK sync to clear the flag", func() bool { return qaPair(t, cl).State != string(syncer.StateAuthRequired) })
	if f, ok := homeState(t, cl, "Documents"); !ok || f.State != "off" || f.Note != signInThenCheck {
		t.Errorf("folder after the failed check: %+v", f)
	}
}

// The same for the first sync, which runs in the other worker.
func TestQASignInFirstSyncFailureKeepsFolderOffWithNote(t *testing.T) {
	cl, set := qaDaemon(t)
	if _, err := cl.HomeFolderCheck("t", "Documents", ""); err != nil {
		t.Fatal(err)
	}
	tok := waitCheckState(t, cl, "Documents", "checked").Check.Result.Token
	set("check", qaExpired)
	if _, err := cl.HomeFolderApply("t", "Documents", tok); err != nil {
		t.Fatal(err)
	}
	waitCond(t, "auth-required", func() bool { return qaPair(t, cl).State == string(syncer.StateAuthRequired) })
	waitCond(t, "the note", func() bool {
		f, ok := homeState(t, cl, "Documents")
		return ok && f.State == "off" && f.Note == signInThenCheck
	})
}

func TestQASignInAPIStatusCodes(t *testing.T) {
	cl, set := qaDaemon(t)
	for _, tc := range []struct {
		name, msg string
		status    int
		code      string
		flagged   bool
	}{
		{"locked keyring first: no flag", qaLocked, http.StatusServiceUnavailable, "keyring_locked", false},
		{"expired", qaExpired, http.StatusUnauthorized, "auth_required", true},
	} {
		set("lsjson", tc.msg)
		_, err := cl.CloudList("t", "")
		if status, code := qaStatus(err); status != tc.status || code != tc.code || !strings.HasSuffix(err.Error(), "Nothing was changed.") {
			t.Errorf("%s: %d %q %v", tc.name, status, code, err)
		}
		if got := qaPair(t, cl).State == string(syncer.StateAuthRequired); got != tc.flagged {
			t.Errorf("%s: flagged = %v", tc.name, got)
		}
	}
}

// The app only learns about a pair through "state" events: after a listing
// shows that the sign-in works, one must say so (banner and tray).
func TestQASignInClearedFlagIsPublished(t *testing.T) {
	b, _, _, answer := signInRig(t)
	b.hub = ipc.NewHub()
	_, live, cancel := b.hub.Subscribe(-1)
	defer cancel()
	answer(authFails...)
	_, _ = b.CloudList(context.Background(), "t", "")
	for len(live) > 0 {
		<-live
	}
	answer(prints("[]"))
	if _, err := b.CloudList(context.Background(), "t", ""); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-live:
		if ev.Kind != "state" || strings.Contains(string(ev.Data), `"auth-required"`) {
			t.Errorf("event: %s %s", ev.Kind, ev.Data)
		}
	case <-time.After(2 * time.Second):
		t.Error("the flag was cleared but no state event was published: the app and tray keep showing Sign in again")
	}
}
