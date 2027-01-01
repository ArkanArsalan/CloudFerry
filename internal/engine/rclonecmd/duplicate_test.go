package rclonecmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

const (
	dupMessage         = `two items named "a/b.txt" are in the same cloud folder. Rename one there, then sync or check this folder again. Until then it stays stopped.`
	dupDriveMessage    = `two items named "a/b.txt" are in the same Google Drive folder. Rename one there, then sync or check this folder again. Until then it stays stopped.`
	dupComputerMessage = `two items with the same name, "a/b.txt", are in the same folder on this computer (the names may differ only in how accents are stored). Rename one, then sync or check this folder again. Until then it stays stopped.`
)

func dupLine(level, msg, object string) string {
	return dupTyped(level, msg, object, "*drive.Object")
}

func dupTyped(level, msg, object, objectType string) string {
	return fmt.Sprintf(`{"level":%q,"msg":%q,"object":%q,"objectType":%q}`, level, msg, object, objectType)
}

func driveFolder(string) string { return "Google Drive folder" }

var dupInDest = dupLine("notice", "Duplicate object found in destination - ignoring", "a/b.txt")

func classifyLines(exit int, lines ...string) (engine.Outcome, string) {
	st := newLogState(nil)
	for _, l := range lines {
		st.add(l)
	}
	return classify(exit, false, st)
}

func TestDuplicateLineStopsASuccessfulRun(t *testing.T) {
	for _, level := range []string{"info", "notice", "error"} {
		for _, kind := range []string{"object", "directory"} {
			for _, side := range []string{"source", "destination"} {
				line := dupLine(level, "Duplicate "+kind+" found in "+side+" - ignoring", "a/b.txt")
				out, msg := classifyLines(0, line)
				if out != engine.DuplicateNames || msg != dupMessage {
					t.Errorf("%s %s %s: %v %q", level, kind, side, out, msg)
				}
			}
		}
	}
}

// In a check and a bisync "source" is this computer; a resync lists each side
// as both, so there only the object's type says which it is.
func TestDuplicateMessageNamesTheSide(t *testing.T) {
	for _, c := range []struct {
		resync           bool
		side, objectType string
		want             string
	}{
		{false, "source", "*local.Object", dupComputerMessage},
		{false, "source", "*local.Directory", dupComputerMessage},
		{false, "destination", "*drive.Object", dupMessage},
		{false, "destination", "*fs.Dir", dupMessage},
		{false, "destination", "*local.Object", dupMessage}, // a cloud that is a local folder
		{true, "source", "*local.Object", dupComputerMessage},
		{true, "destination", "*local.Directory", dupComputerMessage},
		{true, "source", "*drive.Object", dupMessage},
		{true, "destination", "*fs.Dir", dupMessage},
	} {
		st := newLogState(nil)
		st.resync = c.resync
		st.add(dupTyped("notice", "Duplicate object found in "+c.side+" - ignoring", "a/b.txt", c.objectType))
		if _, msg := classify(0, false, st); msg != c.want {
			t.Errorf("%+v: %q", c, msg)
		}
	}
}

// The runner names the cloud folder after the pair's provider, in every path.
// The fake lists two items of one name, as such a cloud does: on Windows a
// duplicate that the listing did not show has appeared during the run.
func TestDuplicateMessageNamesTheCloud(t *testing.T) {
	for name, c := range map[string]struct {
		line  string
		place func(string) string
		want  string
	}{
		"drive":                {dupInDest, driveFolder, dupDriveMessage},
		"unknown cloud":        {dupInDest, nil, dupMessage},
		"computer, drive pair": {dupTyped("notice", "Duplicate object found in source - ignoring", "a/b.txt", "*local.Object"), driveFolder, dupComputerMessage},
	} {
		e := newFake(t, scenario{Lines: []string{c.line}, Names: twoAlike})
		e.runner.DuplicatePlace = c.place
		if res := e.sync(context.Background()); res.Message != c.want {
			t.Errorf("%s, sync: %q", name, res.Message)
		}
		if _, err := e.runner.PreviewLink(context.Background(), linkReq(e)); err == nil || err.Error() != c.want {
			t.Errorf("%s, check: %v", name, err)
		}
	}
	e := newFake(t, scenario{Stdout: twoAlike})
	e.runner.DuplicatePlace = driveFolder
	req := linkReq(e)
	req.Quick = true
	if _, err := e.runner.PreviewLink(context.Background(), req); err == nil || err.Error() != dupDriveMessage {
		t.Errorf("quick check: %v", err)
	}
}

// Real rclone, with a crypt remote over a local folder as the cloud so that
// its objects are not local ones: check, resync and bisync each name the side
// that holds the two names.
func TestRealDuplicateSides(t *testing.T) {
	nfc, nfd := "caf\u00e9.txt", "cafe\u0301.txt"
	ctx := context.Background()
	for _, onComputer := range []bool{true, false} {
		e := newReal(t)
		pass, err := e.raw("obscure", "test-only")
		if err != nil {
			t.Fatal(err)
		}
		conf := "[cftestcrypt]\ntype = crypt\nremote = " + e.remote + "\npassword = " + strings.TrimSpace(pass) + "\n"
		if err := os.WriteFile(e.cfg, []byte(conf), 0o600); err != nil {
			t.Fatal(err)
		}
		if out, err := e.raw("listremotes"); err != nil || strings.TrimSpace(out) != "cftestcrypt:" {
			t.Fatalf("SAFETY: the private config must hold only the test remote: %q %v", out, err)
		}
		e.runner.DuplicatePlace = driveFolder
		req := engine.LinkRequest{Local: e.local, Dest: "cftestcrypt:", WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
		where := "are in the same Google Drive folder."
		for i, name := range []string{nfc, nfd} {
			content := strings.Repeat("x", i+1)
			if onComputer {
				where = "are in the same folder on this computer"
				e.write(e.local, name, content)
				continue
			}
			src := filepath.Join(t.TempDir(), "f")
			e.write(filepath.Dir(src), "f", content)
			if _, errOut, exit, err := e.runner.rcloneRun(ctx, "copyto", src, req.Dest+name); err != nil || exit != 0 {
				t.Fatalf("seeding the cloud: %d %v %s", exit, err, errOut)
			}
		}
		check := func(run, msg string) {
			t.Helper()
			if !strings.Contains(msg, where) {
				t.Errorf("on computer %v, %s: %q", onComputer, run, msg)
			}
		}
		if _, err = e.runner.PreviewLink(ctx, req); err == nil {
			t.Fatal("check: no error")
		}
		check("check", err.Error())
		if err := os.MkdirAll(e.work, 0o700); err != nil {
			t.Fatal(err)
		}
		res, err := e.runner.resyncOnce(ctx, req)
		if err != nil || res.Outcome != engine.DuplicateNames {
			t.Fatalf("resync: %+v %v", res, err)
		}
		check("resync", res.Message)
		res, err = e.runner.Sync(ctx, linkAsRequest(req))
		if err != nil || res.Outcome != engine.DuplicateNames {
			t.Fatalf("bisync: %+v %v", res, err)
		}
		check("bisync", res.Message)
	}
}

// A file whose name holds rclone's words never stops a folder.
func TestDuplicateTextInAFileNameIsNotADuplicate(t *testing.T) {
	name := "Duplicate object found in source - ignoring"
	out, _ := classifyLines(0,
		dupLine("info", "Copied (new)", name),
		dupLine("info", "- Path1    File is new               - "+name, ""),
		dupLine("error", name+": Failed to copy: nope", ""),
		dupLine("notice", "Skipped copy as --dry-run is set", name+".txt"),
		"NOTICE: "+name+": "+name)
	if out != engine.OK {
		t.Fatalf("outcome %v", out)
	}
}

func TestDuplicateClassifyPriority(t *testing.T) {
	msg := func(m string) string { return dupLine("error", m, "") }
	for _, c := range []struct {
		line string
		want engine.Outcome
	}{
		{msg("rclone config key missing (keyring works)"), engine.KeyMissing},
		{`{"level":"critical","msg":"Failed to load config file: unable to decrypt configuration"}`, engine.KeyUnavailable},
		{msg("Safety abort: too many deletes"), engine.DeleteGuard},
		{msg("prior lock file found"), engine.LockHeld},
		{msg("access test failed"), engine.AccessCheckFailed},
		{msg("filters file has changed"), engine.NeedsRelink},
		{msg("cannot find prior Path1 or Path2 listings"), engine.NotLinked},
		{msg("401 unauthorized"), engine.AuthRequired},
		{msg("dial tcp: no such host"), engine.Offline},
		// Repair goes first: without it the listings set aside stay aside and a
		// rename alone would not bring the folder back.
		{msg("Bisync aborted. Must run --resync to recover."), engine.NeedsRepair},
		{msg("googleapi: Error 403: rateLimitExceeded"), engine.DuplicateNames},
		{msg("errors while building listings"), engine.DuplicateNames},
		{msg("Bisync critical error: boom"), engine.DuplicateNames},
		{msg("something else"), engine.DuplicateNames},
		{msg("Signal received"), engine.DuplicateNames},
	} {
		for _, lines := range [][]string{{dupInDest, c.line}, {c.line, dupInDest}} {
			if out, m := classifyLines(1, lines...); out != c.want {
				t.Errorf("%s: %v %q, want %v", c.line, out, m, c.want)
			}
		}
	}
}

func TestSyncWithDuplicateKeepsWhatItDid(t *testing.T) {
	e := newFake(t, scenario{Names: twoAlike, Lines: []string{
		dupInDest,
		dupLine("info", "- Path2    Do queued copies to    - Path1", ""),
		dupLine("info", "Copied (new)", "new.txt"),
		dupLine("notice", "- WARNING  New or changed in both paths    - c.txt", ""),
		dupLine("info", "Deleted", "old.txt"),
	}})
	res := e.sync(context.Background())
	if res.Outcome != engine.DuplicateNames || res.Message != dupMessage || res.ExitCode != 0 {
		t.Fatalf("%+v", res)
	}
	if res.Copied != 1 || res.Deleted != 1 || len(res.Conflicts) != 1 || len(res.Transfers) != 2 || res.TrashDir == "" || len(res.Log) == 0 {
		t.Fatalf("results lost: %+v", res)
	}
}

// iCloud and OneDrive pairs are left as they were.
func TestDuplicateIgnoredWhereTheCloudCannotHaveThem(t *testing.T) {
	e := newFake(t, scenario{Lines: []string{dupInDest}, Stdout: twoAlike, Names: twoAlike})
	e.runner.DuplicatePlace = func(string) string { return "" }
	if res := e.sync(context.Background()); res.Outcome != engine.OK {
		t.Fatalf("sync: %v %s", res.Outcome, res.Message)
	}
	for _, quick := range []bool{true, false} {
		req := linkReq(e)
		req.Quick = quick
		if _, err := e.runner.PreviewLink(context.Background(), req); err != nil {
			t.Fatalf("preview, quick %v: %v", quick, err)
		}
	}
}

const twoAlike = `[{"Path":"a/b.txt","Size":1,"IsDir":false},{"Path":"a/b.txt","Size":2,"IsDir":false}]`

func linkReq(e *fakeEnv) engine.LinkRequest {
	return engine.LinkRequest{Local: e.req.Local, Dest: e.req.Dest, WorkDir: e.req.WorkDir, TrashRoot: e.req.TrashRoot, FiltersFile: e.req.FiltersFile}
}

func TestPreviewRefusesDuplicates(t *testing.T) {
	for name, c := range map[string]struct {
		sc    scenario
		quick bool
		want  string
	}{
		"check log":            {sc: scenario{Lines: []string{dupInDest}}, want: dupMessage},
		"quick listing":        {sc: scenario{Stdout: twoAlike}, quick: true, want: dupMessage},
		"quick, two folders":   {sc: scenario{Stdout: `[{"Path":"a/b.txt","IsDir":true},{"Path":"a/b.txt","IsDir":true}]`}, quick: true, want: dupMessage},
		"quick, log line only": {sc: scenario{Stdout: `[]`, Lines: []string{dupInDest}}, quick: true, want: ""},
	} {
		e := newFake(t, c.sc)
		req := linkReq(e)
		req.Quick = c.quick
		_, err := e.runner.PreviewLink(context.Background(), req)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case c.want != "" && (err == nil || err.Error() != c.want):
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A folder and a file of one name are two different things, not a duplicate.
func TestQuickPreviewFileAndFolderOfOneName(t *testing.T) {
	e := newFake(t, scenario{Stdout: `[{"Path":"a","IsDir":true},{"Path":"a","Size":1,"IsDir":false}]`})
	req := linkReq(e)
	req.Quick = true
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil || p.Same != 1 || len(p.OnlyRemote)+len(p.OnlyLocal) != 0 {
		t.Fatalf("%+v %v", p, err)
	}
}

// The first link itself (resync) logs the line: the folder is not linked.
func TestApplyLinkWithDuplicateIsNotLinked(t *testing.T) {
	e := newFake(t, scenario{Stdout: `[]`, Names: twoAlike, Lines: []string{dupInDest, dupLine("info", "Copied (new)", "new.txt")}})
	req := linkReq(e)
	req.Quick = true
	p, err := e.runner.PreviewLink(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(req.WorkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	res, err := e.runner.ApplyLink(context.Background(), req, p)
	if err != nil || res.Outcome != engine.DuplicateNames || res.Message != dupMessage || res.Copied != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if res.LinkStateKept == "" {
		t.Fatal("the incomplete link state was not moved aside")
	}
	if lsts, _ := filepath.Glob(filepath.Join(req.WorkDir, "*.lst")); len(lsts) != 0 {
		t.Fatalf("listings left: %v", lsts)
	}
}

// Real rclone: two names that differ only in their Unicode form are one name
// to rclone, so it prints the same lines Google Drive duplicates cause.
func TestRealDuplicateNames(t *testing.T) {
	nfc, nfd := "caf\u00e9.txt", "cafe\u0301.txt"

	e := newReal(t)
	e.link()
	e.write(e.remote, nfc, "one")
	e.write(e.remote, nfd, "three")
	e.write(e.local, "new.txt", "new")
	res := e.sync(false)
	e.want(res, engine.DuplicateNames)
	if !strings.Contains(res.Message, "are in the same cloud folder") || !e.exists(e.remote, "new.txt") {
		t.Fatalf("%q; new.txt uploaded: %v", res.Message, e.exists(e.remote, "new.txt"))
	}
	if !e.exists(e.remote, nfc) || !e.exists(e.remote, nfd) {
		t.Fatal("a duplicate was deleted")
	}
	if err := os.Rename(filepath.Join(e.remote, nfd), filepath.Join(e.remote, "other.txt")); err != nil {
		t.Fatal(err)
	}
	e.want(e.sync(false), engine.OK)

	l, req := newLinkEnv(t)
	l.write(l.remote, nfc, "one")
	l.write(l.remote, nfd, "three")
	_, err := l.runner.PreviewLink(context.Background(), req)
	if err == nil || !strings.Contains(err.Error(), "are in the same cloud folder") {
		t.Fatalf("check: %v", err)
	}
}
