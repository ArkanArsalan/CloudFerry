package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func testEnv() Env {
	return Env{
		Dirs: Dirs{
			Home:    native("/home/u"),
			Config:  native("/home/u/.config/cloudferry"),
			State:   native("/home/u/.local/state/cloudferry"),
			Data:    native("/home/u/.local/share/cloudferry"),
			Runtime: native("/run/user/1000/cloudferry"),
		},
		Providers:    []string{"icloud", "fake"},
		CheckSyncDir: func(string) error { return nil },
	}
}

const okPair = `
[[pair]]
name = "icloud"
local = "~/CloudFerry"
provider = "icloud"
remote = "icloud"
`

// pairWith returns a single-pair config with extra lines appended.
func pairWith(extra string) string { return okPair + extra + "\n" }

func TestDefaults(t *testing.T) {
	cfg, err := Parse(nativeTOML(okPair), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Daemon.RclonePath != "rclone" || cfg.Daemon.RcloneConfig != "" {
		t.Errorf("daemon defaults: %+v", cfg.Daemon)
	}
	want := Pair{
		Name: "icloud", Local: native("/home/u/CloudFerry"), Provider: "icloud", Remote: "icloud",
		RemotePath: "Fedora Link", Debounce: 5 * time.Second, MaxWait: 60 * time.Second,
		PollInterval: 2 * time.Minute, MaxDeletePercent: 25, TrashRetention: 30 * 24 * time.Hour,
		Conflicts: ConflictsNewest,
	}
	if len(cfg.Pairs) != 1 || !reflect.DeepEqual(cfg.Pairs[0], want) {
		t.Errorf("got %+v\nwant %+v", cfg.Pairs, want)
	}
}

func TestExplicitValues(t *testing.T) {
	cfg, err := Parse(nativeTOML(`
[daemon]
rclone_path = "/opt/rclone"
rclone_config = "/tmp/rc.conf"
[[pair]]
name = "a_1-b"
local = "/data/x/../sync/"
provider = "fake"
remote = "My Remote.1@x"
remote_path = "a//b/c/"
debounce = "1500ms"
max_wait = "1m"
poll_interval = "1h"
max_delete_percent = 99
trash_retention = "forever"
ignore = ["*.bak", ".DS_Store", "*.bak"]
`), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	p := cfg.Pairs[0]
	if cfg.Daemon.RclonePath != "/opt/rclone" || unix(cfg.Daemon.RcloneConfig) != "/tmp/rc.conf" {
		t.Errorf("daemon: %+v", cfg.Daemon)
	}
	if unix(p.Local) != "/data/sync" || p.RemotePath != "a/b/c" || p.Debounce != 1500*time.Millisecond ||
		p.MaxWait != time.Minute || p.PollInterval != time.Hour || p.MaxDeletePercent != 99 || p.TrashRetention != 0 || !p.TrashForever {
		t.Errorf("got %+v", p)
	}
	pats := p.IgnorePatterns()
	if n := len(DefaultIgnore()); len(pats) != n+1 || pats[n] != "*.bak" {
		t.Errorf("ignore patterns not merged/deduplicated: %v", pats)
	}
}

func TestTildeExpansion(t *testing.T) {
	for in, want := range map[string]string{"~": "", "~/a/b": "/home/u/a/b", "/abs/x": "/abs/x"} {
		cfg, err := Parse(nativeTOML(strings.Replace(okPair, "~/CloudFerry", in, 1)), testEnv())
		if want == "" { // "~" is the home directory: rejected
			if err == nil || !strings.Contains(err.Error(), "home directory") {
				t.Errorf("%q: want home error, got %v", in, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := unix(cfg.Pairs[0].Local); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestDurationParsing(t *testing.T) {
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"30d", 30 * 24 * time.Hour, false},
		{"1d12h", 36 * time.Hour, false},
		{"0.5d", 12 * time.Hour, false},
		{"0", 0, false},
		{"90s", 90 * time.Second, false},
		{"2m30s", 150 * time.Second, false},
		{"-1d", 0, true},
		{"-5s", 0, true},
		{"d", 0, true},
		{"abc", 0, true},
		{"", 0, true},
		{"5", 0, true},
	}
	for _, tt := range tests {
		got, err := parseDuration(tt.in)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("parseDuration(%q) = %v, %v; want %v, err=%v", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestValidation(t *testing.T) {
	mountAt := func(m string) func(string) error {
		return func(p string) error {
			if unix(p) == m {
				return errors.New("is a mount point (fuse.rclone filesystem)")
			}
			return nil
		}
	}
	tests := []struct {
		name  string
		toml  string
		tweak func(*Env)
		want  string // substring of the error
	}{
		{name: "no pairs", toml: "[daemon]\n", want: "at least one [[pair]]"},
		{name: "empty rclone_path", toml: "[daemon]\nrclone_path = \"\"\n" + okPair, want: "rclone_path"},
		{name: "unknown top-level key", toml: okPair + "\n[extra]\nx = 1\n", want: `unknown key "extra"`},
		{name: "unknown pair key (typo)", toml: pairWith(`max_delete_percnt = 5`), want: `pair "icloud": unknown key "max_delete_percnt"`},
		{name: "unknown daemon key", toml: "[daemon]\nfoo = 1\n" + okPair, want: `daemon: unknown key "foo"`},
		{name: "missing name", toml: strings.Replace(okPair, `name = "icloud"`, "", 1), want: "pair #1: name: is required"},
		{name: "bad name uppercase", toml: strings.Replace(okPair, `"icloud"`, `"ICloud"`, 1), want: `pair "ICloud": name:`},
		{name: "bad name too long", toml: strings.Replace(okPair, `name = "icloud"`, `name = "`+strings.Repeat("a", 33)+`"`, 1), want: "name: must match"},
		{name: "duplicate names", toml: okPair + strings.Replace(okPair, "~/CloudFerry", "~/Other", 1), want: "duplicate pair name"},
		{name: "missing local", toml: strings.Replace(okPair, `local = "~/CloudFerry"`, "", 1), want: `pair "icloud": local: is required`},
		{name: "relative local", toml: strings.Replace(okPair, "~/CloudFerry", "rel/dir", 1), want: `pair "icloud": local: must be an absolute path`},
		{name: "~user local", toml: strings.Replace(okPair, "~/CloudFerry", "~bob/x", 1), want: "local: must be an absolute path"},
		{name: "local is root", toml: strings.Replace(okPair, "~/CloudFerry", "/", 1), want: "file system root"},
		{name: "local is home", toml: strings.Replace(okPair, "~/CloudFerry", "/home/u/", 1), want: "home directory itself"},
		{name: "local equals config dir", toml: strings.Replace(okPair, "~/CloudFerry", "~/.config/cloudferry", 1), want: "config directory"},
		{name: "local inside state dir", toml: strings.Replace(okPair, "~/CloudFerry", "~/.local/state/cloudferry/x", 1), want: "state directory"},
		{name: "local inside data dir (trash)", toml: strings.Replace(okPair, "~/CloudFerry", "~/.local/share/cloudferry/trash", 1), want: "data directory"},
		{name: "local contains runtime dir", toml: strings.Replace(okPair, "~/CloudFerry", "/run/user", 1), want: "runtime directory"},
		{name: "local contains config dir", toml: strings.Replace(okPair, "~/CloudFerry", "~/.config", 1), want: "config directory"},
		{name: "local is mount point", toml: okPair, tweak: func(e *Env) { e.CheckSyncDir = mountAt("/home/u/CloudFerry") }, want: "not usable as a sync folder: is a mount point (fuse.rclone filesystem)"},
		{name: "mount check error", toml: okPair, tweak: func(e *Env) {
			e.CheckSyncDir = func(string) error { return errors.New("boom") }
		}, want: "not usable as a sync folder: boom"},
		{name: "local overlap equal", toml: okPair + strings.Replace(strings.Replace(okPair, `"icloud"`, `"two"`, 1), `remote = "two"`, `remote = "other"`, 1), want: "overlaps pair"},
		{name: "local overlap nested", toml: okPair + `
[[pair]]
name = "two"
local = "~/CloudFerry/sub"
provider = "icloud"
remote = "other"
`, want: `pair "icloud": local: /home/u/CloudFerry overlaps pair "two"`},
		{name: "missing provider", toml: strings.Replace(okPair, `provider = "icloud"`, "", 1), want: "provider: is required"},
		{name: "unknown provider", toml: strings.Replace(okPair, `provider = "icloud"`, `provider = "dropbox"`, 1), want: `unknown provider "dropbox"`},
		{name: "missing remote", toml: "[daemon]\nrclone_config = \"/x/rclone.conf\"\n" + strings.Replace(okPair, `remote = "icloud"`, "", 1), want: "remote: is required when daemon.rclone_config is set"},
		{name: "remote with colon", toml: strings.Replace(okPair, `remote = "icloud"`, `remote = "icloud:"`, 1), want: "remote: invalid rclone remote"},
		{name: "remote leading space", toml: strings.Replace(okPair, `remote = "icloud"`, `remote = " x"`, 1), want: "remote: invalid"},
		{name: "remote_path empty", toml: pairWith(`remote_path = ""`), want: "allow_drive_root"},
		{name: "remote_path leading slash", toml: pairWith(`remote_path = "/x"`), want: "leading slash"},
		{name: "remote_path dotdot", toml: pairWith(`remote_path = "a/../b"`), want: `".."`},
		{name: "remote_path dot", toml: pairWith(`remote_path = "./a"`), want: `"."`},
		{name: "debounce too small", toml: pairWith(`debounce = "500ms"`), want: "debounce: must be at least 1s"},
		{name: "debounce too big", toml: pairWith(`debounce = "11m"`), want: "debounce: must be at most 10m"},
		{name: "debounce negative", toml: pairWith(`debounce = "-5s"`), want: "negative"},
		{name: "debounce garbage", toml: pairWith(`debounce = "soon"`), want: `invalid duration "soon"`},
		{name: "max_wait below debounce", toml: pairWith("debounce = \"30s\"\nmax_wait = \"10s\""), want: "max_wait: must be >= debounce"},
		{name: "max_wait default below debounce", toml: pairWith(`debounce = "5m"`), want: "max_wait: default 1m0s is less than debounce 5m0s; set max_wait explicitly"},
		{name: "max_wait zero", toml: pairWith(`max_wait = "0s"`), want: "max_wait: must be positive"},
		{name: "poll too small", toml: pairWith(`poll_interval = "10s"`), want: "poll_interval: must be at least 30s"},
		{name: "poll negative", toml: pairWith(`poll_interval = "-1m"`), want: "negative"},
		{name: "delete percent zero", toml: pairWith(`max_delete_percent = 0`), want: "max_delete_percent: must be between 1 and 99"},
		{name: "delete percent 101", toml: pairWith(`max_delete_percent = 101`), want: "max_delete_percent"},
		{name: "retention negative", toml: pairWith(`trash_retention = "-1d"`), want: "trash_retention"},
		{name: "ignore empty", toml: pairWith(`ignore = [""]`), want: "ignore: pattern must not be empty"},
		{name: "ignore bad pattern", toml: pairWith(`ignore = ["[a"]`), want: "ignore: invalid pattern"},
		{name: "ignore with slash", toml: pairWith(`ignore = ["a/b"]`), want: "must not contain '/'"},
		{name: "remote overlap equal", toml: okPair + `
[[pair]]
name = "two"
local = "~/Two"
provider = "icloud"
remote = "icloud"
`, want: "remote_path: icloud:Fedora Link overlaps"},
		{name: "remote overlap nested", toml: okPair + `
[[pair]]
name = "two"
local = "~/Two"
provider = "icloud"
remote = "icloud"
remote_path = "Fedora Link/sub"
`, want: "remote_path"},
		{name: "remote overlap with drive root", toml: okPair + `
[[pair]]
name = "two"
local = "~/Two"
provider = "icloud"
remote = "icloud"
remote_path = ""
allow_drive_root = true
`, want: "remote_path"},
		{name: "wrong type", toml: pairWith(`max_delete_percent = "x"`), want: "parse config"},
		{name: "syntax error", toml: "[[pair", want: "parse config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testEnv()
			if tt.tweak != nil {
				tt.tweak(&env)
			}
			_, err := Parse(nativeTOML(tt.toml), env)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if !strings.Contains(unix(err.Error()), tt.want) {
				t.Errorf("error %q does not contain %q", err, tt.want)
			}
		})
	}
}

func TestAcceptedEdgeCases(t *testing.T) {
	tests := []struct{ name, toml string }{
		{"drive root allowed", pairWith("remote_path = \"\"\nallow_drive_root = true")},
		{"sibling local paths not nested", okPair + `
[[pair]]
name = "two"
local = "~/CloudFerry2"
provider = "icloud"
remote = "other"
`},
		{"same remote sibling folders", okPair + `
[[pair]]
name = "two"
local = "~/Two"
provider = "icloud"
remote = "icloud"
remote_path = "CloudFerry2"
`},
		{"local near but not inside config dir", strings.Replace(okPair, "~/CloudFerry", "~/.config/cloudferry2", 1)},
		{"boundary values", pairWith("debounce = \"1s\"\nmax_wait = \"1s\"\npoll_interval = \"30s\"\nmax_delete_percent = 1")},
		{"upper bound", pairWith("debounce = \"10m\"\nmax_wait = \"10m\"")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Parse(nativeTOML(tt.toml), testEnv()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestMultipleErrorsTogether(t *testing.T) {
	_, err := Parse(nativeTOML(`
[[pair]]
name = "bad"
local = "relative"
provider = "nope"
remote = "r:"
debounce = "1ms"
max_delete_percent = 500
max_delete_percnt = 5
`), testEnv())
	if err == nil {
		t.Fatal("expected error")
	}
	msg := err.Error()
	for _, want := range []string{"unknown key", "local:", "provider:", "remote:", "debounce:", "max_delete_percent:"} {
		if !strings.Contains(msg, want) {
			t.Errorf("combined error missing %q:\n%s", want, msg)
		}
	}
	if n := strings.Count(msg, "\n") + 1; n < 6 {
		t.Errorf("expected at least 6 error lines, got %d:\n%s", n, msg)
	}
}

func TestPathsOverlapByElement(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"/a/b", "/a/b", true},
		{"/a/b/c", "/a/b", true},
		{"/a/b", "/a/b/c", true},
		{"/a/bc", "/a/b", false},
		{"/a/b", "/a/bc", false},
		{"/a", "/b", false},
		{"/", "/a", true},
	}
	for _, tt := range tests {
		if got := pathsOverlap(native(tt.a), native(tt.b)); got != tt.want {
			t.Errorf("pathsOverlap(%q,%q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
	if remoteOverlap("a/bc", "a/b") || !remoteOverlap("a/b/c", "a/b") || !remoteOverlap("", "x") {
		t.Error("remoteOverlap element semantics wrong")
	}
}

func TestDefaultIgnoreIsACopy(t *testing.T) {
	a := DefaultIgnore()
	a[0] = "changed"
	if DefaultIgnore()[0] == "changed" {
		t.Error("DefaultIgnore shares state")
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(filepath.Join(dir, "missing.toml"), testEnv())
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: want fs.ErrNotExist, got %v", err)
	}
	f := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(f, []byte(okPair), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(f, testEnv())
	if err != nil || len(cfg.Pairs) != 1 {
		t.Fatalf("Load: %v %v", cfg, err)
	}
	if err := os.WriteFile(f, []byte("[daemon]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(f, testEnv()); err == nil || !strings.Contains(err.Error(), f) {
		t.Errorf("Load error should name the file, got %v", err)
	}
}

func TestExampleConfigParses(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "packaging", "config.example.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(data, testEnv())
	if err != nil {
		t.Fatalf("example config is invalid: %v", err)
	}
	if len(cfg.Pairs) != 1 || cfg.Pairs[0].Name != "icloud" {
		t.Errorf("unexpected example content: %+v", cfg.Pairs)
	}
}

func TestRound2Validation(t *testing.T) {
	xdg := func(e *Env) {
		e.Dirs = Dirs{Home: native("/home/u"), Config: native("/c/cf"), State: native("/s/cf"), Data: native("/d/cf"), Runtime: native("/r/cf")}
	}
	tests := []struct {
		name  string
		toml  string
		tweak func(*Env)
		want  string // "" means accepted
	}{
		// item 3: ancestors of Home
		{"local /home contains home", strings.Replace(okPair, "~/CloudFerry", "/home", 1), xdg, "must not contain the home directory /home/u"},
		{"local / is root", strings.Replace(okPair, "~/CloudFerry", "/", 1), xdg, "file system root"},
		{"local inside home ok", strings.Replace(okPair, "~/CloudFerry", "~/a/b", 1), xdg, ""},
		{"local sibling of home ok", strings.Replace(okPair, "~/CloudFerry", "/home/u2", 1), xdg, ""},
		// item 4: remote_path
		{"remote_path leading space", pairWith(`remote_path = " CloudFerry"`), nil, "leading or trailing whitespace"},
		{"remote_path inner leading space", pairWith(`remote_path = "a/ b"`), nil, "leading or trailing whitespace"},
		{"remote_path inner trailing space", pairWith(`remote_path = "a /b"`), nil, "leading or trailing whitespace"},
		{"remote_path backslash", pairWith(`remote_path = "a\\b"`), nil, "backslashes"},
		{"remote_path tab", pairWith(`remote_path = "a\tb"`), nil, "control characters"},
		{"remote_path inner space ok", pairWith(`remote_path = "My Docs/x y"`), nil, ""},
		// item 5: remote
		{"remote trailing space", strings.Replace(okPair, `remote = "icloud"`, `remote = "icloud "`, 1), nil, "leading or trailing whitespace"},
		{"remote newline", strings.Replace(okPair, `remote = "icloud"`, `remote = "ic\nloud"`, 1), nil, "control characters"},
		{"remote inner space ok", strings.Replace(okPair, `remote = "icloud"`, `remote = "my cloud"`, 1), nil, ""},
		// item 2 on daemon fields
		{"rclone_path control", "[daemon]\nrclone_path = \"rc\\nlone\"\n" + okPair, nil, "daemon: rclone_path: must not contain control"},
		{"rclone_config control", "[daemon]\nrclone_config = \"/a\\tb\"\n" + okPair, nil, "daemon: rclone_config: must not contain control"},
		// item 9: rclone_config
		{"rclone_config tilde", "[daemon]\nrclone_config = \"~/rc.conf\"\n" + okPair, nil, ""},
		{"rclone_config ~user", "[daemon]\nrclone_config = \"~bob/rc.conf\"\n" + okPair, nil, "daemon: rclone_config: must be an absolute path"},
		{"rclone_config relative", "[daemon]\nrclone_config = \"rc.conf\"\n" + okPair, nil, "daemon: rclone_config: must be an absolute path"},
		{"rclone_path bare name ok", "[daemon]\nrclone_path = \"rclone\"\n" + okPair, nil, ""},
		// item 10
		{"percent 100", pairWith("max_delete_percent = 100"), nil, "must be between 1 and 99"},
		{"percent 99", pairWith("max_delete_percent = 99"), nil, ""},
		// item 11
		{"max_wait default", pairWith(`debounce = "2m"`), nil, "max_wait: default 1m0s is less than debounce 2m0s; set max_wait explicitly"},
		{"max_wait explicit", pairWith("debounce = \"2m\"\nmax_wait = \"1m\""), nil, "max_wait: must be >= debounce (2m0s)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testEnv()
			if tt.tweak != nil {
				tt.tweak(&env)
			}
			cfg, err := Parse(nativeTOML(tt.toml), env)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("want accepted, got %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(unix(err.Error()), tt.want) {
				t.Fatalf("want error containing %q, got %v (cfg %+v)", tt.want, err, cfg)
			}
		})
	}
}

func TestRcloneConfigExpanded(t *testing.T) {
	cfg, err := Parse(nativeTOML("[daemon]\nrclone_config = \"~/x/../rc.conf\"\n"+okPair), testEnv())
	if err != nil || unix(cfg.Daemon.RcloneConfig) != "/home/u/rc.conf" {
		t.Fatalf("%v %+v", err, cfg)
	}
	cfg, err = Parse(nativeTOML(okPair), testEnv())
	if err != nil || cfg.Daemon.RcloneConfig != "" {
		t.Fatalf("default must stay empty: %v %+v", err, cfg)
	}
}

func TestUnknownKeyLabels(t *testing.T) {
	two := okPair + "[[pair]]\nlocal = \"~/Two\"\nprovider = \"icloud\"\nremote = \"o\"\ntypo = 1\n"
	_, err := Parse(nativeTOML(two), testEnv())
	if err == nil || !strings.Contains(err.Error(), `pair #2: unknown key "typo"`) {
		t.Errorf("unnamed pair: %v", err)
	}
	_, err = Parse(nativeTOML("foo = 1\n"+okPair), testEnv())
	if err == nil || !strings.Contains(err.Error(), `unknown key "foo"`) {
		t.Errorf("top level: %v", err)
	}
}

func TestIgnoreEverything(t *testing.T) {
	for _, p := range []string{"*", "?*"} {
		_, err := Parse(nativeTOML(pairWith(`ignore = ["`+p+`"]`)), testEnv())
		if err == nil || !strings.Contains(err.Error(), "would ignore every file") {
			t.Errorf("%q: %v", p, err)
		}
	}
	if _, err := Parse(nativeTOML(pairWith(`ignore = ["*.bak", "a*"]`)), testEnv()); err != nil {
		t.Error(err)
	}
}

// conflicts = "newest" (default) or "keep-both" (D-051); anything else is refused.
func TestConflictsSetting(t *testing.T) {
	for extra, want := range map[string]string{"": ConflictsNewest, `conflicts = "newest"`: ConflictsNewest, `conflicts = "keep-both"`: ConflictsKeepBoth} {
		cfg, err := Parse(nativeTOML(pairWith(extra)), testEnv())
		if err != nil || cfg.Pairs[0].Conflicts != want {
			t.Errorf("%q: got %v, %v, want %s", extra, cfg, err, want)
		}
	}
	for _, bad := range []string{`conflicts = "older"`, `conflicts = ""`, `conflicts = 1`} {
		if _, err := Parse(nativeTOML(pairWith(bad)), testEnv()); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestOwnSignInProviderTakesNoRemote(t *testing.T) {
	env := testEnv()
	env.Providers = []string{"gdrive", "rclone"}
	env.OwnSignIn = map[string]string{"gdrive": "Google"}
	pair := "[[pair]]\nname = \"g\"\nlocal = \"~/G\"\nprovider = \"gdrive\"\n"
	for in, want := range map[string]string{
		pair:                         "",
		pair + "remote = \"mine\"\n": `provider "gdrive" uses CloudFerry's own Google sign-in: remove remote, or use provider "rclone" for a remote of your own`,
		"[daemon]\nrclone_config = \"~/r.conf\"\n" + pair:                        `provider "gdrive" uses CloudFerry's own Google sign-in, which does not work with daemon.rclone_config`,
		strings.Replace(pair, `"gdrive"`, `"rclone"`, 1) + "remote = \"mine\"\n": "",
	} {
		_, err := Parse(nativeTOML(in), env)
		if (want == "") != (err == nil) || (want != "" && !strings.Contains(err.Error(), want)) {
			t.Errorf("%q: %v, want %q", in, err, want)
		}
	}
}
