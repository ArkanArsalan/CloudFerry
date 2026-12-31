package windows

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
)

func setAttributes(t *testing.T, path string, attrs uint32) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetFileAttributes(p, attrs); err != nil {
		t.Fatal(err)
	}
}

func TestHomeRefuse(t *testing.T) {
	home := config.LongPath(t.TempDir())
	environ := []string{"USERPROFILE=" + home, "OneDrive=" + filepath.Join(home, "OneDrive")}
	moved := map[string]string{
		"Documents": filepath.Join(home, "OneDrive", "Documents"),
		"Pictures":  `D:\Pictures`,
		"Music":     filepath.Join(home, "Music"),
		"Desktop":   strings.ToUpper(filepath.Join(home, "Desktop")),
		"Videos":    filepath.Join(home, "Other"), // another name: Videos here is not the real one
		"Downloads": filepath.Join(home, "Downloads"),
	}
	known := func() (map[string]string, error) { return moved, nil }
	for _, d := range []string{"AppData", "Hidden", "System", "Plain", "Read only", "OneDrive", "Documents", "Pictures", "Music", "Desktop", "Videos", "Holds", filepath.Join("Holds", "Cloud")} {
		mkdir(t, filepath.Join(home, d))
	}
	setAttributes(t, filepath.Join(home, "Hidden"), windows.FILE_ATTRIBUTE_HIDDEN)
	setAttributes(t, filepath.Join(home, "System"), windows.FILE_ATTRIBUTE_SYSTEM)
	// Windows marks the usual folders read-only for their icons.
	setAttributes(t, filepath.Join(home, "Read only"), windows.FILE_ATTRIBUTE_READONLY)
	t.Cleanup(func() { setAttributes(t, filepath.Join(home, "Read only"), windows.FILE_ATTRIBUTE_NORMAL) })
	junction(t, filepath.Join(home, "Shortcut"), filepath.Join(home, "Plain"))
	junction(t, filepath.Join(home, "My Documents"), filepath.Join(home, "Documents"))
	setAttributes(t, filepath.Join(home, "My Documents"), hiddenOrSystem)
	withCloud := append(slices.Clone(environ), "OneDriveCommercial="+filepath.Join(home, "Holds", "Cloud"))

	for _, tt := range []struct{ name, want string }{
		{"Plain", ""},
		{"Read only", ""},
		{"not there yet", ""},
		{"AppData", "AppData holds"},
		{"appdata", "AppData holds"},
		{"APPDATA", "AppData holds"},
		{"AppData.", "name of another folder"},
		{"AppData ", "name of another folder"},
		{"Plain::$INDEX_ALLOCATION", "name of another folder"},
		{"What?", "does not allow this name"},
		{`Plain\sub`, "does not allow this name"},
		{"Hidden", "hidden"},
		{"hidden", "hidden"},
		{"System", "part of the system"},
		{"Shortcut", "shortcut"},
		{"My Documents", "shortcut"},
		{"OneDrive", "OneDrive manages"},
		{"onedrive", "OneDrive manages"},
		{"Holds", "OneDrive manages"},
		{"Documents", "another place"},
		{"documents", "another place"},
		{"Pictures", "another place"},
		{"Music", ""},
		{"Desktop", ""},
		{"Videos", "another place"},
		{"Downloads", ""},
	} {
		got := homeRefuse(tt.name, filepath.Join(home, tt.name), withCloud, known)
		if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
			t.Errorf("%q: got %q, want %q", tt.name, got, tt.want)
		}
	}
	// A place that cannot be asked for is a refusal, for the usual folders only.
	boom := func() (map[string]string, error) { return nil, errors.New("boom") }
	if got := homeRefuse("Music", filepath.Join(home, "Music"), environ, boom); !strings.Contains(got, "cannot ask Windows") {
		t.Errorf("Music: %q", got)
	}
	if got := homeRefuse("Plain", filepath.Join(home, "Plain"), environ, boom); got != "" {
		t.Errorf("Plain: %q", got)
	}
	// A folder that cannot be checked is refused.
	if got := homeRefuse("Plain", `C:\a<b\Plain`, environ, known); !strings.Contains(got, "cannot check") {
		t.Errorf("an unreadable place: %q", got)
	}
}

// This computer's own folders: the usual ones are offered where Windows keeps
// them in the home folder, and AppData is not.
func TestHomeRefuseOnThisComputer(t *testing.T) {
	home := os.Getenv("USERPROFILE")
	folders, err := KnownFolders()
	if err != nil {
		t.Fatal(err)
	}
	for name, p := range folders {
		if !strings.EqualFold(filepath.Dir(p), home) {
			continue
		}
		if got := HomeRefuse(name, p); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := HomeRefuse("AppData", filepath.Join(home, "AppData")); got == "" {
		t.Error("AppData is offered")
	}
}

// compatJunction makes the kind of junction Windows puts in Documents.
func compatJunction(t *testing.T, link, target string) {
	t.Helper()
	junction(t, link, target)
	setAttributes(t, link, hiddenOrSystem)
	if out, err := exec.Command("icacls", link, "/deny", "*S-1-1-0:(RD)", "/L").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("icacls", link, "/remove:d", "*S-1-1-0", "/L").Run() })
}

// shortPath is the 8.3 form of p, as Windows may still write a junction's target.
func shortPath(t *testing.T, p string) string {
	t.Helper()
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(in, &out[0], uint32(len(out)))
	if err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(out[:n])
}

// The shortcuts that Windows keeps for old programs are found by where they
// lead, whatever their names: Windows translates them.
func TestShortcuts(t *testing.T) {
	home := config.LongPath(t.TempDir())
	environ := []string{"USERPROFILE=" + home}
	dir := mkdir(t, filepath.Join(home, "Documents"))
	music := mkdir(t, filepath.Join(home, "Music"))
	pictures := mkdir(t, filepath.Join(home, "Pictures"))
	videos := mkdir(t, filepath.Join(home, "Videos"))
	moved := mkdir(t, filepath.Join(home, "elsewhere", "My own music folder"))
	other := mkdir(t, filepath.Join(home, "Other"))
	known := func() (map[string]string, error) {
		return map[string]string{"Music": moved, "Pictures": pictures, "Videos": videos, "Documents": dir}, nil
	}
	compatJunction(t, filepath.Join(dir, "Eigene Musik"), music) // the usual place
	compatJunction(t, filepath.Join(dir, "Ma musique"), moved)   // where Windows keeps it now
	compatJunction(t, filepath.Join(dir, "Mes images"), strings.ToUpper(pictures))
	compatJunction(t, filepath.Join(dir, "Mes vidéos"), videos)
	t.Logf("short name: %s", shortPath(t, moved))
	compatJunction(t, filepath.Join(dir, "Short"), shortPath(t, moved))
	// None of these.
	compatJunction(t, filepath.Join(dir, "To another folder"), other)
	compatJunction(t, filepath.Join(dir, "Into Music"), mkdir(t, filepath.Join(music, "sub")))
	compatJunction(t, filepath.Join(dir, "To Documents"), dir)
	junction(t, filepath.Join(dir, "Plain"), music)
	junction(t, filepath.Join(dir, "Only hidden"), music)
	setAttributes(t, filepath.Join(dir, "Only hidden"), windows.FILE_ATTRIBUTE_HIDDEN)
	mkdir(t, filepath.Join(dir, "Real"))
	setAttributes(t, filepath.Join(dir, "Real"), hiddenOrSystem)
	link := filepath.Join(dir, "Symbolic link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/D", link, music).CombinedOutput(); err != nil {
		t.Fatalf("mklink /D: %v: %s", err, out)
	}
	t.Cleanup(func() { os.Remove(link) })
	setAttributes(t, link, hiddenOrSystem)

	got, err := shortcuts(dir, environ, known)
	if want := []string{"Eigene Musik", "Ma musique", "Mes images", "Mes vidéos", "Short"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, %v; want %q", got, err, want)
	}
	// Where Windows cannot say where the folders are, only the usual places count.
	boom := func() (map[string]string, error) { return nil, errors.New("boom") }
	got, err = shortcuts(dir, environ, boom)
	if want := []string{"Eigene Musik", "Mes images", "Mes vidéos"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("without the known folders: %q, %v", got, err)
	}
	// A junction whose target cannot be read is none.
	old := readLink
	readLink = func(string) (string, error) { return "", errors.New("cannot read") }
	got, err = shortcuts(dir, environ, known)
	readLink = old
	if err != nil || len(got) != 0 {
		t.Errorf("targets that cannot be read: %q, %v", got, err)
	}
	if got, err := shortcuts(filepath.Join(home, "missing"), environ, known); err != nil || len(got) != 0 {
		t.Errorf("a missing folder: %v, %v", got, err)
	}
	// What cannot be checked is an error.
	if _, err := shortcuts(`C:\a<b`, environ, known); err == nil {
		t.Error("a folder that cannot be checked passed")
	}
}

// The rules that leave the shortcuts out match any capitals with Go's case
// folding (engine.SetShortcutRules). Every other spelling that NTFS takes for
// one of the names must be among them: it would be written through the junction.
func TestShortcutRulesCoverWhatNTFSTakesForTheName(t *testing.T) {
	d := t.TempDir()
	proc := windows.NewLazySystemDLL("ntdll.dll").NewProc("RtlUpcaseUnicodeChar")
	upper := func(r rune) rune {
		v, _, _ := proc.Call(uintptr(r))
		return rune(uint16(v))
	}
	for _, name := range []string{"My Music", "My Pictures", "My Videos", "Eigene Musik", "Ma musique", "Mes images", "Mes vidéos"} {
		mkdir(t, filepath.Join(d, name))
		if _, err := os.Stat(filepath.Join(d, strings.ToLower(name))); err != nil {
			t.Fatalf("this drive does not ignore capitals: %v", err)
		}
		rule := regexp.MustCompile("^(?:(?i)" + regexp.QuoteMeta(name) + ")$")
		for i, letter := range name {
			want := upper(letter)
			for r := rune(1); r <= 0xFFFF; r++ {
				if r == letter || upper(r) != want {
					continue
				}
				other := name[:i] + string(r) + name[i+utf8.RuneLen(letter):]
				_, err := os.Stat(filepath.Join(d, other))
				t.Logf("%q (U+%04X) is %q: %v, left out: %v", other, r, name, err == nil, rule.MatchString(other))
				if err == nil && !rule.MatchString(other) {
					t.Errorf("%q is %q on this drive and is not left out", other, name)
				}
			}
		}
		// An é written as e and an accent is another name here: a cloud folder
		// of it does not reach the junction, though no rule matches it.
		if decomposed := strings.ReplaceAll(name, "é", "e\u0301"); decomposed != name {
			if _, err := os.Stat(filepath.Join(d, decomposed)); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%q is %q on this drive: %v", decomposed, name, err)
			}
		}
	}
}
