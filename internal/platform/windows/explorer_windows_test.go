package windows

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// newTestExplorer writes below a key of this test only.
func newTestExplorer(t *testing.T) (*Explorer, string) {
	t.Helper()
	s := newTestService(t)
	e := &Explorer{Service: s.Service, Classes: `Software\CloudFerry-test-` + randomName(t)}
	t.Cleanup(func() {
		if err := e.remove(e.Classes); err != nil {
			t.Error(err)
		}
	})
	return e, s.dir
}

func get(t *testing.T, e *Explorer, class, sub, name string) string {
	t.Helper()
	k, err := registry.OpenKey(e.Service.Root, e.path(class)+sub, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return v
}

func sync(t *testing.T, e *Explorer, want bool, folders ...platform.SyncedFolder) {
	t.Helper()
	changed, err := e.Sync(folders)
	if err != nil || changed != want {
		t.Fatalf("Sync = %v, %v; want %v", changed, err, want)
	}
}

func TestExplorerKeys(t *testing.T) {
	e, dir := newTestExplorer(t)
	app := filepath.Join(dir, "cloudferry-app.exe")
	docs := `C:\Jörg Müller\a %TEMP% & ^b`
	home := platform.SyncedFolder{Path: `C:\Users\j`, FilesOnly: true}
	sync(t, e, true, platform.SyncedFolder{Path: docs, Except: []string{docs + `\off`}}, home, platform.SyncedFolder{Path: `relative`})
	p := "System.ParsingPath:"
	q := func(s string) string { return `"` + s + `"` }
	off := " AND NOT (" + p + "=" + q(docs+`\off`) + " OR " + p + "~<" + q(docs+`\off\`) + "))"
	for class, applies := range map[string]string{
		`*`:         `((` + p + "~<" + q(docs+`\`) + ")" + off + ` OR System.ItemFolderPathDisplay:=` + q(home.Path),
		`Directory`: `((` + p + "=" + q(docs) + " OR " + p + "~<" + q(docs+`\`) + ")" + off,
	} {
		for name, want := range map[string]string{
			"AppliesTo": applies, "MUIVerb": "CloudFerry", "SubCommands": "", "MultiSelectModel": "Single",
			"Icon": `"` + app + `",0`, "CloudFerryOwner": "1",
		} {
			if got := get(t, e, class, "", name); got != want {
				t.Errorf("%s %s = %q, want %q", class, name, got, want)
			}
		}
		for sub, c := range map[string][2]string{
			"1sync": {"sync", "Sync now"}, "2conflicts": {"conflicts", "Show conflict versions"},
			"3web": {"web", "Open in cloud"}, "4pause": {"pause", "Pause or resume syncing"},
		} {
			if got := get(t, e, class, `\shell\`+sub, "MUIVerb"); got != c[1] {
				t.Errorf("%s %s: text %q", class, sub, got)
			}
			k, err := registry.OpenKey(e.Service.Root, e.path(class)+`\shell\`+sub, registry.QUERY_VALUE)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := k.GetStringValue("NoWorkingDirectory"); err != nil {
				t.Errorf("%s %s: the app would start in the folder: %v", class, sub, err)
			}
			k.Close()
			want := `"` + app + `" --action ` + c[0] + ` --path "%1"`
			if got := get(t, e, class, `\shell\`+sub+`\command`, ""); got != want {
				t.Errorf("%s %s: command %q, want %q", class, sub, got, want)
			}
		}
	}
}

func TestExplorerFollowsTheFolders(t *testing.T) {
	e, _ := newTestExplorer(t)
	a, b := platform.SyncedFolder{Path: `C:\a`}, platform.SyncedFolder{Path: `D:\`}
	sync(t, e, false) // nothing synced, nothing there
	sync(t, e, true, a, b)
	sync(t, e, false, b, a) // the same folders: nothing is written
	if got := get(t, e, "Directory", "", "AppliesTo"); !strings.Contains(got, `~<"D:\"`) || strings.Contains(got, `D:\\`) {
		t.Errorf("a drive: %q", got)
	}
	sync(t, e, true, a)
	if got := get(t, e, "*", "", "AppliesTo"); strings.Contains(got, `D:\`) {
		t.Errorf("a folder that is no longer synced stays: %q", got)
	}
	// An older layout below our key goes with the rewrite.
	old, _, err := registry.CreateKey(e.Service.Root, e.path("*")+`\shell\9old\command`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	old.Close()
	sync(t, e, true, a)
	if _, err := registry.OpenKey(e.Service.Root, e.path("*")+`\shell\9old`, registry.QUERY_VALUE); err == nil {
		t.Error("the old entry stays")
	}
	if get(t, e, `Directory\Background`, "", "MUIVerb") != "" {
		t.Error("an entry on the background of a folder: it would be in every folder, or never")
	}
	// Only files directly in the home folder: no entry on folders.
	sync(t, e, true, platform.SyncedFolder{Path: `C:\Users\j`, FilesOnly: true})
	if get(t, e, "Directory", "", "MUIVerb") != "" || get(t, e, "*", "", "MUIVerb") == "" {
		t.Error("home files: only files may have the entry")
	}
	sync(t, e, true) // signed out: everything goes
	for _, class := range menuClasses {
		if _, err := registry.OpenKey(e.Service.Root, e.path(class), registry.QUERY_VALUE); err == nil {
			t.Errorf("%s stays", class)
		}
	}
}

func TestExplorerLeavesAnotherProgramsKeyAlone(t *testing.T) {
	e, _ := newTestExplorer(t)
	folders := []platform.SyncedFolder{{Path: `C:\a`}}
	k, _, err := registry.CreateKey(e.Service.Root, e.path("Directory"), registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetStringValue("MUIVerb", "Theirs"); err != nil {
		t.Fatal(err)
	}
	theirs := func() {
		t.Helper()
		if get(t, e, "Directory", "", "MUIVerb") != "Theirs" || get(t, e, "Directory", "", "AppliesTo") != "" {
			t.Error("the foreign key was changed")
		}
	}
	if changed, err := e.Sync(folders); !changed || err == nil || !strings.Contains(err.Error(), "left alone") {
		t.Errorf("Sync = %v, %v", changed, err)
	}
	theirs()
	st, err := e.Status(platform.FileManagerExt{Folders: folders})
	if err != nil || st.State != "installed" || len(st.Foreign) != 1 {
		t.Errorf("Status = %+v, %v", st, err)
	}
	removed, skipped, err := e.Uninstall(platform.FileManagerExt{})
	if err != nil || len(removed) != 1 || len(skipped) != 1 {
		t.Errorf("Uninstall = %q, %q, %v", removed, skipped, err)
	}
	theirs()
}

func TestExplorerInstallAndStatus(t *testing.T) {
	e, _ := newTestExplorer(t)
	ext := platform.FileManagerExt{Folders: []platform.SyncedFolder{{Path: `C:\a`}}}
	state := func(ext platform.FileManagerExt, want string) {
		t.Helper()
		if st, err := e.Status(ext); err != nil || st.State != want {
			t.Errorf("Status = %+v, %v; want %s", st, err, want)
		}
	}
	state(ext, "not installed")
	if steps, err := e.Install(platform.FileManagerExt{}); err != nil || len(steps) != 1 || !strings.HasPrefix(steps[0], "No folder is synced yet") {
		t.Errorf("Install without folders = %q, %v", steps, err)
	}
	if steps, err := e.Install(ext); err != nil || len(steps) != 1 || !strings.Contains(steps[0], "Show more options") {
		t.Errorf("Install = %q, %v", steps, err)
	}
	state(ext, "installed")
	state(platform.FileManagerExt{}, "outdated")
	removed, _, err := e.Uninstall(platform.FileManagerExt{})
	if err != nil || len(removed) != 2 {
		t.Errorf("Uninstall = %q, %v", removed, err)
	}
	state(ext, "not installed")
}

// A test or development copy never changes the user's menu.
func TestExplorerOnlyTheInstalledCopyWrites(t *testing.T) {
	e, _ := newTestExplorer(t)
	ext := platform.FileManagerExt{Folders: []platform.SyncedFolder{{Path: `C:\a`}}}
	sync(t, e, true, ext.Folders...)
	e.Service.Self = func() (string, error) { return filepath.Join(os.TempDir(), "cloudferry.exe"), nil }
	sync(t, e, false)
	if _, err := e.Install(ext); err == nil {
		t.Error("Install from another folder")
	}
	if _, _, err := e.Uninstall(ext); err == nil {
		t.Error("Uninstall from another folder")
	}
	if got := get(t, e, "*", "", "MUIVerb"); got != "CloudFerry" {
		t.Errorf("the menu was changed: %q", got)
	}
}

// A condition that Explorer would not read hides the entry everywhere.
func TestExplorerConditionStaysShortEnough(t *testing.T) {
	long := `C:\` + strings.Repeat("x", 200)
	var folders []platform.SyncedFolder
	for i := range 200 {
		f := platform.SyncedFolder{Path: long + strconv.Itoa(i)}
		f.Except = []string{f.Path + `\off`}
		folders = append(folders, f)
	}
	applies, complete := condition("*", folders[:50])
	if !complete || tooLong(applies) || strings.Contains(applies, "AND NOT") || !strings.Contains(applies, long+"49\\") {
		t.Errorf("50 folders: %d characters, complete %v", len(applies), complete)
	}
	applies, complete = condition("*", folders)
	if complete || applies == "" || tooLong(applies) {
		t.Errorf("200 folders: %d characters, complete %v", len(applies), complete)
	}
	e, _ := newTestExplorer(t)
	if changed, err := e.Sync(folders); !changed || err == nil || !strings.Contains(err.Error(), "too many synced folders") {
		t.Errorf("Sync = %v, %v", changed, err)
	}
	if get(t, e, "*", "", "AppliesTo") != applies {
		t.Error("the folders that fit have no entry")
	}
}
