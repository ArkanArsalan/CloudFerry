package config

import (
	"path/filepath"
	"strings"
	"testing"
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
