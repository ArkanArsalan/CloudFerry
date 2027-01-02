package main

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

const raw503 = `rclone failed (exit status 2): Error: authSRPInit: HTTP error 503 (503 Service Temporarily Unavailable) returned body: "<html><body>Apple</body></html>"
Usage:
  rclone config update name [key value]+ [flags]

Flags:
      --all   Ask the full set of questions
Use "rclone help config update" for more`

func TestClassifyLogin(t *testing.T) {
	tests := []struct {
		name, raw string
		answering bool
		code      string
	}{
		{"503 real", raw503, false, codeAppleBusy},
		{"502", "Error: authSRPComplete: HTTP error 502 (Bad Gateway)", false, codeAppleBusy},
		{"401", "Error: signin: HTTP error 401 (401 Unauthorized)", false, codeBadPassword},
		{"-20101", `Error: signin failed: {"serviceErrors":[{"code":"-20101","message":"Your Apple ID or password was incorrect."}]}`, false, codeBadPassword},
		{"bad 2fa", "Error: 2FA code is invalid", true, codeBadCode},
		{"403 while answering", "Error: HTTP error 403 (Forbidden)", true, codeBadCode},
		{"409", "Error: HTTP error 409 (Conflict)", false, codeAccount},
		{"locked", "Error: this account is locked", false, codeAccount},
		{"dns", "Error: Post https://idmsa.apple.com: dial tcp: lookup idmsa.apple.com: no such host", false, codeOffline},
		{"timeout", "Error: i/o timeout", false, codeOffline},
		{"adp", "Error: Advanced Data Protection is enabled", false, codeADP},
		{"other", "Error: something odd happened\nUsage:\n  rclone config", false, codeOther},
	}
	for _, tc := range tests {
		f := classifyLogin(tc.raw, tc.answering)
		if f.Code != tc.code {
			t.Errorf("%s: code %s, want %s", tc.name, f.Code, tc.code)
		}
		for _, bad := range []string{"Usage:", "Flags:", "rclone", "<html", "Use \""} {
			if strings.Contains(f.Msg, bad) {
				t.Errorf("%s: message has %q: %s", tc.name, bad, f.Msg)
			}
		}
	}
	o := classifyLogin("Error: something odd happened\nUsage:\n  x", false)
	if o.Msg != "Sign-in did not finish: something odd happened. Nothing was changed." {
		t.Errorf("other: %q", o.Msg)
	}
	if got := firstErrorLine("Error: " + strings.Repeat("x", 300)); len([]rune(got)) > 203 {
		t.Errorf("not clipped: %d", len(got))
	}
	if s := scrubSecrets("pw=abc code=1", "abc", "", "1"); s != "pw=*** code=***" {
		t.Errorf("scrub: %q", s)
	}
}

// fake503Rclone answers a sign-in as rclone does when Apple answers 503.
func fake503Rclone(f fakeRun) {
	if f.cmd() == "obscure -" {
		_, _ = io.Copy(io.Discard, os.Stdin)
		fmt.Println("OBSCURED-xyz")
		return
	}
	die(2, `Error: authSRPInit: HTTP error 503 (503 Service Temporarily Unavailable) returned body: "<html>Apple s3cret-pw-Z9</html>"`+
		"\nUsage:\n  rclone config update name [key value]+ [flags]\nFlags:")
}

// TestLoginFailureThroughAPI: Apple answers 503; the API message is plain,
// the raw text (without the password) is only in the journal.
func TestLoginFailureThroughAPI(t *testing.T) {
	dir := t.TempDir()
	fake := fakeProgram(t, dir, "rclone", fakeSpec{Kind: "loginFails"})
	root := t.TempDir()
	env := config.Env{
		Dirs:         config.Dirs{Home: filepath.Join(root, "h"), Config: filepath.Join(root, "c"), State: filepath.Join(root, "s"), Data: filepath.Join(root, "d"), Runtime: filepath.Join(root, "r")},
		Providers:    provider.Names(),
		CheckSyncDir: func(string) error { return nil },
	}
	d, _ := stubDaemon(t, "t", engine.Result{Outcome: engine.OK})
	w, err := watcher.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d.pair = config.Pair{Name: "t", Provider: "icloud", Remote: "cf-t", OwnRemote: true}
	d.sw = &stateWriter{log: slog.Default(), path: filepath.Join(root, "t.json"), name: "t", w: w, logged: map[string]bool{}}
	be := &daemonBackend{ds: []*pairDaemon{d}}
	cl, a := onboardingBackend(t, env, filepath.Join(root, "config.toml"), be)
	a.runner = &rclonecmd.Runner{RclonePath: fake}
	a.setup.cfg = &config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: filepath.Join(root, "own.conf")}}
	var jl bytes.Buffer
	be.onb.log = slog.New(slog.NewTextHandler(&jl, nil))

	_, err = cl.LoginStart("t", api.LoginStartRequest{AppleID: "me@example.com", Password: "s3cret-pw-Z9"})
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(err.Error(), "Apple's sign-in service is not answering") {
		t.Errorf("message: %v", err)
	}
	for _, bad := range []string{"Usage:", "Flags:", "rclone", "<html", "s3cret"} {
		if strings.Contains(err.Error(), bad) {
			t.Errorf("message has %q: %v", bad, err)
		}
	}
	j := jl.String()
	if !strings.Contains(j, "authSRPInit") || !strings.Contains(j, "Usage:") || strings.Contains(j, "s3cret-pw-Z9") || !strings.Contains(j, "***") {
		t.Errorf("journal: %s", j)
	}
}
