package rclonecmd

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// realEnv is the ONLY way tests run the real rclone binary. Safety: the
// machine may have real remotes, so rclone only ever sees two local
// directories under t.TempDir(), a private EMPTY config passed with --config,
// and a scrubbed environment. Remote names with a colon are refused, and
// `rclone listremotes` must print nothing or the test fails.
type realEnv struct {
	t                                   *testing.T
	rclone, cfg                         string
	local, remote, work, trash, filters string
	runner                              *Runner
	keepBoth                            bool // Request.KeepBoth for sync()
}

var ignoreList = []string{".cloudferry-*", "*.partial", "*.tmp"}

func newReal(t *testing.T) *realEnv {
	t.Helper()
	bin, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone not installed")
	}
	base := t.TempDir()
	// Scrub the process environment for this test (restored by t.Setenv).
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(base, "data"))
	for _, v := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"} { // Windows
		t.Setenv(v, filepath.Join(base, "profile"))
	}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "RCLONE_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	e := &realEnv{t: t, rclone: bin, cfg: filepath.Join(base, "rc.conf"),
		local: filepath.Join(base, "l"), remote: filepath.Join(base, "r"), work: filepath.Join(base, "w"),
		trash: filepath.Join(base, "t"), filters: filepath.Join(base, "f.txt")}
	for _, d := range []string{e.local, e.remote, os.Getenv("HOME")} {
		os.MkdirAll(d, 0o700)
	}
	if err := os.WriteFile(e.cfg, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := e.raw("listremotes")
	if err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("SAFETY: listremotes must print nothing (err %v): %q", err, out)
	}
	if err := WriteFilters(e.filters, ignoreList); err != nil {
		t.Fatal(err)
	}
	e.runner = &Runner{RclonePath: e.rclone, RcloneConfig: e.cfg, StopTimeout: 10 * time.Second}
	return e
}

// raw runs the real rclone with the private config and the scrubbed env.
func (e *realEnv) raw(args ...string) (string, error) {
	e.t.Helper()
	for _, a := range args {
		if !strings.HasPrefix(a, "-") && strings.Contains(a, ":") && !filepath.IsAbs(a) { // a drive letter is not a remote
			e.t.Fatalf("SAFETY: refusing remote-looking argument %q", a)
		}
	}
	cmd := exec.Command(e.rclone, append([]string{"--config", e.cfg}, args...)...)
	cmd.Env = buildEnv(os.Environ())
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.String(), err
}

func (e *realEnv) write(side, rel, content string) {
	e.t.Helper()
	p := filepath.Join(side, rel)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func (e *realEnv) read(side, rel string) string {
	b, _ := os.ReadFile(filepath.Join(side, rel))
	return string(b)
}

func (e *realEnv) exists(side, rel string) bool {
	_, err := os.Lstat(filepath.Join(side, rel))
	return err == nil
}

// link does what the (later) link command does, by hand: marker on both
// sides with equal mtimes, then bisync --resync.
func (e *realEnv) link() {
	e.t.Helper()
	mt := time.Now().Add(-time.Hour).Truncate(time.Second)
	for _, s := range []string{e.local, e.remote} {
		e.write(s, MarkerName, "m")
		os.Chtimes(filepath.Join(s, MarkerName), mt, mt)
	}
	os.MkdirAll(e.work, 0o700)
	out, err := e.raw("bisync", e.local, e.remote, "--resync", "--check-access", "--check-filename", MarkerName,
		"--filters-file", e.filters, "--create-empty-src-dirs", "--compare", "size,modtime", "--workdir", e.work)
	if err != nil {
		e.t.Fatalf("manual resync failed: %v\n%s", err, out)
	}
}

func (e *realEnv) req(force bool) engine.Request {
	return engine.Request{Local: e.local, Dest: e.remote, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters,
		MaxDeletePercent: 25, ForceDeletes: force, KeepBoth: e.keepBoth}
}

func (e *realEnv) sync(force bool) engine.Result {
	e.t.Helper()
	if !filepath.IsAbs(e.remote) {
		e.t.Fatal("SAFETY: dest must be a local absolute path")
	}
	res, err := e.runner.Sync(context.Background(), e.req(force))
	if err != nil {
		e.t.Fatalf("Sync: %v", err)
	}
	return res
}

func (e *realEnv) want(res engine.Result, o engine.Outcome) {
	e.t.Helper()
	if res.Outcome != o {
		e.t.Fatalf("outcome %v (exit %d, %s), want %v; errors: %q", res.Outcome, res.ExitCode, res.Message, o, res.Errors)
	}
}

func TestRealNotLinked(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "a.txt", "a")
	e.write(e.local, MarkerName, "m")
	e.write(e.remote, MarkerName, "m")
	// A never-linked pair with a fresh filters file fails on the missing
	// filters md5 first (observed on rclone 1.75.2), so it is NeedsRelink.
	e.want(e.sync(false), engine.NeedsRelink)
	// With the md5 present but the listings gone, rclone says "cannot find
	// prior Path1 or Path2 listings": NotLinked.
	e.link()
	lsts, _ := filepath.Glob(filepath.Join(e.work, "*.lst"))
	if len(lsts) == 0 {
		t.Fatal("no listings in workdir")
	}
	for _, f := range lsts {
		os.Remove(f)
	}
	e.want(e.sync(false), engine.NotLinked)
}

func TestRealCopyAndSafetyHelper(t *testing.T) {
	e := newReal(t)
	e.link()
	e.write(e.local, "new.txt", "hello")
	res := e.sync(false)
	e.want(res, engine.OK)
	if e.read(e.remote, "new.txt") != "hello" || res.Copied != 1 {
		t.Fatalf("copied=%d remote=%q", res.Copied, e.read(e.remote, "new.txt"))
	}
	if _, err := os.Stat(res.TrashDir); err == nil {
		t.Fatal("empty trash dir kept")
	}
}

func TestRealRemoteDeleteGoesToTrash(t *testing.T) {
	e := newReal(t)
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		e.write(e.local, n+".txt", n)
	}
	e.link()
	os.Remove(filepath.Join(e.remote, "a.txt"))
	res := e.sync(false)
	e.want(res, engine.OK)
	if e.exists(e.local, "a.txt") {
		t.Fatal("a.txt still local")
	}
	if e.read(res.TrashDir, "a.txt") != "a" {
		t.Fatalf("not in trash dir %s", res.TrashDir)
	}
	if res.Deleted < 1 {
		t.Errorf("Deleted = %d", res.Deleted)
	}
}

func TestRealConflict(t *testing.T) {
	e := newReal(t)
	e.keepBoth = true // conflicts = "keep-both": the loser stays next to the winner (D-051)
	e.write(e.local, "doc.txt", "base")
	e.link()
	e.write(e.local, "doc.txt", "local edit")
	e.write(e.remote, "doc.txt", "remote edit!")
	future := time.Now().Add(time.Minute)
	os.Chtimes(filepath.Join(e.remote, "doc.txt"), future, future)
	res := e.sync(false)
	e.want(res, engine.OK)
	for _, side := range []string{e.local, e.remote} {
		if !e.exists(side, "doc.conflict1.txt") {
			t.Fatalf("no conflict copy in %s", side)
		}
	}
	if len(res.Conflicts) == 0 || res.Renamed == 0 {
		t.Fatalf("Conflicts %v Renamed %d", res.Conflicts, res.Renamed)
	}
}

func TestRealDeleteGuard(t *testing.T) {
	e := newReal(t)
	names := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	for _, n := range names {
		e.write(e.local, n+".txt", n)
	}
	e.link()
	for _, n := range names[:6] {
		os.Remove(filepath.Join(e.remote, n+".txt"))
	}
	res := e.sync(false)
	e.want(res, engine.DeleteGuard)
	if len(res.WouldDelete) != 6 || res.WouldDelete[0] != "a.txt" {
		t.Fatalf("WouldDelete = %v, want the 6 removed files", res.WouldDelete)
	}
	for _, n := range names {
		if !e.exists(e.local, n+".txt") {
			t.Fatalf("%s deleted by an aborted run", n)
		}
	}
	res = e.sync(true)
	e.want(res, engine.OK)
	if e.exists(e.local, "a.txt") || !e.exists(e.local, "j.txt") {
		t.Fatal("forced run did not delete exactly the removed files")
	}
}

func TestRealMarkerMissing(t *testing.T) {
	e := newReal(t)
	for _, n := range []string{"a", "b", "c", "d"} {
		e.write(e.local, n+".txt", n)
	}
	e.link()
	os.Remove(filepath.Join(e.remote, MarkerName))
	e.want(e.sync(false), engine.AccessCheckFailed)
	for _, n := range []string{"a", "b", "c", "d"} {
		if !e.exists(e.local, n+".txt") || !e.exists(e.remote, n+".txt") {
			t.Fatalf("%s lost", n)
		}
	}
	// Local side: marker removed locally.
	os.WriteFile(filepath.Join(e.remote, MarkerName), []byte("m"), 0o644)
	os.Remove(filepath.Join(e.local, MarkerName))
	e.want(e.sync(false), engine.AccessCheckFailed)
}

func TestRealEmptySide(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "a.txt", "a")
	e.link()
	os.RemoveAll(e.remote)
	e.want(e.sync(false), engine.AccessCheckFailed)
	if !e.exists(e.local, "a.txt") {
		t.Fatal("local file lost")
	}
}

// Question (i): --check-access needs the marker to pass the filters. Without
// the leading "+ .cloudferry-marker" line the ignore pattern ".cloudferry-*"
// hides it and every run fails with "Access test failed: ... count 0"
// (observed on rclone 1.75.2). WriteFilters therefore always emits that line
// first, and this test pins it.
func TestRealMarkerVsFilters(t *testing.T) {
	e := newReal(t)
	e.write(e.local, "a.txt", "a")
	e.link() // ignore list contains .cloudferry-*
	e.write(e.local, "b.txt", "b")
	res := e.sync(false)
	t.Logf("with '- .cloudferry-*': outcome=%v exit=%d msg=%s errors=%q", res.Outcome, res.ExitCode, res.Message, res.Errors)
	if res.Outcome != engine.OK {
		t.Errorf("(i) excluded marker breaks --check-access: %v", res.Outcome)
	}
	if res.Copied != 1 {
		t.Errorf("marker or other files copied: %d", res.Copied)
	}
	// Control: an exclusion that hides the marker breaks the access check.
	if err := os.WriteFile(e.filters, []byte("- .cloudferry-*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := e.raw("bisync", e.local, e.remote, "--check-access", "--check-filename", MarkerName,
		"--filters-file", e.filters, "--workdir", filepath.Join(filepath.Dir(e.work), "w2"), "--resync"); err == nil {
		t.Errorf("control: expected access failure without the + line: %s", out)
	}
}

// The rules that leave the shortcuts of Windows out match their names, quoted,
// at the top of the folder in any capitals, and nothing else.
func TestRealShortcutRules(t *testing.T) {
	e := newReal(t)
	left := []string{"Musik (alt).v1 [x]/f", "mes VIDÉOS/f", "a+b {c}/f", "end}/f", "$^ x/f", "Mes images/deep/f"}
	kept := []string{"Musik (alt)xv1 [x]/f", "Musik alt.v1 [x]/f", "Musik (alt).v1 x/f", "Mes vide\u0301os/f", "Mes videos/f",
		"ab {c}/f", "aab {c}/f", "end}x/f", "sub/Mes images/f", "x$ x/f", "Mes imagesx/f"}
	fdir := t.TempDir()
	src := filepath.Join(fdir, "s")
	for _, f := range append(slices.Clone(left), kept...) {
		e.write(src, f, "x")
	}
	content, err := FiltersContent(nil)
	if err != nil {
		t.Fatal(err)
	}
	ff := filepath.Join(fdir, "filters")
	names := []string{"Musik (alt).v1 [x]", "Mes vidéos", "a+b {c}", "end}", "$^ x", "Mes images"}
	if err := os.WriteFile(ff, engine.SetShortcutRules(content, names), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := e.raw("lsf", "-R", "--files-only", "--filter-from", ff, src)
	if err != nil {
		t.Fatalf("lsf: %v %s", err, out)
	}
	got := strings.Split(strings.TrimSpace(out), "\n")
	slices.Sort(got)
	slices.Sort(kept)
	if !slices.Equal(got, kept) {
		t.Errorf("kept %q, want %q", got, kept)
	}
}

// Question (ii): rclone's two filter lines versus path.Match on a path element.
func TestRealFilterSemantics(t *testing.T) {
	e := newReal(t)
	patterns := []string{"*.tmp", ".~lock.*", "~$*", "[!x]*.bak", "?.log"}
	names := []string{"a.tmp", "x.tmp", ".tmp", ".~lock.f.odt#", "~$doc.docx", "a~$b", "ab.bak", "xb.bak", "x.bak", ".bak",
		"a.log", "ab.log", "..log", "file.txt", "tmp", "dir.tmp", "sub.tmp.txt"}
	dirs := []string{"d.tmp", "~$d", "ok", "q.log", ".~lock.d", "xz.bak", "yz.bak"}
	for _, p := range patterns {
		var files []string
		for _, n := range names {
			files = append(files, n)
		}
		for _, d := range dirs {
			files = append(files, d+"/inner.txt", "top/"+d+"/inner.txt", "top/"+d+"/deep/f")
		}
		for _, n := range names {
			files = append(files, "ign/"+n)
		}
		// Expected by path.Match on any element of the path, for the pattern and
		// for those the system adds to every filters file.
		ex := map[string]bool{}
		for _, q := range append([]string{p}, systemIgnores...) {
			for _, f := range files {
				for _, el := range strings.Split(f, "/") {
					if ok, _ := path.Match(q, el); ok {
						ex[f] = true
					}
				}
			}
		}
		fdir := t.TempDir()
		src := filepath.Join(fdir, "s")
		for _, f := range files {
			e.write(src, f, "x")
		}
		ff := filepath.Join(fdir, "filters")
		if err := WriteFilters(ff, []string{p}); err != nil {
			t.Fatal(err)
		}
		out, err := e.raw("lsf", "-R", "--files-only", "--filter-from", ff, src)
		if err != nil {
			t.Fatalf("lsf: %v %s", err, out)
		}
		got := map[string]bool{}
		for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
			got[l] = true
		}
		nEx, nGot := 0, 0
		for _, f := range files {
			if ex[f] {
				nEx++
			}
			if !got[f] {
				nGot++
			}
		}
		t.Logf("pattern %q: %d of %d paths excluded by rclone, %d by path.Match", p, nGot, len(files), nEx)
		for _, f := range files {
			if excluded := !got[f]; excluded != ex[f] {
				t.Errorf("pattern %q file %q: rclone excluded=%v path.Match=%v", p, f, excluded, ex[f])
			}
		}
	}
}
