package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A fake rclone: the first call asks the 2FA question, the --continue call
// with the right state and code reports success. It records its arguments
// and its environment next to itself.
const fakeRcloneScript = `#!/bin/sh
d="${0%/*}"
echo "$@" >> "$d/calls.log"
env >> "$d/env.txt"
case "$*" in
*--continue*--state\ S1\ --result\ 123456*) echo '{"State":"","Option":null,"Error":""}' ;;
*--continue*) echo "wrong continue: $*" >&2; exit 1 ;;
*) echo '{"State":"S1","Option":{"Name":"config_2fa","Help":"Enter the 2FA code","Default":"","IsPassword":false},"Error":""}' ;;
esac
`

func TestLoginStateMachine(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "rclone")
	if err := os.WriteFile(fake, []byte(fakeRcloneScript), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "rclone.conf")
	t.Setenv("RCLONE_CONFIG", "/should/not/reach/the/child")
	const password = "s3cret-pw-Z9"
	var asked []loginQuestion
	err := runLogin(context.Background(), loginOpts{
		Rclone: fake, Config: cfgPath, Remote: "cf-t", AppleID: "me@example.com", Password: password,
		Ask: func(q loginQuestion) (string, error) { asked = append(asked, q); return "123456", nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 || asked[0].Help != "Enter the 2FA code" || asked[0].Name != "config_2fa" {
		t.Fatalf("asked %+v", asked)
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	if len(lines) != 2 ||
		lines[0] != "--config "+cfgPath+" config create cf-t iclouddrive apple_id=me@example.com password="+password+" --non-interactive --obscure" ||
		lines[1] != "--config "+cfgPath+" config update cf-t --continue --state S1 --result 123456 --non-interactive" {
		t.Fatalf("calls:\n%s", calls)
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env.txt"))
	if strings.Contains(string(env), password) || strings.Contains(string(env), "RCLONE_") {
		t.Fatalf("the child environment leaks something:\n%s", env)
	}
	// CloudFerry itself writes no file with the password.
	filepath.WalkDir(dir, func(p string, d os.DirEntry, _ error) error {
		if b, err := os.ReadFile(p); err == nil && !d.IsDir() && p != filepath.Join(dir, "calls.log") && strings.Contains(string(b), password) {
			t.Errorf("%s contains the password", p)
		}
		return nil
	})
	if b, err := os.ReadFile(cfgPath); err == nil && strings.Contains(string(b), password) {
		t.Error("the config contains the password")
	}
}

func TestLoginRefusedInAdvancedMode(t *testing.T) {
	e := newTestEnv(t) // its pair has remote = "testremote": advanced mode
	code, _, errs := e.cf("login", "t")
	if code != 1 || !strings.Contains(errs, "pair t uses your own rclone remote testremote; renew it with `rclone config reconnect testremote:`") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}
