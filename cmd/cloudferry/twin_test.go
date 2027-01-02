package main

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// twinCloud makes e a Google Drive pair whose cloud folder "CF" is listed twice
// after the first `once` listings of the top of the drive. The files are a real
// local folder behind an alias of the pair's remote name; a wrapper around the
// real rclone answers that one listing.
// fakeTwinRclone is the real rclone until the listing of the cloud's root has
// been asked for more than P["once"] times: then there are two folders "CF".
func fakeTwinRclone(f fakeRun) {
	if c := f.cmd() + " "; strings.Contains(c, "lsf --dirs-only cf-t.drive: ") {
		appendFile(f.P["count"], ".\n")
		b, _ := os.ReadFile(f.P["count"])
		if once, _ := strconv.Atoi(f.P["once"]); strings.Count(string(b), "\n") > once {
			fmt.Println("CF/\nCF/")
			return
		}
	}
	f.passOn()
}

func twinCloud(t *testing.T, e *testEnv, once int) {
	t.Helper()
	real, err := exec.LookPath("rclone")
	if err != nil {
		t.Skip("rclone is not installed")
	}
	e.asDrive(t)
	wrapper := fakeProgram(t, e.root, "rclone-twin", fakeSpec{Kind: "twin", P: map[string]string{
		"real": real, "count": filepath.Join(e.root, "listings"), "once": strconv.Itoa(once)}})
	writeFile(t, e.cfg, strings.Replace(content(e.cfg), "[daemon]\n", fmt.Sprintf("[daemon]\nrclone_path = %q\n", wrapper), 1))
}

const twinText = `two items named "CF" are in the same Google Drive folder`

// saidOnce: the reason once, as CloudFerry's own, and no claim about deletes.
func saidOnce(t *testing.T, text string) {
	t.Helper()
	if strings.Count(text, twinText) != 1 || strings.Contains(text, "rclone said") || strings.Contains(text, "No file was deleted") {
		t.Fatalf("%q", text)
	}
}

func TestLinkOfADoubledCloudFolderIsRefusedBeforeAnyWrite(t *testing.T) {
	e := newTestEnv(t)
	twinCloud(t, e, 0)
	e.put(t, e.local, "a.txt", "aaa")
	code, out, errs := e.cf("link", "--yes", "t")
	if code == 0 {
		t.Fatalf("linked\n%s", out)
	}
	saidOnce(t, errs)
	for _, p := range []string{filepath.Join(e.local, ".cloudferry-marker"), filepath.Join(e.remote, "CF", ".cloudferry-marker"), filepath.Join(e.remote, "CF", "a.txt")} {
		if exists(p) {
			t.Fatalf("written: %s", p)
		}
	}
}

// The folder is doubled between the check and the link.
func TestLinkFailedTextsForADoubledCloudFolder(t *testing.T) {
	e := newTestEnv(t)
	twinCloud(t, e, 1)
	e.put(t, e.local, "a.txt", "aaa")
	code, out, errs := e.cf("link", "--yes", "t")
	if code == 0 {
		t.Fatalf("linked\n%s", out)
	}
	saidOnce(t, errs)
	if !strings.Contains(errs, `Running "cloudferry link t" again is safe.`) || exists(filepath.Join(e.remote, "CF", "a.txt")) {
		t.Fatalf("%q", errs)
	}
}

func TestLinkApplyTextsForADoubledCloudFolder(t *testing.T) {
	e := newTestEnv(t)
	twinCloud(t, e, 1)
	e.put(t, e.local, "a.txt", "aaa")
	stop, sock := e.startDaemon(t)
	defer stop()
	cl := &api.Client{SocketPath: sock}
	pv, err := cl.LinkPreview("t")
	if err != nil {
		t.Fatal(err)
	}
	p, err := cl.LinkApply("t", pv.Token)
	if err == nil {
		t.Fatalf("linked: %+v", p)
	}
	saidOnce(t, err.Error())
}

func TestFailureText(t *testing.T) {
	res := engine.Result{Outcome: engine.DuplicateNames, Message: "two items. Rename one."}
	if what, said := failureText(res, "p", 25); what != "two items. Rename one" || said != "" {
		t.Errorf("%q %q", what, said)
	}
	res.Outcome = engine.Fatal
	if what, said := failureText(res, "p", 25); what != describeOutcome(engine.Fatal, "p", 25) || said != res.Message {
		t.Errorf("%q %q", what, said)
	}
	held := engine.Result{Outcome: engine.Retryable, InUse: true, Message: `"a.pst" is open in another program. Close it and try again.`}
	if what, said := failureText(held, "p", 25); what != `"a.pst" is open in another program. Close it and try again` || said != "" {
		t.Errorf("%q %q", what, said)
	}
}

func TestLinkFailureLogForDuplicateNames(t *testing.T) {
	for outcome, claims := range map[engine.Outcome]bool{engine.DuplicateNames: false, engine.Fatal: true} {
		var log bytes.Buffer
		s := newEventSink(nil, nil, slog.New(slog.NewTextHandler(&log, nil)))
		s.reportLinkFailure("p", "F", &units.LinkError{Result: engine.Result{Outcome: outcome, Message: "two items"}, Err: nil})
		if strings.Contains(log.String(), "no file was deleted") != claims || strings.Contains(log.String(), "two items") == claims {
			t.Errorf("%v: %s", outcome, log.String())
		}
	}
}
