package rclonecmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// A name that rclone passes over, such as a link, is still named on Windows,
// where the rules for what appears during a run keep it from bisync.
func TestRealSkippedLinkIsNamed(t *testing.T) {
	caseBlind(t)
	e, req := newLinkEnv(t)
	e.write(e.local, "a.txt", "a")
	if err := os.Symlink("a.txt", filepath.Join(e.local, "ln")); err != nil {
		t.Fatal(err)
	}
	want := func(res engine.Result, err error, of string) {
		t.Helper()
		if err != nil || res.Outcome != engine.OK || !slices.Equal(res.Skipped, []string{"ln"}) {
			t.Errorf("%s: %v %q, skipped %q", of, res.Outcome, res.Message, res.Skipped)
		}
	}
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	want(res, err, "the link")
	res, err = e.runner.Sync(context.Background(), e.req(false))
	want(res, err, "a run")
}
