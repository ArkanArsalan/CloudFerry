package rclonecmd

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// memStore is an in-memory platform.Secrets: tests never touch the real
// Secret Service.
type memStore struct {
	vals           map[string]string
	ops            []string
	getErr, setErr error
}

func (m *memStore) Get(_ context.Context, n string) (string, error) {
	m.ops = append(m.ops, "get")
	if m.getErr != nil {
		return "", m.getErr
	}
	if v, ok := m.vals[n]; ok {
		return v, nil
	}
	return "", platform.ErrSecretNotFound
}

func (m *memStore) Set(_ context.Context, n, v string) error {
	m.ops = append(m.ops, "set")
	if m.setErr != nil {
		return m.setErr
	}
	if m.vals == nil {
		m.vals = map[string]string{}
	}
	m.vals[n] = v
	return nil
}

func (m *memStore) Delete(context.Context, string) error { return nil }

func plainConfig(t *testing.T) (path, content string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "rclone.conf")
	content = "[cf-x]\ntype = local\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, content
}

// The key is stored before rclone encrypts; a failed store or a failed encrypt keeps the plain config.
func TestEnsureKeyFirstAndPlainKept(t *testing.T) {
	// Store fails: rclone must not even be started.
	e := newFake(t, scenario{})
	cfg, content := plainConfig(t)
	st := &memStore{setErr: platform.ErrSecretsUnavailable}
	c := ConfigCrypt{RclonePath: e.runner.RclonePath, Config: cfg, PassCmd: "x", Store: st}
	if state, err := c.Ensure(context.Background()); state != NoKeyring || err == nil {
		t.Fatalf("state %v err %v, want no-keyring", state, err)
	}
	if _, err := os.Stat(e.dump); err == nil {
		t.Fatal("rclone ran although the key could not be stored")
	}
	// Store works, rclone fails: the key was stored first, the plain config is intact.
	e = newFake(t, scenario{Exit: 1, Lines: []string{"boom"}})
	st = &memStore{}
	c = ConfigCrypt{RclonePath: e.runner.RclonePath, Config: cfg, PassCmd: "x", Store: st}
	if state, err := c.Ensure(context.Background()); state != Failed || err == nil {
		t.Fatalf("state %v err %v, want failed", state, err)
	}
	if !reflect.DeepEqual(st.ops, []string{"get", "set", "get"}) || len(st.vals[KeyNameFor(cfg)]) < 43 {
		t.Fatalf("ops %v key %q: want get,set,get and a 32-byte base64 key", st.ops, st.vals[KeyNameFor(cfg)])
	}
	if b, _ := os.ReadFile(cfg); string(b) != content {
		t.Fatalf("plain config changed: %q", b)
	}
	args, _ := e.dumped()
	if !slicesContain(args, "--password-command") || !slicesContain(args, "encryption") {
		t.Fatalf("rclone args %v", args)
	}
	// Rclone "succeeds" but the file is not encrypted: not reported as encrypted.
	e = newFake(t, scenario{})
	c.RclonePath = e.runner.RclonePath
	if state, _ := c.Ensure(context.Background()); state != Failed {
		t.Fatalf("state %v, want failed", state)
	}
}

func slicesContain(a []string, s string) bool {
	for _, x := range a {
		if x == s {
			return true
		}
	}
	return false
}

// The own-config invocation differs from the golden one only by --password-command; advanced mode never gets it.
func TestPasswordCommandOnlyOwnMode(t *testing.T) {
	if got, want := PasswordCommand("/opt/my dir/cloudferry", "internal", "rclone-config-pass"),
		`"/opt/my dir/cloudferry" "internal" "rclone-config-pass"`; got != want {
		t.Fatalf("PasswordCommand = %s", got)
	}
	// got runs one sync and checks the dumped args against Args(...) plus the expected tail.
	check := func(cfg, pass string, tail ...string) {
		t.Helper()
		e := newFake(t, scenario{})
		e.runner.RcloneConfig, e.runner.PasswordCommand = cfg, pass
		e.sync(context.Background())
		args, env := e.dumped()
		for _, kv := range env {
			if strings.Contains(kv, "KEYVALUE") {
				t.Fatal("key leaked into the environment")
			}
		}
		trash := args[slices.Index(args, "--backup-dir1")+1]
		want := Args(e.req, trash, cfg)
		if engine.CaseBlind { // the names of this run were checked
			want = append(want, ignoreCapitals, "--filter-from", args[slices.Index(args, "--filter-from")+1])
		}
		want = append(want, tail...)
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("args\n got %v\nwant %v", args, want)
		}
	}
	cfg := filepath.Join(t.TempDir(), "rc.conf")
	check(cfg, "")                               // golden, own config, not encrypted
	check(cfg, "PC", "--password-command", "PC") // golden + exactly that flag
	check("", "ignored")                         // advanced mode: no --config, no flag
}

// A config whose key cannot be read is a non-destructive stop, not a failure to retry blindly or an empty cloud.
func TestKeyUnavailableOutcome(t *testing.T) {
	for _, line := range []string{
		"2026/11/14 15:10:11 CRITICAL: Failed to load config file \"/c\": password command failed: exit status 1",
		"2026/11/14 15:10:11 CRITICAL: Failed to load config file \"/c\": using --password-command derived password, unable to decrypt configuration",
		"password:2026/11/14 15:10:11 CRITICAL: Failed to read line: EOF\nEnter configuration password:",
	} {
		e := newFake(t, scenario{Exit: 1, Lines: strings.Split(line, "\n")})
		e.runner.RcloneConfig, e.runner.PasswordCommand = filepath.Join(t.TempDir(), "rc.conf"), "x"
		res := e.sync(context.Background())
		if res.Outcome != engine.KeyUnavailable || res.Deleted != 0 || res.Message != KeyUnavailableMessage {
			t.Fatalf("%q: outcome %v msg %q", line, res.Outcome, res.Message)
		}
	}
}

// Real rclone: encrypt a temp config, sync two temp dirs through the password
// command, and a wrong key fails safely with nothing deleted.
func TestRealEncryptedRoundTrip(t *testing.T) {
	e := newReal(t)
	script := func(key string) string { // a program that prints the key
		return PasswordCommand(fakeProgram(t, t.TempDir(), "other", scenario{Stdout: key + "\n"}))
	}
	good, bad := script("KEYVALUE"), script("WRONGKEY")
	if err := os.WriteFile(e.cfg, []byte("[cf-x]\ntype = local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.write(e.local, "a.txt", "alpha")
	e.link() // before encryption: link() runs rclone without a password command
	store := &memStore{vals: map[string]string{KeyNameFor(e.cfg): "KEYVALUE"}}
	e.runner.PasswordCommand = good
	if state, err := e.runner.Crypt(store).Ensure(context.Background()); state != Encrypted || err != nil {
		t.Fatalf("Ensure: %v %v", state, err)
	}
	if b, _ := os.ReadFile(e.cfg); strings.Contains(string(b), "cf-x") || !strings.Contains(string(b), "RCLONE_ENCRYPT_V0") {
		t.Fatalf("config not encrypted:\n%s", b)
	}
	e.write(e.local, "b.txt", "beta")
	e.want(e.sync(false), engine.OK)
	if e.read(e.remote, "b.txt") != "beta" {
		t.Fatal("sync through the password command did not copy")
	}
	// Wrong key: stop, nothing deleted or changed, the config stays encrypted.
	e.runner.PasswordCommand = bad
	e.write(e.local, "c.txt", "gamma")
	os.Remove(filepath.Join(e.local, "a.txt"))
	res := e.sync(false)
	e.want(res, engine.KeyUnavailable)
	if !e.exists(e.remote, "a.txt") || e.exists(e.remote, "c.txt") || res.Deleted != 0 {
		t.Fatal("a wrong key must not delete or copy anything")
	}
	if enc, _ := ConfigIsEncrypted(e.cfg); !enc {
		t.Fatal("config no longer encrypted")
	}
}
