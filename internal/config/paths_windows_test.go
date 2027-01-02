package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func windowsEnv() Env {
	return Env{
		Dirs: Dirs{
			Home:    `C:\Users\Ann`,
			Config:  `C:\Users\Ann\AppData\Local\CloudFerry\config`,
			State:   `C:\Users\Ann\AppData\Local\CloudFerry\state`,
			Data:    `C:\Users\Ann\AppData\Local\CloudFerry\data`,
			Runtime: `C:\Users\Ann\AppData\Local\CloudFerry\run`,
		},
		Providers:    []string{"icloud", "fake"},
		CheckSyncDir: func(string) error { return nil },
	}
}

func pairAt(name, local string) string {
	return "[[pair]]\nname=\"" + name + "\"\nlocal='" + local + "'\nprovider=\"icloud\"\nremote=\"r" + name + "\"\n"
}

func TestWindowsPathsIgnoreCapitals(t *testing.T) {
	if !SamePath(`C:\Users\A\docs`, `c:\users\a\Docs\`) || SamePath(`C:\docs`, `C:\docs2`) {
		t.Error("SamePath")
	}
	rc := "[daemon]\nrclone_config = 'C:\\Users\\Ann\\Secrets\\rclone.conf'\n"
	for _, tt := range []struct{ name, config, want string }{
		{"same folder for two pairs", pairAt("a", `C:\Users\Ann\docs`) + pairAt("b", `c:\users\ann\Docs`), "overlaps"},
		{"nested pairs", pairAt("a", `C:\Users\Ann\docs`) + pairAt("b", `c:\USERS\ann\DOCS\work`), "overlaps"},
		{"inside CloudFerry's folder", pairAt("a", `c:\users\ann\appdata\local\cloudferry\DATA\x`), "CloudFerry's data"},
		{"contains CloudFerry's folder", pairAt("a", `c:\users\ann\APPDATA`), "CloudFerry's config"},
		{"the home folder", pairAt("a", `c:\users\ann`), "home directory itself"},
		{"contains home", pairAt("a", `C:\USERS`), "contain the home directory"},
		{"contains the rclone config", rc + "[[pair]]\nname=\"a\"\nlocal='c:\\users\\ann\\secrets'\nprovider=\"icloud\"\nremote=\"r\"\n", "rclone config"},
		{"two folders", pairAt("a", `C:\Users\Ann\docs`) + pairAt("b", `C:\Users\Ann\docs2`), ""},
	} {
		_, err := Parse([]byte(tt.config), windowsEnv())
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestWindowsRefusedPaths(t *testing.T) {
	for _, tt := range []struct{ local, want string }{
		{`C:\`, "file system root"},
		{`D:\`, "file system root"},
		{`C:foo`, "absolute path"},
		{`\foo`, "absolute path"},
		{`\\server\share`, "drive letter"},
		{`\\server\share\docs`, "drive letter"},
		{`//server/share/docs`, "drive letter"},
		{`\\?\C:\Users\Ann\docs`, "drive letter"},
		{`\\.\C:\Users\Ann\docs`, "drive letter"},
		// Windows opens these as another folder than the text says.
		{`C:\Users\Ann\docs.`, "another name"},
		{`C:\Users\Ann\docs \x`, "another name"},
		{`C:\Users\Ann\docs::$INDEX_ALLOCATION`, "another name"},
	} {
		env := windowsEnv()
		env.CheckSyncDir = func(p string) error {
			if strings.HasPrefix(p, `\\`) {
				t.Errorf("%s was passed on to the folder check", p)
			}
			return nil
		}
		_, err := Parse([]byte(pairAt("a", tt.local)), env)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %q", tt.local, err, tt.want)
		}
		if !filepath.IsAbs(tt.local) {
			continue
		}
		if errs := CheckLocal(tt.local, windowsEnv(), nil, ""); len(errs) == 0 {
			t.Errorf("CheckLocal(%s) passed", tt.local)
		}
		if errs := CheckHomeLocal(tt.local, windowsEnv(), nil); len(errs) == 0 {
			t.Errorf("CheckHomeLocal(%s) passed", tt.local)
		}
	}
}

func TestWindowsTildeWithBackslash(t *testing.T) {
	for _, in := range []string{`~\Documents`, "~/Documents"} {
		cfg, err := Parse([]byte(pairAt("a", in)), windowsEnv())
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := cfg.Pairs[0].Local; got != `C:\Users\Ann\Documents` {
			t.Errorf("%s: %s", in, got)
		}
	}
}

// shortName is the 8.3 form of an existing path.
func shortName(t *testing.T, p string) string {
	t.Helper()
	in, err := windows.UTF16PtrFromString(p)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n, err := windows.GetShortPathName(in, &buf[0], uint32(len(buf)))
	if err != nil {
		t.Fatal(err)
	}
	return windows.UTF16ToString(buf[:n])
}

// The environment may name CloudFerry's folders by their short 8.3 names: a
// sync folder that holds them or lies in them is still refused.
func TestWindowsShortNamesDoNotHideAnOverlap(t *testing.T) {
	base := LongPath(t.TempDir())
	long := filepath.Join(base, "a folder with a long name")
	data := filepath.Join(long, "CloudFerry data folder")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	short := shortName(t, data)
	if short == data {
		t.Fatalf("this drive keeps no short names, so the test proves nothing: %s", data)
	}
	if got := LongPath(short); !strings.EqualFold(got, data) {
		t.Errorf("LongPath(%s) = %s, want %s", short, got, data)
	}
	if got := LongPath(filepath.Join(short, "not there", "yet")); !strings.EqualFold(got, filepath.Join(data, "not there", "yet")) {
		t.Errorf("a path that does not exist yet: %s", got)
	}
	env := windowsEnv()
	env.Dirs.Data = short
	for _, local := range []string{long, data, filepath.Join(data, "inside")} {
		errs := CheckLocal(local, env, nil, "")
		if len(errs) != 1 || !strings.Contains(errs[0].Error(), "CloudFerry's data") {
			t.Errorf("%s: %v", local, errs)
		}
	}
	if errs := CheckLocal(filepath.Join(base, "other"), env, nil, ""); len(errs) != 0 {
		t.Errorf("another folder: %v", errs)
	}
	// Written by hand in the short form, against the long folders.
	env.Dirs.Data = data
	if errs := CheckLocal(shortName(t, long), env, nil, ""); len(errs) != 1 {
		t.Errorf("a short sync folder: %v", errs)
	}
	// The home folder of a home mode pair must not lie in a CloudFerry folder.
	env.Dirs.Data = short
	if errs := CheckHomeLocal(filepath.Join(data, "home"), env, nil); len(errs) != 1 {
		t.Errorf("home inside a CloudFerry folder: %v", errs)
	}
}

// A share that does not answer would hold up every run: nothing on the network
// is opened to find a long name.
func TestWindowsLongPathOpensNothingOnTheNetwork(t *testing.T) {
	long, kind := longName, driveType
	t.Cleanup(func() { longName, driveType = long, kind })
	var opened []string
	longName = func(p string) (string, error) {
		opened = append(opened, p)
		return long(p)
	}
	driveType = func(root string) uint32 {
		if root == `Q:\` {
			return windows.DRIVE_REMOTE // a mapped drive
		}
		return kind(root)
	}
	for _, p := range []string{`\\server\share\LONGNA~1\x`, `\\?\UNC\server\share\x`, `Q:\LONGNA~1\x`} {
		if got := LongPath(p); got != p || len(opened) != 0 {
			t.Errorf("LongPath(%q) = %q, opened %q", p, got, opened)
		}
	}
	d := t.TempDir()
	if got := LongPath(d); !strings.EqualFold(filepath.Base(got), filepath.Base(d)) || len(opened) == 0 {
		t.Errorf("LongPath(%q) = %q, opened %q", d, got, opened)
	}
}

// Two pairs overlap also where one of them is written with the short name that
// Windows gives a folder.
func TestWindowsPairsOverlapUnderAShortName(t *testing.T) {
	long := filepath.Join(t.TempDir(), "A long folder name")
	if err := os.MkdirAll(filepath.Join(long, "inside"), 0o700); err != nil {
		t.Fatal(err)
	}
	short, inside := shortName(t, long), filepath.Join(long, "inside")
	cfg := &Config{Pairs: []Pair{{Name: "other", Local: short}}}
	if errs := CheckLocal(inside, testEnv(), cfg, ""); len(errs) != 1 || !strings.Contains(errs[0].Error(), `overlaps pair "other"`) {
		t.Errorf("a folder inside another pair's: %v", errs)
	}
	if errs := checkOverlaps([]Pair{{Name: "a", Local: short}, {Name: "b", Local: inside}}); len(errs) != 1 {
		t.Errorf("two pairs of one config: %v", errs)
	}
}
