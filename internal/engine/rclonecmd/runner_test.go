package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestArgsGolden(t *testing.T) {
	req := engine.Request{Local: "/l", Dest: "icloud:CloudFerry", WorkDir: "/w", FiltersFile: "/f", MaxDeletePercent: 25}
	want := strings.Fields(`bisync /l icloud:CloudFerry --workdir /w --conflict-resolve newer --conflict-loser num
--conflict-suffix conflict --suffix-keep-extension --max-delete 25 --check-access --check-filename .cloudferry-marker
--backup-dir1 /t --resilient --recover --create-empty-src-dirs --compare size,modtime --filters-file /f
--use-json-log -v --stats 1s`)
	if got := Args(req, "/t", ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("args\n got %v\nwant %v", got, want)
	}
	req.ForceDeletes = true
	got := Args(req, "/t", "/c.conf")
	if !reflect.DeepEqual(got, append(want, "--config", "/c.conf", "--force")) {
		t.Fatalf("args with config+force: %v", got)
	}
}

func TestArgsForbiddenAndForceConfig(t *testing.T) {
	forbidden := []string{"--resync", "--files-from", "--include", "--exclude", "--max-age", "--min-size",
		"--ignore-case-sync", "--copy-links", "-L", "--links", "--check-sync=false", "--dry-run", "--max-lock", "--one-file-system"}
	for _, force := range []bool{false, true} {
		for _, cfg := range []string{"", "/c"} {
			a := Args(engine.Request{Local: "/l", Dest: "/d", WorkDir: "/w", FiltersFile: "/f", MaxDeletePercent: 50, ForceDeletes: force}, "/t", cfg)
			for _, f := range forbidden {
				if slices.Contains(a, f) {
					t.Errorf("forbidden flag %s present", f)
				}
			}
			if slices.Contains(a, "--force") != force {
				t.Errorf("--force presence = %v, want %v", slices.Contains(a, "--force"), force)
			}
			if slices.Contains(a, "--config") != (cfg != "") {
				t.Errorf("--config presence wrong for %q", cfg)
			}
		}
	}
}

func TestEnvScrubbing(t *testing.T) {
	t.Setenv("RCLONE_FORCE", "true")
	t.Setenv("RCLONE_MAX_DELETE", "100")
	t.Setenv("SECRET_OTHER", "x")
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	t.Setenv("TZ", "UTC")
	t.Setenv("HTTPS_PROXY", "http://p:1")
	t.Setenv("no_proxy", "localhost")
	t.Setenv("SSL_CERT_FILE", "/ca.pem")
	e := newFake(t, scenario{})
	e.sync(context.Background())
	_, env := e.dumped()
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "RCLONE_") || name == "SECRET_OTHER" {
			t.Errorf("child sees %s", kv)
		}
	}
	if !slices.Contains(env, "XDG_CONFIG_HOME=/xdg") || !slices.Contains(env, "TZ=UTC") {
		t.Errorf("XDG/TZ not passed: %v", env)
	}
	for _, kv := range []string{"HTTPS_PROXY=http://p:1", "no_proxy=localhost", "SSL_CERT_FILE=/ca.pem"} {
		if !slices.Contains(env, kv) {
			t.Errorf("%s not passed: %v", kv, env)
		}
	}
}

func TestValidation(t *testing.T) {
	e := newFake(t, scenario{})
	cases := map[string]func(r *Runner, q *engine.Request){
		"relative rclone":      func(r *Runner, q *engine.Request) { r.RclonePath = "rclone" },
		"relative config":      func(r *Runner, q *engine.Request) { r.RcloneConfig = "x.conf" },
		"relative local":       func(r *Runner, q *engine.Request) { q.Local = "rel" },
		"missing local":        func(r *Runner, q *engine.Request) { q.Local = filepath.Join(q.Local, "nope") },
		"relative filters":     func(r *Runner, q *engine.Request) { q.FiltersFile = "filters" },
		"missing filters":      func(r *Runner, q *engine.Request) { q.FiltersFile = filepath.Join(q.WorkDir, "nofilters") },
		"percent 0":            func(r *Runner, q *engine.Request) { q.MaxDeletePercent = 0 },
		"percent 100":          func(r *Runner, q *engine.Request) { q.MaxDeletePercent = 100 },
		"relative dest":        func(r *Runner, q *engine.Request) { q.Dest = "rel/dir" },
		"dest looks like flag": func(r *Runner, q *engine.Request) { q.Dest = "--resync:x" },
	}
	for name, mod := range cases {
		t.Run(name, func(t *testing.T) {
			r := &Runner{RclonePath: e.runner.RclonePath, RcloneConfig: e.runner.RcloneConfig,
				InnerMounts: e.runner.InnerMounts, StopTimeout: e.runner.StopTimeout}
			q := e.req
			mod(r, &q)
			if _, err := r.Sync(context.Background(), q); err == nil {
				t.Fatal("expected error")
			}
			if _, err := os.Stat(e.dump); err == nil {
				t.Fatal("rclone was started")
			}
		})
	}
}

func TestInnerMount(t *testing.T) {
	e := newFake(t, scenario{})
	e.runner.InnerMounts = func(string) ([]string, error) { return []string{"/a/m1", "/a/m2"}, nil }
	_, err := e.runner.Sync(context.Background(), e.req)
	var im *engine.InnerMountError
	if !errors.Is(err, engine.ErrInnerMount) || !errors.As(err, &im) || len(im.Mounts) != 2 || !strings.Contains(err.Error(), "/a/m2") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(e.dump); err == nil {
		t.Fatal("rclone was started")
	}
	e.runner.InnerMounts = func(string) ([]string, error) { return nil, nil }
	e.sync(context.Background())
}

func TestTrashOverlapViaSymlink(t *testing.T) {
	e := newFake(t, scenario{})
	// TrashRoot is a symlink into the local folder.
	inside := filepath.Join(e.req.Local, "trash")
	os.Mkdir(inside, 0o700)
	link := filepath.Join(filepath.Dir(e.req.Local), "tlink")
	if err := os.Symlink(inside, link); err != nil {
		t.Fatal(err)
	}
	e.req.TrashRoot = link
	if _, err := e.runner.Sync(context.Background(), e.req); err == nil || !strings.Contains(err.Error(), "overlaps") {
		t.Fatalf("err = %v", err)
	}
	if ents, _ := os.ReadDir(inside); len(ents) != 0 {
		t.Fatalf("overlap dir not cleaned up: %v", ents)
	}
}

func TestTrashDirs(t *testing.T) {
	e := newFake(t, scenario{})
	r1 := e.sync(context.Background())
	if _, err := os.Stat(r1.TrashDir); err == nil {
		t.Fatal("empty trash dir was kept")
	}
	if !strings.HasPrefix(r1.TrashDir, e.trashRt) {
		t.Fatalf("trash dir %q outside root", r1.TrashDir)
	}
	// A pre-existing dir with the next number must not be reused: fill the first names.
	var seen = map[string]bool{}
	for i := 0; i < 3; i++ {
		d, err := makeTrashDir(e.trashRt, e.req.Local)
		if err != nil {
			t.Fatal(err)
		}
		if seen[d] {
			t.Fatalf("dir %s reused", d)
		}
		seen[d] = true // kept (empty but not removed here) so the next call must pick another
	}
	// Non-empty trash dir is kept by Sync.
	e.runner.RclonePath = writeTrashWriter(t, e)
	r2 := e.sync(context.Background())
	if _, err := os.Stat(filepath.Join(r2.TrashDir, "f")); err != nil {
		t.Fatalf("non-empty trash dir removed: %v", err)
	}
	if seen[r2.TrashDir] || r2.TrashDir == r1.TrashDir {
		t.Fatal("trash dir reused")
	}
}

// writeTrashWriter makes a fake rclone that puts a file into its --backup-dir1.
func writeTrashWriter(t *testing.T, e *fakeEnv) string {
	p := filepath.Join(t.TempDir(), "rclone")
	script := "#!/bin/sh\nwhile [ $# -gt 0 ]; do if [ \"$1\" = --backup-dir1 ]; then echo x > \"$2/f\"; fi; shift; done\n"
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCancelGraceful(t *testing.T) {
	e := newFake(t, scenario{SleepMs: 30000})
	e.runner.StopTimeout = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	go func() { e.waitReady(); cancel() }()
	start := time.Now()
	res := e.sync(ctx)
	if res.Outcome != engine.Retryable || time.Since(start) > 3*time.Second {
		t.Fatalf("%v after %v", res, time.Since(start))
	}
	// A graceful exit code (143) is also Retryable.
	e = newFake(t, scenario{SleepMs: 30000, TermExit: 143})
	ctx, cancel = context.WithCancel(context.Background())
	go func() { e.waitReady(); cancel() }()
	if res := e.sync(ctx); res.Outcome != engine.Retryable || res.ExitCode != 143 {
		t.Fatalf("%+v", res)
	}
}

func TestCancelKill(t *testing.T) {
	e := newFake(t, scenario{SleepMs: 30000, IgnoreTerm: true})
	e.runner.StopTimeout = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	go func() { e.waitReady(); cancel() }()
	start := time.Now()
	res := e.sync(ctx)
	if res.Outcome != engine.Retryable || time.Since(start) > 5*time.Second {
		t.Fatalf("%v after %v", res, time.Since(start))
	}
}

func TestWriteFilters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "filters.txt")
	if err := WriteFilters(p, []string{"*.tmp", ".cloudferry-*"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if want := "+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n- .cloudferry-*\n- .cloudferry-*/**\n"; string(b) != want {
		t.Fatalf("content %q", b)
	}
	old := time.Now().Add(-time.Hour)
	os.Chtimes(p, old, old)
	if err := WriteFilters(p, []string{"*.tmp", ".cloudferry-*"}); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(p); !fi.ModTime().Equal(old) {
		t.Fatal("file rewritten although identical")
	}
	if err := WriteFilters(p, []string{"*.tmp"}); err != nil {
		t.Fatal(err)
	}
	if b, _ = os.ReadFile(p); string(b) != "+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n" {
		t.Fatalf("change not written: %q", b)
	}
	if ents, _ := os.ReadDir(filepath.Dir(p)); len(ents) != 1 {
		t.Fatalf("temp files left: %v", ents)
	}
	if err := WriteFilters(p, []string{""}); err == nil {
		t.Fatal("empty pattern accepted")
	}
}

func TestWriteFiltersRejects(t *testing.T) {
	for _, p := range []string{"", "a\x00b", "a\tb", "a/b", `a\b`, "a**", "{x}", "+x", "-x", "#x", "!x", " x"} {
		f := filepath.Join(t.TempDir(), "f")
		if err := WriteFilters(f, []string{"ok", p}); err == nil {
			t.Errorf("pattern %q accepted", p)
		}
		if _, err := os.Stat(f); err == nil {
			t.Errorf("file written for %q", p)
		}
	}
	if err := WriteFilters(filepath.Join(t.TempDir(), "f"), []string{"*.tmp", ".cloudferry-*", "a b"}); err != nil {
		t.Fatal(err)
	}
}
