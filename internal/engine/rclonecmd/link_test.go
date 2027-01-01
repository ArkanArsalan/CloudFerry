package rclonecmd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// linkEnv is a realEnv whose "cloud" is a not-yet-existing subfolder.
func newLinkEnv(t *testing.T) (*realEnv, engine.LinkRequest) {
	e := newReal(t)
	e.remote = filepath.Join(e.remote, "cloud")
	e.write(e.local, "only-local.txt", "L")
	e.write(e.local, "same.txt", "same")
	e.write(e.local, "doc.txt", "local version")
	return e, engine.LinkRequest{Local: e.local, Dest: e.remote, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
}

// seedRemote runs after PreviewLink created the cloud folder.
func (e *realEnv) seedRemote() {
	e.write(e.remote, "only-remote.txt", "R")
	e.write(e.remote, "same.txt", "same")
	e.write(e.remote, "doc.txt", "cloud version!")
	// The tests expect a tie (both versions kept, D-051 c). Set it: on a slow
	// machine the two writes are more than quickModWindow apart.
	at := time.Now().Add(-time.Hour)
	for _, side := range []string{e.local, e.remote} {
		if err := os.Chtimes(filepath.Join(side, "doc.txt"), at, at); err != nil {
			e.t.Fatal(err)
		}
	}
}

// files lists every file under dir (slash paths).
func files(t *testing.T, dir string) []string {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(out)
	return out
}

// previewWithRemote previews once to create the cloud folder, adds the
// cloud-only files, and previews again.
func previewWithRemote(t *testing.T, e *realEnv, req engine.LinkRequest) engine.Preview {
	t.Helper()
	if _, err := e.runner.PreviewLink(context.Background(), req); err != nil {
		t.Fatalf("first preview: %v", err)
	}
	e.seedRemote()
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	return p
}

func TestLinkPreview(t *testing.T) {
	e, req := newLinkEnv(t)
	p0, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil || !p0.CreatedRemote {
		t.Fatalf("first preview: created=%v err=%v", p0.CreatedRemote, err)
	}
	e.seedRemote()
	before := files(t, e.local)
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if p.CreatedRemote {
		t.Error("cloud folder reported as created twice")
	}
	if !reflect.DeepEqual(p.OnlyLocal, []string{"only-local.txt"}) || !reflect.DeepEqual(p.OnlyRemote, []string{"only-remote.txt"}) ||
		!reflect.DeepEqual(p.Differ, []string{"doc.txt"}) || p.Same != 1 || p.SizeOnly {
		t.Fatalf("lists wrong: %+v", p)
	}
	if !reflect.DeepEqual(p.LocalRenames, map[string]string{"doc.txt": "doc.local-copy.txt"}) || p.Token == "" {
		t.Fatalf("renames/token wrong: %+v", p)
	}
	if !reflect.DeepEqual(before, files(t, e.local)) || e.read(e.local, "doc.txt") != "local version" || e.read(e.remote, "doc.txt") != "cloud version!" {
		t.Fatal("preview changed user files")
	}
	if !e.exists(e.remote, MarkerName) {
		t.Fatal("marker not copied to the cloud")
	}
}

func TestLinkApply(t *testing.T) {
	e, req := newLinkEnv(t)
	p := previewWithRemote(t, e, req)
	all := map[string]bool{}
	for _, d := range []string{e.local, e.remote} {
		for _, f := range files(t, d) {
			all[f] = true
		}
	}
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	if err != nil {
		t.Fatal(err)
	}
	e.want(res, engine.OK)
	l, r := files(t, e.local), files(t, e.remote)
	if !reflect.DeepEqual(l, r) {
		t.Fatalf("sides differ after link:\nlocal  %v\nremote %v", l, r)
	}
	for f := range all {
		if !e.exists(e.local, f) {
			t.Errorf("%s lost", f)
		}
	}
	for _, side := range []string{e.local, e.remote} {
		if e.read(side, "doc.txt") != "cloud version!" || e.read(side, "doc.local-copy.txt") != "local version" {
			t.Errorf("%s: doc.txt=%q copy=%q", side, e.read(side, "doc.txt"), e.read(side, "doc.local-copy.txt"))
		}
	}
	e.want(e.sync(false), engine.OK)
}

func TestLinkStalePreview(t *testing.T) {
	e, req := newLinkEnv(t)
	p := previewWithRemote(t, e, req)
	e.write(e.local, "late.txt", "new")
	lb, rb := files(t, e.local), files(t, e.remote)
	if _, err := e.runner.ApplyLink(context.Background(), req, p); !errors.Is(err, engine.ErrPreviewStale) {
		t.Fatalf("err = %v, want engine.ErrPreviewStale", err)
	}
	if !reflect.DeepEqual(lb, files(t, e.local)) || !reflect.DeepEqual(rb, files(t, e.remote)) || e.exists(e.local, "doc.local-copy.txt") {
		t.Fatal("a stale apply changed files")
	}
	if lsts, _ := filepath.Glob(filepath.Join(e.work, "*.lst")); len(lsts) > 0 {
		t.Fatal("a stale apply ran bisync")
	}
}

func TestLinkAlreadyLinked(t *testing.T) {
	e, req := newLinkEnv(t)
	p := previewWithRemote(t, e, req)
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	if err != nil {
		t.Fatal(err)
	}
	e.want(res, engine.OK)
	if _, err := e.runner.PreviewLink(context.Background(), req); !errors.Is(err, engine.ErrAlreadyLinked) {
		t.Fatalf("err = %v, want engine.ErrAlreadyLinked", err)
	}
}

func TestResyncOnlyInLinkArgs(t *testing.T) {
	has := func(a []string, s string) bool {
		for _, x := range a {
			if x == s {
				return true
			}
		}
		return false
	}
	la := linkArgs(engine.LinkRequest{Local: "/l", Dest: "/r", WorkDir: "/w", FiltersFile: "/f"}, "/t", "/c")
	if !has(la, "--resync") || has(la, "--force") {
		t.Fatalf("linkArgs must have --resync and no --force: %v", la)
	}
	for _, force := range []bool{false, true} {
		for _, cfg := range []string{"", "/c"} {
			a := Args(engine.Request{Local: "/l", Dest: "/r", WorkDir: "/w", TrashRoot: "/t", FiltersFile: "/f",
				MaxDeletePercent: 25, ForceDeletes: force, OnProgress: func(engine.Progress) {}}, "/t", cfg)
			if has(a, "--resync") || has(a, "--resync-mode") {
				t.Fatalf("Args (force=%v cfg=%q) contains resync: %v", force, cfg, a)
			}
		}
	}
}

// A failed first link moves its bisync files into failed-<timestamp>/ (nothing
// deleted) so the link can be run again (D-034).
func TestLinkFailureKeepsStateAndAllowsRetry(t *testing.T) {
	e, req := newLinkEnv(t)
	ctx := context.Background()
	p := previewWithRemote(t, e, req)
	if err := os.Remove(filepath.Join(e.remote, MarkerName)); err != nil { // the access check will fail
		t.Fatal(err)
	}
	e.write(e.work, "x.lst-new", "leftover") // a partial listing of the failed run
	res, err := e.runner.ApplyLink(ctx, req, p)
	if err == nil && res.Outcome == engine.OK {
		t.Fatalf("link without the cloud marker succeeded: %+v", res)
	}
	if res.LinkStateKept == "" || filepath.Dir(res.LinkStateKept) != e.work {
		t.Fatalf("LinkStateKept %q", res.LinkStateKept)
	}
	if _, serr := os.Stat(filepath.Join(res.LinkStateKept, "x.lst-new")); serr != nil {
		t.Fatalf("listing not kept: %v", serr)
	}
	if m, _ := filepath.Glob(filepath.Join(e.work, "*.lst*")); len(m) != 0 {
		t.Fatalf("bisync files left in the workdir: %v", m)
	}
	if _, err := e.runner.PreviewLink(ctx, req); err != nil {
		t.Fatalf("preview after a failed link: %v", err)
	}
}

// A link saves the files that the cloud's version replaces only where rclone may
// not ignore capitals. A folder that came to hold names that look alike while
// the link worked is not resynced without those copies.
func TestLinkStopsWhenNamesCameToLookAlike(t *testing.T) {
	caseBlind(t)
	e, req := newLinkEnv(t)
	e.write(e.local, "i.txt", "plain")
	p := previewWithRemote(t, e, req)
	e.runner.afterCheck = func() { e.write(e.local, "\u0130.txt", "dotted") }
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	if err == nil || !strings.Contains(err.Error(), "changed while CloudFerry was linking") {
		t.Fatalf("ApplyLink: %v %q %v", res.Outcome, res.Message, err)
	}
	if _, err := os.Stat(filepath.Join(e.remote, "only-local.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the resync ran: %v", err)
	}
}
