package rclonecmd

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// systemLines are the lines Windows adds to every filters file.
const systemLines = "- [Nn][Tt][Uu][Ss][Ee][Rr].[Dd][Aa][Tt]*\n- [Nn][Tt][Uu][Ss][Ee][Rr].[Dd][Aa][Tt]*/**\n" +
	"- [Nn][Tt][Uu][Ss][Ee][Rr].[Ii][Nn][Ii]\n- [Nn][Tt][Uu][Ss][Ee][Rr].[Ii][Nn][Ii]/**\n" +
	"- [Nn][Tt][Uu][Ss][Ee][Rr].[Pp][Oo][Ll]\n- [Nn][Tt][Uu][Ss][Ee][Rr].[Pp][Oo][Ll]/**\n" +
	"- [Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]\n- [Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]/**\n" +
	"- [Tt][Hh][Uu][Mm][Bb][Ss].[Dd][Bb]\n- [Tt][Hh][Uu][Mm][Bb][Ss].[Dd][Bb]/**\n" +
	"- ~$*\n- ~$*/**\n"

func TestWindowsFiltersContent(t *testing.T) {
	got, err := FiltersContent([]string{"*.tmp"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "+ .cloudferry-marker\n- *.tmp\n- *.tmp/**\n" + systemLines; string(got) != want {
		t.Fatalf("content:\n%q", got)
	}
	// A pattern the pair has already is not written twice.
	got, err = FiltersContent([]string{"~$*", "[Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]"})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"- ~$*\n", "- [Dd][Ee][Ss][Kk][Tt][Oo][Pp].[Ii][Nn][Ii]\n"} {
		if n := countLine(string(got), line); n != 1 {
			t.Errorf("%q is written %d times:\n%s", line, n, got)
		}
	}
}

// With the real rclone: the files of Windows are never uploaded, downloaded or
// deleted, in any spelling, at the first link and at a sync.
func TestWindowsSystemFilesStayAsTheyAre(t *testing.T) {
	e := newReal(t)
	localOnly := []string{"NTUSER.DAT", "ntuser.dat.LOG1", "Ntuser.Ini", "NTUSER.POL", "sub/DESKTOP.INI", "sub/thumbs.db", "sub/~$doc.docx"}
	cloudOnly := []string{"ntuser.ini", "ntuser.pol", "NTUSER.DAT{01}.TM.blf", "desktop.ini", "Thumbs.DB", "~$other.xlsx"}
	for _, f := range localOnly {
		e.write(e.local, f, "local "+f)
	}
	for _, f := range cloudOnly {
		e.write(e.remote, "c/"+f, "cloud "+f)
	}
	e.write(e.local, "a.txt", "a")
	e.write(e.local, "sub/keep.txt", "k")

	link := engine.LinkRequest{Local: e.local, Dest: e.remote, WorkDir: e.work, TrashRoot: e.trash, FiltersFile: e.filters}
	pv, err := e.runner.PreviewLink(context.Background(), link)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(pv.OnlyLocal, []string{"a.txt", "sub/keep.txt"}) || len(pv.OnlyRemote) != 0 || len(pv.Differ) != 0 {
		t.Fatalf("preview: %+v", pv)
	}
	res, err := e.runner.ApplyLink(context.Background(), link, pv)
	if err != nil {
		t.Fatal(err)
	}
	e.want(res, engine.OK)
	untouched := func(step string) {
		t.Helper()
		for _, f := range localOnly {
			if !e.exists(e.local, f) || e.read(e.local, f) != "local "+f {
				t.Errorf("%s: %s on this computer changed", step, f)
			}
			if e.exists(e.remote, f) {
				t.Errorf("%s: %s was uploaded", step, f)
			}
		}
		for _, f := range cloudOnly {
			if !e.exists(e.remote, "c/"+f) || e.read(e.remote, "c/"+f) != "cloud "+f {
				t.Errorf("%s: c/%s in the cloud changed", step, f)
			}
			if e.exists(e.local, "c/"+f) {
				t.Errorf("%s: c/%s was downloaded", step, f)
			}
		}
	}
	untouched("first link")
	e.want(e.sync(false), engine.OK)
	untouched("sync")
	// Deleting one here deletes nothing there.
	if err := os.Remove(filepath.Join(e.local, "a.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.local, "sub", "thumbs.db")); err != nil {
		t.Fatal(err)
	}
	e.want(e.sync(false), engine.OK)
	for _, f := range cloudOnly {
		if !e.exists(e.remote, "c/"+f) {
			t.Errorf("c/%s was deleted from the cloud", f)
		}
	}
}

func countLine(s, line string) (n int) {
	for i := 0; i+len(line) <= len(s); i++ {
		if (i == 0 || s[i-1] == '\n') && s[i:i+len(line)] == line {
			n++
		}
	}
	return n
}
