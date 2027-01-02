package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fake2FARclone: the first call asks the 2FA question, the --continue call with
// the right state and code reports success. It records its arguments and its
// environment next to itself.
func fake2FARclone(f fakeRun) {
	f.logCall(f.path("calls.log"))
	appendFile(f.path("env.txt"), strings.Join(os.Environ(), "\n")+"\n")
	_, after, continued := strings.Cut(f.cmd(), "--continue")
	switch {
	case f.cmd() == "obscure -":
		in, _ := io.ReadAll(os.Stdin)
		writeOrDie(f.path("stdin.txt"), string(in))
		fmt.Println("OBSCURED-xyz")
	case continued && strings.Contains(after, "--state S1 --result 123456"):
		fmt.Println(`{"State":"","Option":null,"Error":""}`)
	case continued:
		die(1, "wrong continue: "+f.cmd())
	default:
		fmt.Println(`{"State":"S1","Option":{"Name":"config_2fa","Help":"Enter the 2FA code","Default":"","IsPassword":false},"Error":""}`)
	}
}

// fake2FA puts fake2FARclone at dir/rclone and returns its path.
func fake2FA(t *testing.T, dir string) string {
	t.Helper()
	return fakeProgram(t, dir, "rclone", fakeSpec{Kind: "answer2FA"})
}

func TestLoginStateMachine(t *testing.T) {
	dir := t.TempDir()
	fake := fake2FA(t, dir)
	cfgPath := filepath.Join(t.TempDir(), "rclone.conf")
	other := "[other]\ntype = local\nfoo = bar\n"
	if err := os.WriteFile(cfgPath, []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RCLONE_CONFIG", "/should/not/reach/the/child")
	const password = "s3cret-pw-Z9"
	const obscured = "OBSCURED-xyz"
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
	if len(lines) != 3 ||
		lines[0] != "obscure -" ||
		lines[1] != "--config "+cfgPath+" config update cf-t apple_id=me@example.com --non-interactive" ||
		lines[2] != "--config "+cfgPath+" config update cf-t --continue --state S1 --result 123456 --non-interactive" {
		t.Fatalf("calls:\n%s", calls)
	}
	if in, _ := os.ReadFile(filepath.Join(dir, "stdin.txt")); string(in) != password {
		t.Fatalf("obscure got stdin %q", in)
	}
	for _, bad := range []string{password, obscured} {
		if strings.Contains(string(calls), bad) {
			t.Fatalf("argv contains %q:\n%s", bad, calls)
		}
	}
	env, _ := os.ReadFile(filepath.Join(dir, "env.txt"))
	if strings.Contains(string(env), password) || strings.Contains(string(env), obscured) || strings.Contains(string(env), "RCLONE_") {
		t.Fatalf("the child environment leaks something:\n%s", env)
	}
	// Our own config: 0600, section written, other section untouched, no plaintext.
	fi, err := os.Stat(cfgPath)
	if err != nil || fi.Mode().Perm() != privateFile() {
		t.Fatalf("config mode %v, err %v", fi, err)
	}
	b, _ := os.ReadFile(cfgPath)
	want := other + "\n[cf-t]\ntype = iclouddrive\napple_id = me@example.com\npassword = " + obscured + "\n"
	if string(b) != want {
		t.Fatalf("config:\n%s\nwant:\n%s", b, want)
	}
	// The plaintext is in no file CloudFerry wrote.
	if strings.Contains(string(b), password) {
		t.Error("the config contains the plaintext password")
	}
}

func TestUpsertRemote(t *testing.T) {
	p := filepath.Join(t.TempDir(), "r.conf")
	orig := "[cf-t]\ntype = iclouddrive\napple_id = a@x\npassword = old\ntrust_token = TT\n\n[z]\ntype = local\n"
	os.WriteFile(p, []byte(orig), 0o600)
	if err := upsertRemote(p, "cf-t", "iclouddrive", "a@x", "NEW"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	want := "[cf-t]\ntype = iclouddrive\napple_id = a@x\npassword = NEW\ntrust_token = TT\n\n[z]\ntype = local\n"
	if string(b) != want {
		t.Fatalf("same id:\n%s", b)
	}
	if err := upsertRemote(p, "cf-t", "iclouddrive", "b@x", "NEW2"); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(p)
	want = "[cf-t]\ntype = iclouddrive\napple_id = b@x\npassword = NEW2\n\n[z]\ntype = local\n"
	if string(b) != want {
		t.Fatalf("new id:\n%s", b)
	}
}

func TestLoginRefusedInAdvancedMode(t *testing.T) {
	e := newTestEnv(t) // its pair has remote = "testremote": advanced mode
	code, _, errs := e.cf("login", "t")
	if code != 1 || !strings.Contains(errs, "pair t uses your own rclone remote testremote; renew it with `rclone config reconnect testremote:`") {
		t.Fatalf("code %d, stderr %q", code, errs)
	}
}
