package main

import (
	"context"
	"encoding/json"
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
	"github.com/ArkanArsalan/CloudFerry/internal/ipc"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/watcher"
)

// SAFETY: these tests use temp directories only: a fake rclone script or the
// private alias remote of newTestEnv; never the user's rclone config.

// onboardingBackend serves a backend with a fake environment over a socket
// in a short temp directory (unix socket paths are short).
func onboardingBackend(t *testing.T, env config.Env, cfgPath string, be *daemonBackend) (*api.Client, *app) {
	t.Helper()
	cfg, err := config.ParseAllowEmpty(nil, env)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{setup: &setup{env: env, cfgPath: cfgPath, cfg: cfg}, resolvedCfg: cfg}
	ctx, cancel := context.WithCancel(context.Background())
	be.hub = ipc.NewHub()
	be.cfg = cfg
	be.check = a.checkPair
	be.onb = &onboarder{a: a, log: slog.Default(), ctx: ctx, launch: func(*pairDaemon) {}}
	sockDir, err := os.MkdirTemp("", "cf")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(sockDir, "d.sock")
	done := make(chan error, 1)
	go func() { done <- ipc.Serve(ctx, sock, be) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = os.RemoveAll(sockDir)
		for _, d := range be.ds { // Windows cannot remove a folder with a held lock
			if d.j != nil { // some rigs have bare pairs
				d.close()
			}
		}
	})
	cl := &api.Client{SocketPath: sock}
	waitCond(t, "the socket", func() bool { _, err := cl.Health(); return err == nil })
	return cl, a
}

// TestDaemonWithoutConfigAddsAPair: a daemon without config file serves the
// API with setup_needed; POST /v1/pairs writes a valid 0600 config and starts
// the pair unlinked; the same name again is a conflict.
func TestDaemonWithoutConfigAddsAPair(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t) // the daemon resolves rclone; the private config is not used by this pair
	if err := os.Remove(e.cfg); err != nil {
		t.Fatal(err)
	}
	stop, _ := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: api.SocketPath(e.run)}
	st, err := cl.Status()
	if err != nil || !st.SetupNeeded || st.Pairs == nil || len(st.Pairs) != 0 {
		t.Fatalf("status %+v err %v", st, err)
	}
	local := filepath.Join(e.root, "NewFolder") // does not exist yet; its parent does
	p, err := cl.AddPair(api.AddPairRequest{Name: "icloud", Local: local, RemotePath: "Fedora Link"})
	if err != nil || p.Name != "icloud" || p.Linked || p.State != "unlinked" {
		t.Fatalf("AddPair: %+v %v", p, err)
	}
	if fi, err := os.Stat(local); err != nil || !fi.IsDir() {
		t.Fatalf("the folder was not created: %v", err)
	}
	if fi, err := os.Stat(e.cfg); err != nil || fi.Mode().Perm() != privateFile() {
		t.Fatalf("config file: %v %v", fi, err)
	}
	env, _, err := platformEnv()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(e.cfg, env)
	if err != nil || len(cfg.Pairs) != 1 || cfg.Pairs[0].Name != "icloud" || !cfg.Daemon.OwnConfig || cfg.Pairs[0].RemotePath != "Fedora Link" {
		t.Fatalf("config.Load: %+v %v", cfg, err)
	}
	st, err = cl.Status()
	if err != nil || st.SetupNeeded || len(st.Pairs) != 1 || st.Pairs[0].Linked || st.Pairs[0].State != "unlinked" {
		t.Fatalf("status after add: %+v %v", st, err)
	}
	if _, err := cl.AddPair(api.AddPairRequest{Name: "icloud", Local: filepath.Join(e.root, "Other"), RemotePath: "X"}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("same name again: %v", err)
	}
}

// TestAddPairValidation: the CLI's rules apply, and a refusal changes nothing.
func TestAddPairValidation(t *testing.T) {
	root := t.TempDir()
	fuse := filepath.Join(root, "fuse")
	env := config.Env{
		Dirs:      config.Dirs{Home: filepath.Join(root, "h"), Config: filepath.Join(root, "c"), State: filepath.Join(root, "s"), Data: filepath.Join(root, "d"), Runtime: filepath.Join(root, "r")},
		Providers: provider.Names(),
		CheckSyncDir: func(p string) error {
			if p == fuse || strings.HasPrefix(p, fuse+string(filepath.Separator)) {
				return errors.New("a FUSE mount")
			}
			return nil
		},
	}
	for _, d := range []string{env.Dirs.Home, env.Dirs.Config, fuse} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfgPath := filepath.Join(env.Dirs.Config, "config.toml")
	const orig = "[daemon]\nnotifications = true\n"
	if err := os.WriteFile(cfgPath, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	cl, _ := onboardingBackend(t, env, cfgPath, &daemonBackend{})
	missingParent := filepath.Join(root, "nope", "deeper")
	for name, local := range map[string]string{
		"inside a FUSE mount": filepath.Join(fuse, "sub"),
		"the home directory":  env.Dirs.Home,
		"parent missing":      missingParent,
		"empty":               "",
	} {
		_, err := cl.AddPair(api.AddPairRequest{Name: "x", Local: local, RemotePath: "CF"})
		if !errors.Is(err, api.ErrBadRequest) {
			t.Errorf("%s: err = %v, want bad_request", name, err)
		}
	}
	if b, _ := os.ReadFile(cfgPath); string(b) != orig {
		t.Errorf("the config file changed: %q", b)
	}
	for _, p := range []string{missingParent, filepath.Join(fuse, "sub")} {
		if _, err := os.Lstat(p); err == nil {
			t.Errorf("%s was created", p)
		}
	}
}

// TestLoginThroughAPI: the 2FA question travels through the API; the password
// reaches only the stdin of "rclone obscure -" and is never echoed.
func TestLoginThroughAPI(t *testing.T) {
	dir := t.TempDir()
	fake := fake2FA(t, dir)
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
	statePath := filepath.Join(root, "t.json")
	d.pair = config.Pair{Name: "t", Provider: "icloud", Remote: "cf-t", OwnRemote: true}
	d.sw = &stateWriter{log: slog.Default(), path: statePath, name: "t", w: w, logged: map[string]bool{}}
	cl, a := onboardingBackend(t, env, filepath.Join(root, "config.toml"), &daemonBackend{ds: []*pairDaemon{d}})
	rcloneConf := filepath.Join(root, "own-rclone.conf")
	a.runner = &rclonecmd.Runner{RclonePath: fake}
	a.setup.cfg = &config.Config{Daemon: config.Daemon{OwnConfig: true, RcloneConfig: rcloneConf}}

	const password = "s3cret-pw-Z9"
	const obscured = "OBSCURED-xyz"
	st, err := cl.LoginStart("t", api.LoginStartRequest{AppleID: "me@example.com", Password: password})
	if err != nil || st.Done || st.State != "S1" || st.Question == nil || st.Question.Help != "Enter the 2FA code" {
		t.Fatalf("start: %+v %v", st, err)
	}
	st2, err := cl.LoginContinue("t", api.LoginContinueRequest{State: st.State, Answer: "123456"})
	if err != nil || !st2.Done {
		t.Fatalf("continue: %+v %v", st2, err)
	}
	for _, v := range []any{st, st2} {
		b, _ := json.Marshal(v)
		if strings.Contains(string(b), password) || strings.Contains(string(b), obscured) {
			t.Errorf("an answer echoes the password: %s", b)
		}
	}
	calls, _ := os.ReadFile(filepath.Join(dir, "calls.log"))
	env2, _ := os.ReadFile(filepath.Join(dir, "env.txt"))
	if in, _ := os.ReadFile(filepath.Join(dir, "stdin.txt")); string(in) != password {
		t.Fatalf("obscure got stdin %q", in)
	}
	for _, bad := range []string{password, obscured} {
		if strings.Contains(string(calls), bad) || strings.Contains(string(env2), bad) {
			t.Errorf("%q appears in an argv or environment of rclone:\n%s", bad, calls)
		}
	}
	if s, err := readState(statePath); err != nil || s.AuthOKAt.IsZero() {
		t.Errorf("auth_ok_at not recorded: %+v %v", s, err)
	}
	if b, _ := os.ReadFile(rcloneConf); strings.Contains(string(b), password) || !strings.Contains(string(b), obscured) {
		t.Errorf("own config:\n%s", b)
	}
}

// TestLinkThroughAPI: preview, a wrong token is refused (409, nothing
// changed), the right token links; the running pair then syncs, no restart.
func TestLinkThroughAPI(t *testing.T) {
	e := newTestEnv(t)
	e.needRclone(t)
	e.put(t, e.local, "a.txt", "aaa")
	e.put(t, filepath.Join(e.remote, "CF"), "c.txt", "ccc")
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}

	pv, err := cl.LinkPreview("t")
	if err != nil || pv.Token == "" || pv.UploadCount != 1 || pv.DownloadCount != 1 || pv.Uploads[0] != "a.txt" {
		t.Fatalf("preview: %+v %v", pv, err)
	}
	if _, err := cl.LinkApply("t", "wrong-token"); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("wrong token: %v", err)
	}
	if p, _ := cl.Pair("t"); p.Linked {
		t.Fatal("linked after a refused apply")
	}
	if _, err := os.Stat(e.statePath()); err == nil {
		if st, _ := readState(e.statePath()); st.Linked {
			t.Fatal("the state file says linked after a refused apply")
		}
	}
	if b, _ := os.ReadFile(filepath.Join(e.local, "a.txt")); string(b) != "aaa" {
		t.Fatalf("local file changed: %q", b)
	}

	p, err := cl.LinkApply("t", pv.Token)
	if err != nil || !p.Linked {
		t.Fatalf("apply: %+v %v", p, err)
	}
	if st, err := readState(e.statePath()); err != nil || !st.Linked || st.AuthOKAt.IsZero() {
		t.Fatalf("state: %+v %v", st, err)
	}
	waitCond(t, "the pair to be idle", func() bool { p, _ := cl.Pair("t"); return p.State == "idle" })
	e.put(t, e.local, "new.txt", "after the link")
	waitCond(t, "the new file in the remote", func() bool {
		b, err := os.ReadFile(filepath.Join(e.remote, "CF", "new.txt"))
		return err == nil && string(b) == "after the link"
	})
	if _, err := cl.LinkApply("t", pv.Token); !errors.Is(err, api.ErrConflict) {
		t.Errorf("apply on a linked pair: %v", err)
	}
}
