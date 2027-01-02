package main

// Google Drive browser sign-in: rclone's questions, the settings of the remote
// and the account identity (FR-46).
// SAFETY: a shell script stands in for rclone; temp directories and an
// in-memory credential store only. No browser, no real remote, no user config.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// fakeGoogleRclone plays rclone's non-interactive Google Drive questions and
// the "lsf -vv" root listing. "mode" beside it chooses a failure, "root" names
// the account's root folder.
func fakeGoogleRclone(f fakeRun) {
	f.logCall(f.path("calls.log"))
	cfg, mode := f.arg(2), strings.TrimSpace(f.read("mode"))
	root := strings.TrimSpace(f.read("root"))
	if root == "" {
		root = "0AFakeRootId"
	}
	name := regexp.MustCompile(`cf-[a-z]*\.drive`).FindString(f.cmd())
	text := func(path string) string { b, _ := os.ReadFile(path); return string(b) }
	needPass := func() {
		if !f.has("--password-command") {
			die(9, "no password")
		}
	}
	// add puts line into the section of the remote.
	add := func(line string) {
		var out strings.Builder
		for _, l := range strings.SplitAfter(text(cfg), "\n") {
			out.WriteString(l)
			if strings.TrimRight(l, "\r\n") == "["+name+"]" {
				out.WriteString(line + "\n")
			}
		}
		replaceText(cfg, out.String())
	}
	rootLine := func(id string) {
		fmt.Fprintf(os.Stderr, "2026/12/28 09:00:00 DEBUG : Google drive root '': 'root_folder_id = %s' - save this in the config to speed up startup\n", id)
	}
	settings := func() {
		for _, a := range f.args {
			if k, v, ok := strings.Cut(a, "="); ok && (strings.HasPrefix(k, "skip_") || k == "use_trash") {
				add(k + " = " + v)
			}
		}
	}
	// Like rclone, keep an encrypted config encrypted while changing it.
	encryptAgain := false
	end := func(code int) {
		if encryptAgain {
			encryptFake(cfg)
		}
		os.Exit(code)
	}
	fail := func(code int, msg string) {
		fmt.Fprintln(os.Stderr, msg)
		end(code)
	}
	switch {
	case f.has("config encryption remove"):
		if slices.Contains(strings.Split(text(cfg), "\n"), "LOST") {
			die(1, "Failed to load config file: password command failed: exit status 1")
		}
		decryptFake(cfg)
		return
	case f.has("config encryption set"):
		encryptFake(cfg)
		return
	case f.has("config create", "config update") && isEncrypted(cfg):
		needPass()
		decryptFake(cfg)
		encryptAgain = true
	}
	switch {
	case f.has("config create"):
		replaceText(cfg, withoutSection(text(cfg), name)+"["+name+"]\ntype = drive\n")
		settings()
		ask("config_shared_client_id", "true")
	case f.has("config update " + name + " skip_gdocs=true"):
		writeOrDie(f.path("at-update"), text(cfg))
		settings()
		if mode == "asksshared" {
			ask("config_shared_client_id", "true")
		} else {
			ask("config_is_local", "true")
		}
	case f.has("--state S-config_shared_client_id --result true"):
		ask("config_is_local", "true")
	case f.has("--state S-config_is_local --result true"):
		switch mode {
		case "badkey":
			fail(1, `CRITICAL: failed to get token: oauth2: "invalid_client" "Unauthorized" for OWNID with OWNSECRET`)
		case "errstate":
			fmt.Println(`{"State":"S-x","Option":null,"Error":"oauth2: invalid_client"}`)
			end(0)
		}
		fmt.Fprintln(os.Stderr, "NOTICE: Please go to the following link: "+testAuthURL)
		if mode == "hang" {
			time.Sleep(30 * time.Second)
			return
		}
		if mode != "notoken" {
			add(`token = {"access_token":"SECRET-TOKEN"}`)
		}
		writeOrDie(f.path("at-token"), text(cfg))
		ask("config_change_team_drive", "false")
	case f.has("--state S-config_change_team_drive --result false"):
		if mode == "nowrite" {
			lockConfig(cfg)
		}
		fmt.Println(signInDone)
	case f.has("lsf --max-depth 1 -vv " + name + ":"):
		atList := text(cfg)
		if isEncrypted(cfg) {
			needPass()
			atList = decrypted(cfg)
		}
		writeOrDie(f.path("at-lsf"), atList)
		fmt.Fprintln(os.Stderr, "2026/12/28 09:00:00 DEBUG : rclone: request SECRET-DEBUG")
		if strings.Contains("\n"+atList, "\nroot_folder_id") {
			end(0)
		}
		switch mode {
		case "noline":
		case "lsfile":
			fail(1, "2026/12/28 09:00:00 DEBUG : invalid_client.txt: Excluded\nCRITICAL: boom")
		case "lsfail":
			fail(1, "CRITICAL: Failed to create file system: SECRET-DEBUG")
		case "lsoffline":
			fail(1, "dial tcp: lookup www.googleapis.com: no such host SECRET-DEBUG")
		case "lshang", "readonlyhang":
			writeOrDie(f.path("listing"), "")
			if mode == "readonlyhang" {
				lockConfig(cfg)
				writeOrDie(f.path("listing"), "locked") // a test cancels only now
			}
			time.Sleep(30 * time.Second)
			return
		case "readonly":
			lockConfig(cfg)
			end(1)
		case "otherlines":
			fmt.Fprintln(os.Stderr, "2026/12/28 09:00:00 DEBUG : 'root_folder_id = EVIL' - save this in the config to speed up startup: Excluded\n"+
				"2026/12/28 09:00:00 DEBUG : a.txt: 'root_folder_id = EVIL' - save this in the config to speed up startup\n"+
				"'root_folder_id = EVIL' - save this in the config to speed up startup")
		case "injected":
			rootLine(root)
			rootLine("EVIL")
		case "refresh":
			replaceText(cfg, strings.ReplaceAll(text(cfg), "SECRET-TOKEN", "SECRET-REFRESHED"))
			rootLine(root)
		default:
			rootLine(root)
		}
	case f.has("lsjson", "lsd"):
		fmt.Println("[]")
	}
	end(0)
}

const (
	driveKey    = "client_id = OWNID\nclient_secret = OWNSECRET\n"
	driveOld    = "[cf-x.drive]\ntype = drive\n" + driveKey + "token = OLD\nroot_folder_id = OLDROOT\n"
	driveOwnKey = driveOld + "team_drive = 0ATeam\n"
)

func driveFixture(t *testing.T, mode, conf string) (browserRequest, string) {
	t.Helper()
	req, dir := browserFixture(t, mode, conf)
	setFake(t, req.Opts.Rclone, fakeSpec{Kind: "google"})
	req.Provider, _ = provider.Get("gdrive")
	req.Opts.Remote = "cf-x.drive"
	return req, dir
}

func signInDrive(t *testing.T, req browserRequest) (browserResult, error) {
	t.Helper()
	var logins browserLogins
	job, err := logins.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	res, done, err := job.Wait(testCtx(t))
	if !done {
		t.Fatal("the sign-in did not end")
	}
	return res, err
}

func driveSection(t *testing.T, req browserRequest) string {
	t.Helper()
	section, err := readSection(req.Opts.Config, req.Opts.Remote)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(section, "\n") + "\n"
}

func TestGoogleSignInWritesTheAccount(t *testing.T) {
	req, dir := driveFixture(t, "refresh", otherSection+"\n"+driveOld)
	res, err := signInDrive(t, req)
	if err != nil || res.PrevAccount != "OLDROOT" || res.Account != "0AFakeRootId" {
		t.Fatalf("res %+v err %v", res, err)
	}
	got := driveSection(t, req)
	for _, want := range []string{"type = drive\n", "skip_gdocs = true\n", "use_trash = true\n",
		"root_folder_id = 0AFakeRootId\n", "SECRET-REFRESHED"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the section:\n%s", want, got)
		}
	}
	if strings.Contains(got, "OLD") || !strings.Contains(readFile(t, req.Opts.Config), otherSection) {
		t.Errorf("config:\n%s", readFile(t, req.Opts.Config))
	}
	atList := readFile(t, filepath.Join(dir, "at-lsf"))
	if strings.Contains(atList, "root_folder_id") || !strings.Contains(atList, "skip_gdocs = true") {
		t.Errorf("config at the listing:\n%s", atList)
	}
	calls := readFile(t, filepath.Join(dir, "calls.log"))
	for _, want := range []string{"config update cf-x.drive skip_gdocs=true use_trash=true skip_shortcuts=true --non-interactive",
		"--state S-config_change_team_drive --result false",
		"lsf --max-depth 1 -vv cf-x.drive:"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in:\n%s", want, calls)
		}
	}
	if strings.Contains(calls, "SECRET") || strings.Contains(calls, "shared-with-me") {
		t.Errorf("argv:\n%s", calls)
	}
}

func TestGoogleSignInKeepsTheOwnKey(t *testing.T) {
	req, dir := driveFixture(t, "", driveOwnKey+"\n"+otherSection)
	res, err := signInDrive(t, req)
	if err != nil || res.PrevAccount != "OLDROOT" || res.Account != "0AFakeRootId" {
		t.Fatalf("res %+v err %v", res, err)
	}
	got := driveSection(t, req)
	for _, want := range []string{"client_id = OWNID\n", "client_secret = OWNSECRET\n", "root_folder_id = 0AFakeRootId\n",
		"skip_gdocs = true\n", "use_trash = true\n", "SECRET-TOKEN"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in the section:\n%s", want, got)
		}
	}
	for _, gone := range []string{"OLD", "team_drive"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q stayed:\n%s", gone, got)
		}
	}
	atStart := readFile(t, filepath.Join(dir, "at-update"))
	if strings.Contains(atStart, "token") || strings.Contains(atStart, "root_folder_id") ||
		!strings.Contains(atStart, "client_secret = OWNSECRET") || !strings.Contains(atStart, otherSection) {
		t.Errorf("config at the start:\n%s", atStart)
	}
	calls := readFile(t, filepath.Join(dir, "calls.log"))
	if !strings.Contains(calls, "config update cf-x.drive skip_gdocs=true use_trash=true skip_shortcuts=true --non-interactive") || strings.Contains(calls, "config create") {
		t.Errorf("calls:\n%s", calls)
	}
	for _, secret := range []string{"OWNID", "OWNSECRET", "SECRET-TOKEN", "config_shared_client_id"} {
		if strings.Contains(calls, secret) {
			t.Errorf("%s in argv:\n%s", secret, calls)
		}
	}
}

// A power loss right after rclone saved the token must not leave a section that
// syncs without the settings: rclone gets them with its first call.
func TestGoogleSettingsAreThereBeforeTheToken(t *testing.T) {
	for _, conf := range []string{"[cf-x.drive]\ntype = drive\n" + driveKey, driveOwnKey} {
		req, dir := driveFixture(t, "", conf)
		if _, err := signInDrive(t, req); err != nil {
			t.Fatal(err)
		}
		atToken, final := readFile(t, filepath.Join(dir, "at-token")), driveSection(t, req)
		for _, want := range []string{"skip_gdocs = true\n", "use_trash = true\n", "skip_shortcuts = true\n"} {
			if !strings.Contains(atToken, want) {
				t.Errorf("no %q when the token was saved:\n%s", want, atToken)
			}
			if strings.Count(final, want) != 1 {
				t.Errorf("not exactly one %q at the end:\n%s", want, final)
			}
		}
	}
}

// Only the line rclone itself logs for the root supplies the account. Without
// it the account is unknown, which is allowed for Google Drive.
func TestGoogleSignInRootLine(t *testing.T) {
	for _, c := range []struct{ name, mode, root, want string }{
		{"missing", "noline", "", ""},
		{"only lines that are not rclone's", "otherlines", "", ""},
		{"rclone's placeholder for no access to the root", "", "root", ""},
		{"a later copy of the line", "injected", "REAL", "REAL"},
	} {
		for _, conf := range []string{driveOld, driveOwnKey} {
			t.Run(c.name, func(t *testing.T) {
				req, dir := driveFixture(t, c.mode, conf)
				if c.root != "" {
					qaWrite(t, filepath.Join(dir, "root"), c.root, 0o600)
				}
				res, err := signInDrive(t, req)
				if err != nil || res.Account != c.want {
					t.Fatalf("res %+v err %v", res, err)
				}
				got := driveSection(t, req)
				if sectionValue(strings.Split(got, "\n"), "root_folder_id") != c.want || !strings.Contains(got, "SECRET-TOKEN") {
					t.Errorf("section:\n%s", got)
				}
				id, err := req.Opts.configAccount(testCtx(t), "gdrive")
				if err != nil || id != accountID("gdrive", c.want) {
					t.Errorf("configAccount = %q %v", id, err)
				}
			})
		}
	}
}

func TestGoogleSignInFailuresKeepThePreviousSignIn(t *testing.T) {
	for _, c := range []struct{ name, mode, conf, code string }{
		{"listing fails", "lsfail", driveOld, codeOther},
		{"listing offline", "lsoffline", driveOld, codeOffline},
		{"listing fails, with a team drive", "lsfail", driveOwnKey, codeOther},
		{"no token", "notoken", driveOld, codeOther},
		{"shared key asked although an own key is set", "asksshared", driveOwnKey, codeOther},
	} {
		t.Run(c.name, func(t *testing.T) {
			req, dir := driveFixture(t, c.mode, c.conf+"\n"+otherSection)
			_, err := signInDrive(t, req)
			wantCode(t, err, c.code)
			var lf *loginFailure
			errors.As(err, &lf)
			if strings.Contains(lf.Raw+lf.Msg, "SECRET") {
				t.Errorf("rclone's debug output is kept: %s / %s", lf.Raw, lf.Msg)
			}
			if conf := readFile(t, req.Opts.Config); !strings.Contains(conf, c.conf) || !strings.Contains(conf, otherSection) {
				t.Errorf("config:\n%s", conf)
			}
			if c.mode == "asksshared" {
				if calls := readFile(t, filepath.Join(dir, "calls.log")); strings.Contains(calls, "--continue") {
					t.Errorf("answered:\n%s", calls)
				}
				if !strings.Contains(lf.Msg, "your own Google key") {
					t.Errorf("message: %s", lf.Msg)
				}
			}
		})
	}
}

func TestGoogleSignInCancelAndTimeoutDuringTheListing(t *testing.T) {
	for name, c := range map[string]struct {
		timeout time.Duration
		code    string
	}{"cancel": {0, codeCancelled}, "timeout": {3 * time.Second, codeBrowserTimeout}} {
		t.Run(name, func(t *testing.T) {
			req, dir := driveFixture(t, "lshang", driveOld)
			logins := browserLogins{timeout: c.timeout}
			job, err := logins.Start(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			waitCond(t, "the listing", func() bool { _, err := os.Stat(filepath.Join(dir, "listing")); return err == nil })
			if c.timeout == 0 {
				job.Cancel()
			}
			_, _, err = job.Wait(testCtx(t))
			wantCode(t, err, c.code)
			if got := driveSection(t, req); "[cf-x.drive]\n"+got != driveOld {
				t.Errorf("section:\n%s", got)
			}
		})
	}
}

func TestOneDriveSignInStillNeedsADrive(t *testing.T) {
	req, _ := browserFixture(t, "nodrive", oldSection)
	var logins browserLogins
	job, err := logins.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = job.Wait(testCtx(t))
	wantCode(t, err, codeOther)
	if conf := readFile(t, req.Opts.Config); !strings.Contains(conf, oldSection) {
		t.Fatalf("config:\n%s", conf)
	}
}

// newDriveRig is the daemon rig of newQAODRig on Google Drive with an own key.
// root is the root folder in the config before the sign-in, "" for none.
func newDriveRig(t *testing.T, root string) *qaODRig {
	t.Helper()
	return newDriveRigWith(t, root, driveKey)
}

// newDriveRigWith is newDriveRig with these key lines in the section.
func newDriveRigWith(t *testing.T, root, key string) *qaODRig {
	t.Helper()
	conf := "[cf-t.drive]\ntype = drive\n" + key + "token = OLD-TOKEN\n"
	if root != "" {
		conf += "root_folder_id = " + root + "\n"
	}
	r := newQAODRig(t, "gdrive", conf)
	setFake(t, r.fake, fakeSpec{Kind: "google"})
	return r
}

func (r *qaODRig) signInDrive(t *testing.T) {
	t.Helper()
	st := r.start(t)
	if !st.Done {
		var err error
		if st, err = r.finish(); err != nil || !st.Done {
			t.Fatalf("sign-in: %+v %v", st, err)
		}
	}
}

// The records stay with a folder only if both sides of the account are known and
// equal (D-068).
func TestGoogleAccountDecidesTheFolderReset(t *testing.T) {
	a, b := accountID("gdrive", "ROOT-A"), accountID("gdrive", "ROOT-B")
	if a == b || a == "" {
		t.Fatal("two roots give one account")
	}
	for _, c := range []struct {
		name, confRoot, stateID, mode, newRoot, want string
		reset                                        bool
	}{
		{name: "same account", confRoot: "ROOT-A", stateID: a, newRoot: "ROOT-A", want: a},
		{name: "same account, only the config says so", confRoot: "ROOT-A", newRoot: "ROOT-A", want: a},
		{name: "another account", confRoot: "ROOT-A", stateID: a, newRoot: "ROOT-B", want: b, reset: true},
		{name: "known to unknown", confRoot: "ROOT-A", stateID: a, mode: "noline", reset: true},
		{name: "unknown to unknown", mode: "noline", reset: true},
		{name: "unknown to unknown, marked", stateID: unknownAccount, mode: "noline", reset: true},
		{name: "unknown to known", stateID: unknownAccount, newRoot: "ROOT-A", want: a, reset: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newDriveRig(t, c.confRoot)
			r.d.sw.st.AccountID = c.stateID
			r.mode(t, c.mode)
			qaWrite(t, filepath.Join(r.fakeDir, "root"), c.newRoot, 0o600)
			r.signInDrive(t)
			s, err := readState(r.state)
			if err != nil || s.Unchecked || s.AccountID != c.want {
				t.Fatalf("state: %+v %v", s, err)
			}
			if r.docsOn(t) == c.reset {
				t.Errorf("folder on = %v", !c.reset)
			}
			r.noSecrets(t)
		})
	}
}

// Two sign-ins in a row without an identity are never "the same account".
func TestGoogleUnknownAccountTwice(t *testing.T) {
	r := newDriveRig(t, "")
	r.mode(t, "noline")
	for n := range 2 {
		st, err := (units.Store{Dir: r.workDir}).Load()
		if err != nil {
			t.Fatal(err)
		}
		r.be.cancelBrowser("t")
		waitCond(t, "no queued check", func() bool { return !r.d.hasWork() })
		st.Units[0].On, st.Units[0].Linked = true, true
		if err := (units.Store{Dir: r.workDir}).Save(st); err != nil {
			t.Fatal(err)
		}
		r.signInDrive(t)
		if r.docsOn(t) {
			t.Fatalf("sign-in %d kept the folder on", n+1)
		}
	}
}

func TestGoogleListingFailureIsNotLogged(t *testing.T) {
	r := newDriveRig(t, "ROOT-A")
	r.mode(t, "lsfail")
	st, err := r.cl.LoginStart("t", api.LoginStartRequest{})
	if err == nil && !st.Done {
		_, err = r.finish()
	}
	if err == nil || strings.Contains(err.Error(), "SECRET") || strings.Contains(r.logs.String(), "SECRET") {
		t.Fatalf("err = %v, log:\n%s", err, r.logs.String())
	}
	if s, _ := readState(r.state); s.Unchecked || !r.docsOn(t) {
		t.Errorf("state %+v after a failed sign-in", s)
	}
}

// wantNotPutBack: the error says that the previous sign-in is gone, and only that.
func wantNotPutBack(t *testing.T, msg string) {
	t.Helper()
	if !strings.Contains(msg, "could not be restored") || !strings.Contains(msg, "stays stopped") ||
		!strings.Contains(msg, "Sign in again") || strings.Contains(msg, "Nothing was changed") || strings.Contains(msg, "SECRET") {
		t.Errorf("message: %s", msg)
	}
}

// A sign-in that could not be undone keeps its code and the reason of the
// failed restore, also when it was cancelled or timed out.
func TestGoogleSignInNotPutBackKeepsTheCode(t *testing.T) {
	for name, c := range map[string]struct {
		mode    string
		timeout time.Duration
		cancel  bool
		code    string
	}{
		"settings cannot be written": {mode: "nowrite", code: codeOther},
		"cancel":                     {mode: "readonlyhang", cancel: true, code: codeCancelled},
		"timeout":                    {mode: "readonlyhang", timeout: 10 * time.Second, code: codeBrowserTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			req, dir := driveFixture(t, c.mode, driveOld)
			t.Cleanup(func() { unlockConfig(req.Opts.Config) })
			logins := browserLogins{timeout: c.timeout}
			job, err := logins.Start(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			if c.cancel {
				// Locking takes a moment on Windows, where it runs a program.
				waitCond(t, "the locked config", func() bool {
					b, _ := os.ReadFile(filepath.Join(dir, "listing"))
					return string(b) == "locked"
				})
				job.Cancel()
			}
			_, _, err = job.Wait(testCtx(t))
			if !strings.Contains(readFile(t, req.Opts.Config), "SECRET-TOKEN") {
				wroteLocked(t)
			}
			wantCode(t, err, c.code)
			if !errors.Is(err, errNotPutBack) {
				t.Fatalf("err = %v", err)
			}
			wantNotPutBack(t, err.Error())
			var lf *loginFailure
			errors.As(err, &lf)
			if !strings.Contains(lf.Raw, deniedText()) || strings.Contains(lf.Raw, "SECRET") {
				t.Errorf("raw: %s", lf.Raw)
			}
		})
	}
}

// A refused account keeps its explanation; only "nothing was changed" goes.
func TestGoogleSignInNotPutBackKeepsTheRefusal(t *testing.T) {
	req, _ := driveFixture(t, "", driveOld)
	t.Cleanup(func() { unlockConfig(req.Opts.Config) })
	req.Check = func(browserResult) error {
		lockConfig(req.Opts.Config)
		return &loginFailure{Code: codeAccount, Msg: wholeOtherAccount + ". Nothing was changed."}
	}
	_, err := signInDrive(t, req)
	if !strings.Contains(readFile(t, req.Opts.Config), "SECRET-TOKEN") {
		wroteLocked(t)
	}
	wantCode(t, err, codeAccount)
	if !errors.Is(err, errNotPutBack) || !strings.HasPrefix(err.Error(), wholeOtherAccount+". ") {
		t.Fatalf("err = %v", err)
	}
	wantNotPutBack(t, err.Error())
}

// With an unknown account nothing can tell whether the config is the old one
// again, so a sign-in that could not be put back keeps the pair stopped.
func TestGoogleSignInNotPutBackKeepsThePairStopped(t *testing.T) {
	r := newDriveRig(t, "")
	r.mode(t, "readonly")
	t.Cleanup(func() { unlockConfig(r.conf) })
	st, err := r.cl.LoginStart("t", api.LoginStartRequest{})
	if err == nil && !st.Done {
		_, err = r.finish()
	}
	if err == nil {
		t.Fatal("no error")
	}
	if !strings.Contains(readFile(t, r.conf), "SECRET-TOKEN") {
		wroteLocked(t)
	}
	if s, _ := readState(r.state); !s.Unchecked {
		t.Fatalf("the pair may sync with the new sign-in: %+v", s)
	}
	wantNotPutBack(t, err.Error())
	if !strings.Contains(err.Error(), "The sign-in with Google did not finish.") {
		t.Errorf("the cause is not explained: %v", err)
	}
	if log := r.logs.String(); !strings.Contains(log, deniedText()) || strings.Contains(log, "SECRET") {
		t.Errorf("log:\n%s", log)
	}
}

func TestGoogleSignInWithAnEncryptedConfig(t *testing.T) {
	withStore(t, &testStore{vals: map[string]string{}})
	r := newDriveRig(t, "ROOT-A")
	crypt, err := newCrypt(r.a.runner.RclonePath, r.conf)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := crypt.Ensure(context.Background()); st != rclonecmd.Encrypted {
		t.Fatalf("Ensure: %v %v", st, err)
	}
	r.signInDrive(t)
	if enc, _ := rclonecmd.ConfigIsEncrypted(r.conf); !enc {
		t.Fatal("the config was left decrypted")
	}
	if err := crypt.Remove(context.Background()); err != nil {
		t.Fatal(err)
	}
	if conf := readFile(t, r.conf); !strings.Contains(conf, "root_folder_id = 0AFakeRootId") {
		t.Errorf("config:\n%s", conf)
	}
}

// wroteLocked ends a test whose locked config was written all the same; only
// root can do that.
func wroteLocked(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root can write a read-only folder")
	}
	t.Fatal("the config was written although it is read-only")
}

// cliDriveLogin runs "cloudferry login" for a linked Google Drive pair whose
// account is unknown, and returns its state afterwards.
func cliDriveLogin(t *testing.T, mode string) (code int, output, conf string, st pairState) {
	t.Helper()
	withStore(t, &testStore{err: platform.ErrSecretsUnavailable})
	_, dir := driveFixture(t, mode, "")
	e := newTestEnv(t)
	body := fmt.Sprintf("[daemon]\nrclone_path = %q\n\n[[pair]]\nname = \"x\"\nlocal = %q\nprovider = %q\n",
		filepath.Join(dir, "rclone"), e.local, "gdrive")
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, c := loadSetup("t", e.cfg, os.Stderr)
	if c != 0 {
		t.Fatalf("setup: %d", c)
	}
	state, conf := s.paths("x").State, s.cfg.Daemon.RcloneConfig
	if !strings.HasPrefix(conf, e.root) {
		t.Fatalf("the config is outside the test directory: %s", conf)
	}
	qaWrite(t, conf, "[cf-x.drive]\ntype = drive\n"+driveKey, 0o600)
	if err := os.MkdirAll(filepath.Dir(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeState(state, pairState{Linked: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unlockConfig(conf) })
	var out, errb bytes.Buffer
	code = cmdLogin([]string{"--config", e.cfg, "x"}, &out, &errb)
	st, err := readState(state)
	if err != nil {
		t.Fatal(err)
	}
	return code, out.String() + errb.String(), conf, st
}

func TestCLILoginGoogleDriveUnknownAccountLinksAgain(t *testing.T) {
	code, output, _, st := cliDriveLogin(t, "noline")
	if code != 0 || st.Linked || st.Unchecked || st.AccountID != "" {
		t.Fatalf("exit %d, state %+v:\n%s", code, st, output)
	}
	if strings.Contains(output, "SECRET") || !strings.Contains(output, "cloudferry link x") {
		t.Fatalf("output:\n%s", output)
	}
}

func TestCLILoginGoogleDriveNotPutBackKeepsThePairStopped(t *testing.T) {
	code, output, conf, st := cliDriveLogin(t, "readonly")
	if code == 0 || strings.Contains(output, "SECRET") {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	if !strings.Contains(readFile(t, conf), "SECRET-TOKEN") {
		wroteLocked(t)
	}
	if !st.Unchecked {
		t.Fatalf("the pair may sync with the new sign-in: %+v", st)
	}
	wantNotPutBack(t, output)
}
