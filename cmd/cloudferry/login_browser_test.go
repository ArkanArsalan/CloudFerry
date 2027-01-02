package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

const testAuthURL = "http://127.0.0.1:53682/auth?state=Ab_c-123"

// ask prints the next question of rclone's non-interactive sign-in.
func ask(name, def string) {
	fmt.Printf(`{"State":"S-%s","Option":{"Name":"%s","Default":%s},"Error":""}`+"\n", name, name, def)
}

const signInDone = `{"State":"","Option":null,"Error":""}`

// fakeOneDriveRclone plays rclone's non-interactive OneDrive questions. The
// file "mode" next to it chooses what happens while the browser is open.
func fakeOneDriveRclone(f fakeRun) {
	f.logCall(f.path("calls.log"))
	cfg, mode := f.arg(2), strings.TrimSpace(f.read("mode"))
	switch {
	case f.has("config create"):
		b, _ := os.ReadFile(cfg)
		replaceText(cfg, withoutSection(string(b), "cf-x.onedrive")+"[cf-x.onedrive]\ntype = onedrive\n")
		ask("config_is_local", "true")
	case f.has("--state S-config_is_local --result true"):
		fmt.Fprintln(os.Stderr, "NOTICE: link: http://evil.example/auth?state=x")
		fmt.Fprintln(os.Stderr, "NOTICE: Please go to the following link: "+testAuthURL)
		switch mode {
		case "hang":
			time.Sleep(30 * time.Second)
			return
		case "busy":
			die(2, "failed to start auth webserver: listen tcp 127.0.0.1:53682: bind: address already in use")
		case "denied":
			die(2, "No code returned by remote server: access_denied: no")
		}
		appendFile(cfg, `token = {"access_token":"SECRET-TOKEN"}`+"\n")
		ask("config_type", `"onedrive"`)
	case f.has("--state S-config_type --result onedrive"):
		ask("config_driveid", `"DRIVE1"`)
	case f.has("--state S-config_driveid --result DRIVE1"):
		if mode != "nodrive" {
			appendFile(cfg, "drive_id = DRIVE1\n")
		}
		ask("config_drive_ok", "true")
	case f.has("--state S-config_drive_ok --result true"):
		fmt.Println(signInDone)
	default:
		die(1, "unexpected: "+f.cmd())
	}
}

const otherSection = "[other]\ntype = local\n"

func browserFixture(t *testing.T, mode, conf string) (browserRequest, string) {
	t.Helper()
	dir := t.TempDir()
	fake := fakeProgram(t, dir, "rclone", fakeSpec{Kind: "oneDrive"})
	qaWrite(t, filepath.Join(dir, "mode"), mode, 0o600)
	cfg := filepath.Join(dir, "rclone.conf")
	if err := os.WriteFile(cfg, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	pr, _ := provider.Get("onedrive")
	return browserRequest{Pair: "x", Provider: pr, Opts: loginOpts{Rclone: fake, Config: cfg, Remote: "cf-x.onedrive"}}, dir
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var lf *loginFailure
	if !errors.As(err, &lf) || lf.Code != code {
		t.Fatalf("err = %v, want code %s", err, code)
	}
	if strings.Contains(lf.Msg, "rclone") {
		t.Errorf("message shows rclone text: %s", lf.Msg)
	}
}

func TestBrowserLoginSuccess(t *testing.T) {
	req, dir := browserFixture(t, "", otherSection)
	var finished browserResult
	req.Finish = func(r browserResult) error { finished = r; return nil }
	var logins browserLogins
	job, err := logins.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	res, done, err := job.Wait(testCtx(t))
	if !done || err != nil || res.Account != "DRIVE1" || res.PrevAccount != "" || finished != res {
		t.Fatalf("res %+v done %v err %v", res, done, err)
	}
	if job.URL() != testAuthURL {
		t.Fatalf("URL = %q", job.URL())
	}
	calls := readFile(t, filepath.Join(dir, "calls.log"))
	if strings.Contains(calls, "SECRET-TOKEN") {
		t.Fatalf("token in argv:\n%s", calls)
	}
	for _, want := range []string{"config create cf-x.onedrive onedrive --non-interactive",
		"--result true --non-interactive config_auth_no_browser=true"} {
		if !strings.Contains(calls, want) {
			t.Errorf("no %q in:\n%s", want, calls)
		}
	}
	conf := readFile(t, req.Opts.Config)
	if !strings.Contains(conf, otherSection) || !strings.Contains(conf, "drive_id = DRIVE1") {
		t.Fatalf("config:\n%s", conf)
	}
	if logins.Job("x") != job || logins.Job("y") != nil {
		t.Fatal("Job lookup wrong")
	}
}

const oldSection = "[cf-x.onedrive]\ntype = onedrive\ntoken = OLD\ndrive_id = OLDDRIVE\n"

func TestBrowserLoginFailuresKeepThePreviousSignIn(t *testing.T) {
	for _, c := range []struct{ mode, code string }{{"busy", codePortBusy}, {"denied", codeBrowserDenied}} {
		t.Run(c.mode, func(t *testing.T) {
			req, _ := browserFixture(t, c.mode, otherSection+"\n"+oldSection)
			var logins browserLogins
			job, err := logins.Start(context.Background(), req)
			if err != nil {
				t.Fatal(err)
			}
			_, _, err = job.Wait(testCtx(t))
			wantCode(t, err, c.code)
			if conf := readFile(t, req.Opts.Config); !strings.Contains(conf, oldSection) || !strings.Contains(conf, otherSection) {
				t.Fatalf("config:\n%s", conf)
			}
		})
	}
}

func TestBrowserLoginRefusedAccount(t *testing.T) {
	req, _ := browserFixture(t, "", oldSection)
	req.Check = func(r browserResult) error {
		if r.PrevAccount != "OLDDRIVE" || r.Account != "DRIVE1" {
			t.Errorf("result %+v", r)
		}
		return &loginFailure{Code: codeAccount, Msg: "no"}
	}
	var logins browserLogins
	job, _ := logins.Start(context.Background(), req)
	_, _, err := job.Wait(testCtx(t))
	wantCode(t, err, codeAccount)
	if conf := readFile(t, req.Opts.Config); !strings.Contains(conf, "token = OLD") || strings.Contains(conf, "SECRET") {
		t.Fatalf("config:\n%s", conf)
	}
}

func TestBrowserLoginCancelAndOnlyOne(t *testing.T) {
	req, _ := browserFixture(t, "hang", otherSection)
	var logins browserLogins
	job, err := logins.Start(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	job.WaitURL(testCtx(t))
	if job.URL() != testAuthURL {
		t.Fatalf("URL = %q", job.URL())
	}
	if again, err := logins.Start(context.Background(), req); err != nil || again != job {
		t.Fatalf("same pair: %v %v", again, err)
	}
	other := req
	other.Pair = "y"
	if _, err := logins.Start(context.Background(), other); err == nil {
		t.Fatal("a second sign-in was accepted")
	}
	short, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, done, _ := job.Wait(short); done {
		t.Fatal("finished while the browser is open")
	}
	start := time.Now()
	job.Cancel()
	if time.Since(start) > 4*time.Second {
		t.Error("cancel was slow: rclone was not signalled")
	}
	_, _, err = job.Wait(testCtx(t))
	wantCode(t, err, codeCancelled)
	if conf := readFile(t, req.Opts.Config); conf != otherSection && conf != otherSection+"\n" {
		t.Fatalf("a partial section stayed:\n%q", conf)
	}
}

func TestBrowserLoginTimeout(t *testing.T) {
	req, _ := browserFixture(t, "hang", otherSection)
	logins := browserLogins{timeout: 500 * time.Millisecond}
	job, _ := logins.Start(context.Background(), req)
	_, _, err := job.Wait(testCtx(t))
	wantCode(t, err, codeBrowserTimeout)
}

func TestScrubTokens(t *testing.T) {
	got := scrubTokens(`{"access_token":"AAA","refresh_token": "BBB"} http://x/?code=CCC&state=1`)
	for _, secret := range []string{"AAA", "BBB", "CCC"} {
		if strings.Contains(got, secret) {
			t.Errorf("%s left in %s", secret, got)
		}
	}
}

func TestCLILoginOneDrive(t *testing.T) {
	_, dir := browserFixture(t, "", "")
	e := newTestEnv(t)
	body := fmt.Sprintf("[daemon]\nrclone_path = %q\n\n[[pair]]\nname = \"x\"\nlocal = %q\nprovider = %q\n",
		filepath.Join(dir, "rclone"), e.local, "onedrive")
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := cmdLogin([]string{"--config", e.cfg, "x"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s%s", code, out.String(), errb.String())
	}
	if !strings.Contains(out.String(), testAuthURL) || strings.Contains(out.String()+errb.String(), "SECRET") {
		t.Fatalf("output:\n%s%s", out.String(), errb.String())
	}
}

// Existing iCloud users keep the same remote and the same filter bytes; the
// other cloud gets its own remote.
func TestRemoteNamesAndFilters(t *testing.T) {
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	env.Dirs = config.Dirs{Home: home, Config: home + "/c", State: home + "/s", Data: home + "/d", Runtime: home + "/r"}
	env.CheckSyncDir = func(string) error { return nil }
	parse := func(prov string) config.Pair {
		c, err := config.Parse(fmt.Appendf(nil, "[[pair]]\nname = \"x\"\nlocal = %q\nprovider = %q\n", home+"/sync", prov), env)
		if err != nil {
			t.Fatal(err)
		}
		return c.Pairs[0]
	}
	ic, od, gd := parse("icloud"), parse("onedrive"), parse("gdrive")
	if ic.Remote != "cf-x" || od.Remote != "cf-x.onedrive" || gd.Remote != "cf-x.drive" {
		t.Fatalf("remotes %q %q %q", ic.Remote, od.Remote, gd.Remote)
	}
	golden := "+ .cloudferry-marker\n"
	for _, p := range []string{".~lock.*", "~$*", "*.swp", "*.swx", "*~", ".goutputstream-*",
		"*.part", "*.partial", "*.crdownload", "*.tmp", ".DS_Store", ".Trash-*", ".cloudferry-*"} {
		golden += "- " + p + "\n- " + p + "/**\n"
	}
	if runtime.GOOS == "windows" { // the files of Windows are never synced
		for _, p := range []string{"[Nn][Tt][Uu][Ss][Ee][Rr].[Dd][Aa][Tt]*", "[Nn][Tt][Uu][Ss][Ee][Rr].[Ii][Nn][Ii]",
			"[Nn][Tt][Uu][Ss][Ee][Rr].[Pp][Oo][Ll]", "[Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]", "[Tt][Hh][Uu][Mm][Bb][Ss].[Dd][Bb]"} {
			golden += "- " + p + "\n- " + p + "/**\n"
		}
	}
	got, err := rclonecmd.FiltersContent(ic.IgnorePatterns())
	if err != nil || string(got) != golden {
		t.Fatalf("iCloud filters changed (%v):\n%s", err, got)
	}
	got, err = rclonecmd.FiltersContent(od.IgnorePatterns())
	if err != nil || !strings.Contains(string(got), "- [Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]\n") || strings.Count(string(got), "- ~$*\n") != 1 {
		t.Fatalf("OneDrive filters (%v):\n%s", err, got)
	}
}
