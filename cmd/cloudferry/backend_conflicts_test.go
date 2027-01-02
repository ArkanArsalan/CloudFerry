package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/history"
	"github.com/ArkanArsalan/CloudFerry/internal/ipc"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// conflictRig is a pair folder and trash in temp dirs.
func conflictRig(t *testing.T) (b *daemonBackend, local, trashRoot string) {
	t.Helper()
	root := t.TempDir()
	local, trashRoot = filepath.Join(root, "local"), filepath.Join(root, "trash")
	if err := os.MkdirAll(filepath.Join(local, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, _ := stubDaemon(t, "p", engine.Result{Outcome: engine.OK})
	d.pair = config.Pair{Name: "p", Local: local}
	d.trashRoot = trashRoot
	b = &daemonBackend{ds: []*pairDaemon{d}, check: func(config.Pair) (string, []string) { return local, nil }}
	return b, local, trashRoot
}

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveConflictKeepOriginalAndCopy(t *testing.T) {
	b, local, trashRoot := conflictRig(t)
	orig, cp := filepath.Join(local, "docs", "a.txt"), filepath.Join(local, "docs", "a.conflict1.txt")
	write(t, orig, "mine")
	write(t, cp, "theirs")
	req := api.ResolveRequest{Pair: "p", Path: "docs/a.txt", Copy: "docs/a.conflict1.txt", Keep: api.KeepOriginal}
	if err := b.ResolveConflict(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(orig); string(got) != "mine" {
		t.Errorf("original = %q", got)
	}
	if _, err := os.Lstat(cp); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the copy is still there: %v", err)
	}
	items, err := trash.Trash{Root: trashRoot}.List()
	if err != nil || len(items) != 1 || items[0].Path != "docs/a.conflict1.txt" {
		t.Fatalf("trash = %+v, %v", items, err)
	}
	if got, _ := os.ReadFile(filepath.Join(trashRoot, items[0].RunID, "docs", "a.conflict1.txt")); string(got) != "theirs" {
		t.Errorf("trashed copy = %q", got)
	}

	// keep the copy: the original goes to a NEW run dir, the copy takes its name.
	write(t, cp, "theirs")
	req.Keep = api.KeepCopy
	if err := b.ResolveConflict(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(orig); string(got) != "theirs" {
		t.Errorf("original name now holds %q, want the copy's content", got)
	}
	if _, err := os.Lstat(cp); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the copy name still exists: %v", err)
	}
	items, _ = trash.Trash{Root: trashRoot}.List()
	runs := map[string]string{}
	for _, it := range items {
		runs[it.Path] = it.RunID
	}
	if len(items) != 2 || runs["docs/a.txt"] == "" || runs["docs/a.txt"] == runs["docs/a.conflict1.txt"] {
		t.Fatalf("trash = %+v, want both discarded files in separate runs", items)
	}
	if got, _ := os.ReadFile(filepath.Join(trashRoot, runs["docs/a.txt"], "docs", "a.txt")); string(got) != "mine" {
		t.Errorf("trashed original = %q", got)
	}

	// keep both: nothing changes on disk, and the conflict is no longer listed.
	hist, err := history.Open(filepath.Join(t.TempDir(), "h.db"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer hist.Close()
	b.hist = hist
	write(t, cp, "again")
	hist.Add(history.Entry{Pair: "p", Kind: history.KindConflict, Path: "docs/a.txt", Message: "docs/a.conflict1.txt", Time: time.Now().Add(-time.Minute)})
	if cs, _ := b.Conflicts("p"); len(cs) != 1 || cs[0].CopySize != 5 || cs[0].OriginalSize != 6 {
		t.Fatalf("conflicts = %+v", cs)
	}
	req.Keep = api.KeepBoth
	if err := b.ResolveConflict(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if cs, _ := b.Conflicts("p"); len(cs) != 0 {
		t.Errorf("a conflict kept as both is still listed: %+v", cs)
	}
	if _, err := os.Lstat(cp); err != nil {
		t.Errorf("keep both changed the disk: %v", err)
	}
}

func TestResolveConflictRefusesBadInput(t *testing.T) {
	b, local, trashRoot := conflictRig(t)
	write(t, filepath.Join(local, "docs", "a.txt"), "mine")
	write(t, filepath.Join(local, "docs", "a.conflict1.txt"), "theirs")
	write(t, filepath.Join(local, "docs", "other.txt"), "x")
	outside := filepath.Join(filepath.Dir(local), "outside")
	os.MkdirAll(outside, 0o755)
	write(t, filepath.Join(outside, "b.txt"), "secret")
	write(t, filepath.Join(outside, "b.conflict1.txt"), "secret2")
	if err := os.Symlink(outside, filepath.Join(local, "link")); err != nil {
		t.Skip("no symlinks:", err)
	}

	sock := filepath.Join(t.TempDir(), "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { ipc.ServeListener(ctx, ln, b); close(done) }()
	defer func() { cancel(); <-done }()
	cl := &api.Client{SocketPath: sock}

	for name, r := range map[string]api.ResolveRequest{
		"dotdot":       {Path: "../outside/b.txt", Copy: "../outside/b.conflict1.txt"},
		"dotdot inner": {Path: "docs/../docs/a.txt", Copy: "docs/a.conflict1.txt"},
		"absolute":     {Path: filepath.Join(local, "docs", "a.txt"), Copy: filepath.Join(local, "docs", "a.conflict1.txt")},
		"symlink dir":  {Path: "link/b.txt", Copy: "link/b.conflict1.txt"},
		"not a copy":   {Path: "docs/a.txt", Copy: "docs/other.txt"},
		"wrong stem":   {Path: "docs/a.txt", Copy: "docs/b.conflict1.txt"},
		"no number":    {Path: "docs/a.txt", Copy: "docs/a.conflict.txt"},
	} {
		for _, keep := range []string{api.KeepOriginal, api.KeepCopy} {
			r.Pair, r.Keep = "p", keep
			err := cl.ResolveConflict(r)
			var ae *api.APIError
			if !errors.As(err, &ae) || ae.HTTPStatus != 400 {
				t.Errorf("%s/%s: err = %v, want HTTP 400", name, keep, err)
			}
		}
	}
	for p, want := range map[string]string{
		filepath.Join(local, "docs", "a.txt"):           "mine",
		filepath.Join(local, "docs", "a.conflict1.txt"): "theirs",
		filepath.Join(outside, "b.txt"):                 "secret",
		filepath.Join(outside, "b.conflict1.txt"):       "secret2",
	} {
		if got, err := os.ReadFile(p); err != nil || string(got) != want {
			t.Errorf("%s = %q, %v; want %q untouched", p, got, err, want)
		}
	}
	if items, _ := (trash.Trash{Root: trashRoot}).List(); len(items) != 0 {
		t.Errorf("a refused request put files in the trash: %+v", items)
	}
}

func TestConfigEndpointMatchesAndHasNoSecrets(t *testing.T) {
	root := t.TempDir()
	env := config.Env{
		Dirs:         config.Dirs{Home: root + "/home", Config: root + "/cfg", State: root + "/state", Data: root + "/data", Runtime: root + "/run"},
		Providers:    []string{"icloud"},
		CheckSyncDir: func(string) error { return nil },
	}
	// An absolute path of Windows has a drive.
	abs := func(p string) string { return onWindows(p, "C:"+p) }
	cfg, err := config.Parse([]byte(strings.NewReplacer("/home/x", abs("/home/x"), "/data", abs("/data")).Replace(`
[daemon]
notifications = false
rclone_config = "/home/x/secret-rclone.conf"
[[pair]]
name = "a"
local = "/data/a"
provider = "icloud"
remote = "icloud"
remote_path = "Docs"
debounce = "3s"
max_delete_percent = 10
trash_retention = "forever"
ignore = ["*.bak"]
[[pair]]
name = "b"
local = "/data/b"
provider = "icloud"
remote = "icloud"
remote_path = "Other"
trash_retention = "7d"
`)), env)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal((&daemonBackend{cfg: cfg, path: "/c/config.toml"}).Config())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"password", "token", "secret", "pass", "credential"} {
		if strings.Contains(strings.ToLower(string(raw)), bad) {
			t.Errorf("the config answer mentions %q: %s", bad, raw)
		}
	}
	var got api.Config
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	a, b := got.Pairs[0], got.Pairs[1]
	if got.ConfigPath != "/c/config.toml" || got.Daemon.Notifications || got.Daemon.RcloneMode != "advanced" || len(got.Pairs) != 2 ||
		a.Name != "a" || a.Local != filepath.FromSlash(abs("/data/a")) || a.Remote != "icloud:Docs" || a.Provider != "icloud" || a.Debounce != 3 ||
		a.MaxWait != 60 || a.PollInterval != 120 || a.MaxDeletePercent != 10 || a.TrashRetention != "forever" ||
		a.Ignore[len(a.Ignore)-1] != "*.bak" || b.TrashRetention != "7d" || b.MaxDeletePercent != 25 {
		t.Errorf("config answer does not match the parsed config: %+v", got)
	}
}
