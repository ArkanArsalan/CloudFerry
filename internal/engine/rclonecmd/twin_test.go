package rclonecmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// newTwinFake is a fake rclone whose "lsf --dirs-only <dir>" prints
// listings[<dir>] and fails for a dir listed in fail. Every call is logged.
func newTwinFake(t *testing.T, listings map[string]string, fail ...string) (*fakeEnv, func() []string) {
	t.Helper()
	e := newFake(t, scenario{})
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls.log")
	var cases strings.Builder
	keys := make([]string, 0, len(listings))
	for k := range listings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&cases, "  'lsf --dirs-only %s') printf '%%b' '%s' ;;\n", k, strings.ReplaceAll(listings[k], "\n", `\n`))
	}
	for _, k := range fail {
		fmt.Fprintf(&cases, "  'lsf --dirs-only %s') echo 'permission denied' >&2; exit 1 ;;\n", k)
	}
	script := fmt.Sprintf("#!/bin/sh\necho \"$@\" >> '%s'\ncase \"$*\" in\n%s  *) : ;;\nesac\n", calls, cases.String())
	if err := os.WriteFile(e.runner.RclonePath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return e, func() []string {
		b, _ := os.ReadFile(calls)
		_ = os.Remove(calls)
		return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
	}
}

func twinMessage(name string) string {
	return fmt.Sprintf(`two items named %q are in the same Google Drive folder. Rename one there, then sync or check this folder again. Until then it stays stopped.`, name)
}

// A folder that exists twice anywhere on the way from the top of the cloud is
// refused by the check and by the first link, before anything is written.
func TestLinkRefusesTwinFolders(t *testing.T) {
	for name, c := range map[string]struct {
		dest     string
		listings map[string]string
		want     string
	}{
		"the folder itself": {"drv:CF/Documents", map[string]string{"drv:": "CF/\n", "drv:CF": "Documents/\nOther/\nDocuments/\n"}, "CF/Documents"},
		"the cloud folder":  {"drv:CF", map[string]string{"drv:": "CF/\nCF/\n"}, "CF"},
		"a parent":          {"drv:Top/CF/Docs", map[string]string{"drv:": "Top/\n", "drv:Top": "CF/\nCF/\n"}, "Top/CF"},
		"leading slash":     {"drv:/Top/CF", map[string]string{"drv:/": "Top/\nTop/\n"}, "Top"},
	} {
		e, calls := newTwinFake(t, c.listings)
		e.runner.DuplicatePlace = driveFolder
		req := linkReq(e)
		req.Dest = c.dest
		want := twinMessage(c.want)
		untouched := func(step string) {
			t.Helper()
			for _, call := range calls() {
				if !strings.HasPrefix(call, "lsf --dirs-only ") {
					t.Errorf("%s, %s: called %q", name, step, call)
				}
			}
			if _, err := os.Lstat(filepath.Join(req.Local, MarkerName)); err == nil {
				t.Errorf("%s, %s: a marker was written", name, step)
			}
		}
		if _, err := e.runner.PreviewLink(context.Background(), req); err == nil || err.Error() != want {
			t.Errorf("%s, check: %v", name, err)
		}
		untouched("check")
		res, err := e.runner.ApplyLink(context.Background(), req, engine.Preview{Token: "tok"})
		if err != nil || res.Outcome != engine.DuplicateNames || res.Message != want {
			t.Errorf("%s, link: %+v %v", name, res, err)
		}
		untouched("link")
	}
}

// One listing per part of the path, and only for a cloud that can hold two
// folders of one name: the others keep their exact calls.
func TestLinkListsThePathOnlyWhereNamesCanDouble(t *testing.T) {
	for _, c := range []struct {
		place func(string) string
		want  []string
	}{
		{driveFolder, []string{"lsf --dirs-only drv:", "lsf --dirs-only drv:CF"}},
		{func(string) string { return "" }, nil},
	} {
		e, calls := newTwinFake(t, map[string]string{"drv:": "CF/\n", "drv:CF": "Documents/\n"})
		e.runner.DuplicatePlace = c.place
		req := linkReq(e)
		req.Dest = "drv:CF/Documents"
		if _, err := e.runner.PreviewLink(context.Background(), req); err != nil {
			t.Fatal(err)
		}
		var listed []string
		all := calls()
		for _, call := range all {
			if strings.HasPrefix(call, "lsf --dirs-only ") {
				listed = append(listed, call)
			}
		}
		if strings.Join(listed, "|") != strings.Join(c.want, "|") || len(all) == len(listed) {
			t.Errorf("listed %q, want %q (all %q)", listed, c.want, all)
		}
	}
}

// A listing that fails stops a named cloud that can double names. For a remote
// of the user's own, whose cloud is unknown (it may not allow listing its top),
// that part cannot be checked and the link goes on as before.
func TestLinkWhenAParentCannotBeListed(t *testing.T) {
	for _, named := range []bool{true, false} {
		e, _ := newTwinFake(t, map[string]string{"drv:CF": "Documents/\n"}, "drv:")
		e.runner.DuplicatePlace = driveFolder
		if !named {
			e.runner.DuplicatePlace = nil
		}
		req := linkReq(e)
		req.Dest = "drv:CF/Documents"
		if _, err := e.runner.PreviewLink(context.Background(), req); (err != nil) != named {
			t.Errorf("named %v: %v", named, err)
		}
	}
}
