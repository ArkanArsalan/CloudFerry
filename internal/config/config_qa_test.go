package config

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// pairTOML builds one pair with the given local and extra lines.
func qaPair(name, local, remote, extra string) string {
	return "[[pair]]\nname = \"" + name + "\"\nlocal = \"" + local + "\"\nprovider = \"icloud\"\nremote = \"" + remote + "\"\n" + extra + "\n"
}

func qaEnvXDGElsewhere() Env {
	e := testEnv()
	e.Dirs = Dirs{Home: native("/home/u"), Config: native("/c/cloudferry"), State: native("/s/cloudferry"), Data: native("/d/cloudferry"), Runtime: native("/r/cloudferry")}
	return e
}

func TestQALocalPathTricks(t *testing.T) {
	tests := []struct {
		name, local string
		wantErr     string // "" means must be accepted
		wantLocal   string
	}{
		{"trailing slash ok", "~/x/", "", "/home/u/x"},
		{"double slash", "/home//u//x", "", "/home/u/x"},
		{"dot elements", "/home/u/./x", "", "/home/u/x"},
		{"dotdot into config", "~/x/../.config/cloudferry", "inside", ""},
		{"dotdot into state", "/home/u/x/../.local/state/cloudferry", "inside", ""},
		{"dotdot to home", "/home/u/../u", "home directory", ""},
		{"dotdot to home via tilde", "~/x/..", "home directory", ""},
		{"tilde alone", "~", "home directory", ""},
		{"tilde slash", "~/", "home directory", ""},
		{"tilde slash slash", "~//", "home directory", ""},
		{"tilde user not expanded", "~foo", "absolute", ""},
		{"tilde user slash", "~foo/x", "absolute", ""},
		{"relative", "x/y", "absolute", ""},
		{"dot", ".", "absolute", ""},
		{"whitespace only", "   ", "absolute", ""},
		{"root", "/", "root", ""},
		{"root dotdot", "/../..", "root", ""},
		{"root double slash", "//", "root", ""},
		{"parent of state", "~/.local/state", "contain", ""},
		{"parent .local", "~/.local", "contain", ""},
		{"parent .config", "~/.config", "contain", ""},
		{"inside config", "~/.config/cloudferry/sub", "inside", ""},
		{"parent of runtime", "/run/user/1000", "contain", ""},
		{"run user root", "/run", "contain", ""},
		{"/home contains state", "/home", "contain", ""},
		{"spaces and unicode", "~/Мои файлы/日本 語", "", "/home/u/Мои файлы/日本 語"},
		{"sibling with shared prefix", "~/.config/cloudferry2", "", "/home/u/.config/cloudferry2"},
		{"home sibling prefix", "/home/u2", "", "/home/u2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Parse(nativeTOML(qaPair("a", tt.local, "icloud", "")), testEnv())
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("want accepted, got %v", err)
				}
				if unix(cfg.Pairs[0].Local) != tt.wantLocal {
					t.Errorf("Local = %q want %q", cfg.Pairs[0].Local, tt.wantLocal)
				}
				return
			}
			if err == nil {
				t.Fatalf("want error containing %q, accepted as %q", tt.wantErr, cfg.Pairs[0].Local)
			}
			if !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), `pair "a": local`) {
				t.Errorf("error %q lacks %q / pair+field", err, tt.wantErr)
			}
		})
	}
}

// CheckSyncDir must see the CLEANED path, never the raw one.
func TestQAMountPointSeesCleanedPaths(t *testing.T) {
	var calls []string
	e := testEnv()
	e.CheckSyncDir = func(p string) error { calls = append(calls, p); return nil }
	in := qaPair("a", "~/x/../y//z/", "icloud", "") + qaPair("b", "rel/path", "icloud", "") + qaPair("c", "", "icloud", "")
	_, _ = Parse(nativeTOML(in), e)
	if len(calls) != 1 || unix(calls[0]) != "/home/u/y/z" {
		t.Errorf("CheckSyncDir calls = %q, want exactly [/home/u/y/z]", calls)
	}
}

// Control characters in local: a NUL or newline can never be a sane sync folder.
func TestQALocalControlChars(t *testing.T) {
	for name, lit := range map[string]string{"NUL": `/home/u/a\u0000b`, "newline": `/home/u/a\nb`, "CR": `/home/u/a\rb`} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse(nativeTOML(qaPair("a", lit, "icloud", "")), testEnv()); err == nil {
				t.Errorf("local with %s accepted; later syscalls will fail or truncate (NUL) and it is likely a typo", name)
			}
		})
	}
}

func TestQAVeryLongLocal(t *testing.T) {
	long := "/home/u/" + strings.Repeat("a/", 3000) + "z"
	cfg, err := Parse(nativeTOML(qaPair("a", long, "icloud", "")), testEnv())
	if err != nil {
		t.Fatalf("long path rejected: %v", err) // acceptable either way; note PATH_MAX
	}
	t.Logf("accepted %d-byte path (PATH_MAX is 4096; not checked)", len(cfg.Pairs[0].Local))
}

// Local must not be an ancestor of Home (e.g. /home) even when CloudFerry's
// dirs are elsewhere (XDG_*_HOME overridden). Syncing the parent of $HOME
// pulls in the whole home directory.
func TestQALocalContainingHomeWithXDGElsewhere(t *testing.T) {
	for _, l := range []string{"/home", "/"} {
		if _, err := Parse(nativeTOML(qaPair("a", l, "icloud", "")), qaEnvXDGElsewhere()); err == nil {
			t.Errorf("local %q (ancestor of Home) accepted when XDG dirs live elsewhere", l)
		}
	}
}

func TestQADirsOddEntries(t *testing.T) {
	e := testEnv()
	e.Dirs.State = native("/home/u/.local/state/cloudferry/") // trailing slash
	e.Dirs.Config = native("/home/u/x/../.config/cloudferry") // un-cleaned
	for _, l := range []string{"~/.local/state/cloudferry", "~/.config/cloudferry"} {
		if _, err := Parse(nativeTOML(qaPair("a", l, "icloud", "")), e); err == nil {
			t.Errorf("%s accepted with un-cleaned Dirs", l)
		}
	}
	// D-022: empty Dirs entries and an empty Home are now an internal error
	// (previously skipped / tolerated).
	e = testEnv()
	e.Dirs = Dirs{Home: native("/home/u")}
	if _, err := Parse(nativeTOML(qaPair("a", "~/ok", "icloud", "")), e); err == nil || !strings.Contains(err.Error(), "internal error") {
		t.Errorf("empty Dirs entries must be refused: %v", err)
	}
	e.Dirs.Home = ""
	for _, l := range []string{"~/ok", "/abs/ok"} {
		if _, err := Parse(nativeTOML(qaPair("a", l, "icloud", "")), e); err == nil {
			t.Errorf("%s with empty Home accepted", l)
		}
	}
}

func TestQAOverlaps(t *testing.T) {
	two := func(l1, l2, r1, r2, x1, x2 string) string {
		return qaPair("a", l1, r1, x1) + qaPair("b", l2, r2, x2)
	}
	tests := []struct {
		name    string
		in      string
		wantErr string
	}{
		{"local /a/b vs /a/bc ok", two("/a/b", "/a/bc", "r1", "r2", "", ""), ""},
		{"local /a/b vs /a/b/ equal", two("/a/b", "/a/b/", "r1", "r2", "", ""), "overlaps"},
		{"local nested", two("/a/b", "/a/b/c", "r1", "r2", "", ""), "overlaps"},
		{"local nested reversed", two("/a/b/c", "/a/b", "r1", "r2", "", ""), "overlaps"},
		{"local nested via dotdot", two("/a/b", "/a/x/../b/c", "r1", "r2", "", ""), "overlaps"},
		{"different remotes same path ok", two("/a", "/b", "r1", "r2", "", ""), ""},
		{"same remote default path equal", two("/a", "/b", "r", "r", "", ""), "remote_path"},
		{"same remote Docs vs Docs/Work", two("/a", "/b", "r", "r", `remote_path = "Docs"`, `remote_path = "Docs/Work"`), "remote_path"},
		{"same remote Docs/Work vs Docs", two("/a", "/b", "r", "r", `remote_path = "Docs/Work"`, `remote_path = "Docs"`), "remote_path"},
		{"same remote Docs vs Docs2 ok", two("/a", "/b", "r", "r", `remote_path = "Docs"`, `remote_path = "Docs2"`), ""},
		{"drive root vs normal", two("/a", "/b", "r", "r", "remote_path = \"\"\nallow_drive_root = true", `remote_path = "X"`), "remote_path"},
		{"normal vs drive root", two("/a", "/b", "r", "r", `remote_path = "X"`, "remote_path = \"\"\nallow_drive_root = true"), "remote_path"},
		{"two drive roots on different remotes ok", two("/a", "/b", "r", "q", "remote_path = \"\"\nallow_drive_root = true", "remote_path = \"\"\nallow_drive_root = true"), ""},
		{"remote_path trailing slash equals", two("/a", "/b", "r", "r", `remote_path = "Docs/"`, `remote_path = "Docs"`), "remote_path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(nativeTOML(tt.in), testEnv())
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("want ok: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("want %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestQAFirstAndThirdOverlap(t *testing.T) {
	in := qaPair("a", "/x/one", "r1", "") + qaPair("b", "/x/two", "r2", "") + qaPair("c", "/x/one/deep", "r3", "")
	_, err := Parse(nativeTOML(in), testEnv())
	if err == nil || !strings.Contains(err.Error(), `pair "a": local`) || !strings.Contains(err.Error(), `pair "c"`) {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), `pair "b"`) {
		t.Errorf("b falsely implicated: %v", err)
	}
}

func TestQARemotePathVariants(t *testing.T) {
	tests := []struct {
		in      string // TOML basic-string content
		want    string
		wantErr bool
	}{
		{"/CloudFerry", "", true},
		{"CloudFerry/", "CloudFerry", false},
		{"a//b", "a/b", false},
		{"a/./b", "", true},
		{"a/../b", "", true},
		{"..", "", true},
		{".", "", true},
		{"./", "", true},
		{"a/..", "", true},
		{"a\\nb", "", true},
		{"a\\u0000b", "", true},
		{"/", "", true},
		{"//", "", true},
		{"Мой Диск/日本", "Мой Диск/日本", false},
		{"a b/c d", "a b/c d", false},
		{"...", "...", false}, // legal folder name
		{"a/.../b", "a/.../b", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			cfg, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `remote_path = "`+tt.in+`"`)), testEnv())
			if tt.wantErr {
				if err == nil {
					t.Fatalf("accepted as %q", cfg.Pairs[0].RemotePath)
				}
				if !strings.Contains(err.Error(), `pair "a": remote_path`) {
					t.Errorf("error does not name pair+field: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Pairs[0].RemotePath != tt.want {
				t.Errorf("got %q want %q", cfg.Pairs[0].RemotePath, tt.want)
			}
		})
	}
}

func TestQARemotePathSoftCases(t *testing.T) {
	for _, in := range []string{`a\\b`, " a", "a "} {
		cfg, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `remote_path = "`+in+`"`)), testEnv())
		t.Logf("remote_path %q: err=%v (accepted verbatim=%v)", in, err, err == nil && cfg.Pairs[0].RemotePath == in)
	}
}

func TestQAEmptyRemotePath(t *testing.T) {
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `remote_path = ""`)), testEnv()); err == nil {
		t.Error(`"" accepted without allow_drive_root`)
	}
	cfg, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", "remote_path = \"\"\nallow_drive_root = true")), testEnv())
	if err != nil || cfg.Pairs[0].RemotePath != "" {
		t.Errorf("drive root: %v %+v", err, cfg)
	}
	// allow_drive_root alone must not change the default path.
	cfg, err = Parse(nativeTOML(qaPair("a", "/a", "icloud", "allow_drive_root = true")), testEnv())
	if err != nil || cfg.Pairs[0].RemotePath != "Fedora Link" {
		t.Errorf("allow_drive_root must not alter default: %v %+v", err, cfg)
	}
}

func TestQARemoteNames(t *testing.T) {
	for _, r := range []string{"icloud:", "ic:loud", ":icloud", " icloud", "a/b", "a\\nb"} {
		if _, err := Parse(nativeTOML(qaPair("a", "/a", r, "")), testEnv()); err == nil {
			t.Errorf("remote %q accepted", r)
		}
	}
	// trailing space: rclone itself rejects remote names with trailing spaces
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "icloud ", "")), testEnv()); err == nil {
		t.Errorf("remote with trailing space accepted (rclone rejects trailing space in remote names)")
	}
}

func TestQAPairNames(t *testing.T) {
	good := []string{"a", "0", "a-b_c", strings.Repeat("a", 32)}
	bad := []string{"", "A", "-a", "_a", strings.Repeat("a", 33), "a b", "a.b", "é", "a\\n", "a/b"}
	for _, n := range good {
		if _, err := Parse(nativeTOML(qaPair(n, "/a", "icloud", "")), testEnv()); err != nil {
			t.Errorf("name %q rejected: %v", n, err)
		}
	}
	for _, n := range bad {
		if _, err := Parse(nativeTOML(qaPair(n, "/a", "icloud", "")), testEnv()); err == nil {
			t.Errorf("name %q accepted", n)
		}
	}
	// "a\n" (trailing newline) must not slip through $ in the regexp
	if _, err := Parse(nativeTOML("[[pair]]\nname = \"a\\n\"\nlocal=\"/a\"\nprovider=\"icloud\"\nremote=\"r\"\n"), testEnv()); err == nil {
		t.Error("name with trailing newline accepted")
	}
}

func TestQATOMLEdgeCases(t *testing.T) {
	ok := qaPair("a", "/a", "icloud", "")
	tests := []struct {
		name, in string
		wantErr  bool
	}{
		{"empty file", "", true},
		{"only daemon", "[daemon]\nrclone_path=\"x\"\n", true},
		{"single table [pair]", "[pair]\nname=\"a\"\nlocal=\"/a\"\nprovider=\"icloud\"\nremote=\"r\"\n", true},
		{"duplicate key", ok + "name = \"b\"\n", true},
		{"duplicate daemon table", "[daemon]\n[daemon]\n" + ok, true},
		{"number for string", ok + "remote_path = 5\n", true},
		{"string for percent", ok + "max_delete_percent = \"25\"\n", true},
		{"float percent", ok + "max_delete_percent = 25.5\n", true},
		{"negative percent", ok + "max_delete_percent = -1\n", true},
		{"zero percent", ok + "max_delete_percent = 0\n", true},
		{"101 percent", ok + "max_delete_percent = 101\n", true},
		{"huge percent", ok + "max_delete_percent = 99999999999999999999\n", true},
		{"int64 max percent", ok + "max_delete_percent = 9223372036854775807\n", true},
		{"duration as int", ok + "debounce = 5\n", true},
		{"unknown pair key", ok + "max_delete_percnt = 100\n", true},
		{"unknown daemon key", "[daemon]\nrclone_pth=\"x\"\n" + ok, true},
		{"unknown top key", "foo = 1\n" + ok, true},
		{"unknown table", "[other]\nx=1\n" + ok, true},
		{"unknown subtable of pair", ok + "[pair.sub]\nx=1\n", true},
		{"unknown subtable of daemon", "[daemon.x]\ny=1\n" + ok, true},
		{"UTF-8 BOM", "\xEF\xBB\xBF" + ok, false},
		{"CRLF", strings.ReplaceAll(ok, "\n", "\r\n"), false},
		{"invalid UTF-8", ok + "remote_path = \"a\xffb\"\n", true},
		{"comments only", "# nothing\n", true},
		{"bool for allow_drive_root string", ok + "allow_drive_root = \"true\"\n", true},
		{"ignore not array", ok + "ignore = \"*.bak\"\n", true},
		{"ignore array of ints", ok + "ignore = [1]\n", true},
		{"inline table pair array", "pair = [{name=\"a\", local=\"/a\", provider=\"icloud\", remote=\"r\"}]\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(nativeTOML(tt.in), testEnv())
			if tt.wantErr != (err != nil) {
				t.Fatalf("wantErr=%v got %v", tt.wantErr, err)
			}
		})
	}
}

func TestQATypoDoesNotFallBackToDefault(t *testing.T) {
	_, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", "max_delete_percnt = 100")), testEnv())
	if err == nil || !strings.Contains(err.Error(), "max_delete_percnt") {
		t.Fatalf("typo must be reported by name: %v", err)
	}
}

// Unknown-key errors should say which table they are in. The message is
// "unknown key \"pair.max_delete_percnt\"" - for several pairs the user cannot
// tell which one.
func TestQAUnknownKeyIdentifiesPair(t *testing.T) {
	in := qaPair("a", "/a", "icloud", "") + qaPair("b", "/b", "icloud2", "typo = 1")
	_, err := Parse(nativeTOML(in), testEnv())
	if err == nil {
		t.Fatal("accepted")
	}
	if !strings.Contains(err.Error(), `b`) || !strings.Contains(err.Error(), "pair #2") && !strings.Contains(err.Error(), `"b"`) {
		t.Errorf("unknown key error does not identify which pair: %v", err)
	}
}

func TestQAMaxDeletePercentBoundaries(t *testing.T) {
	for _, v := range []string{"1", "25", "99"} {
		cfg, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", "max_delete_percent = "+v)), testEnv())
		if err != nil {
			t.Errorf("%s rejected: %v", v, err)
		} else {
			t.Logf("max_delete_percent=%s accepted (value %d)", v, cfg.Pairs[0].MaxDeletePercent)
		}
	}
	// Round 2 decision: 100 would disable the delete guard, so it is rejected.
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", "max_delete_percent = 100")), testEnv()); err == nil {
		t.Error("max_delete_percent = 100 accepted")
	}
}

func TestQADurations(t *testing.T) {
	// trash_retention is the unbounded field so parseDuration is probed directly.
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"0", 0, true}, // D-022: zero is rejected, "forever" is the spelling
		{"0s", 0, true},
		{"0d", 0, true},
		{"forever", 0, false},
		{"Forever", 0, true},
		{"23h59m59s", 0, true},
		{"24h", 24 * time.Hour, false},
		{"1440m", 24 * time.Hour, false},
		{"1m", 0, true}, // "m" is minutes
		{"30m", 0, true},
		{"-5s", 0, true},
		{"-1d", 0, true},
		{"-0", 0, true},
		{"5", 0, true},
		{"5 s", 0, true},
		{"1d", 24 * time.Hour, false},
		{"1.5d", 36 * time.Hour, false},
		{"1d12h", 36 * time.Hour, false},
		{"d", 0, true},
		{"1dd", 0, true},
		{"1h1d", 0, true},
		{"30D", 0, true},
		{" 30d", 0, true},
		{"30d ", 0, true},
		{"", 0, true},
		{"999999999d", 0, true},
		{"36500d", 36500 * 24 * time.Hour, false},
		{"36501d", 0, true},
		{"36500d2562047h", 0, true}, // sum overflows int64
		{"2562047h", 2562047 * time.Hour, false},
		{"2562048h", 0, true},
		{"1d-1h", 0, true},
		{"1d+1h", 25 * time.Hour, false},
		{"NaNd", 0, true},
		{"nand", 0, true},
		{"Infd", 0, true},
		{"1e1d", 0, true}, // exponent notation is surprising; flag if accepted
		{"0x1p3d", 0, true},
		{"+5d", 5 * 24 * time.Hour, false},
		{"1_0d", 0, true},
		{"1d1d", 0, true},
		{".5d", 0, true}, // 12h is below the 24h minimum
		{"1.d", 24 * time.Hour, false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			cfg, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `trash_retention = "`+tt.in+`"`)), testEnv())
			if tt.wantErr {
				if err == nil {
					t.Fatalf("accepted as %v", cfg.Pairs[0].TrashRetention)
				}
				if !strings.Contains(err.Error(), `pair "a": trash_retention`) {
					t.Errorf("error does not name pair+field: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Pairs[0].TrashRetention; got != tt.want {
				t.Errorf("got %v want %v", got, tt.want)
			}
			if cfg.Pairs[0].TrashForever != (tt.in == "forever") {
				t.Errorf("TrashForever = %v", cfg.Pairs[0].TrashForever)
			}
			if cfg.Pairs[0].TrashRetention < 0 {
				t.Errorf("negative retention produced")
			}
		})
	}
}

func TestQATimingBoundaries(t *testing.T) {
	tests := []struct {
		name, extra string
		wantErr     bool
	}{
		{"debounce 1s", `debounce="1s"`, false},
		{"debounce 999ms", `debounce="999ms"`, true},
		{"debounce 1ns below min", `debounce="999999999ns"`, true},
		{"debounce 0", `debounce="0"`, true},
		{"debounce 10m", "debounce=\"10m\"\nmax_wait=\"10m\"", false},
		{"debounce 10m1ns", "debounce=\"10m0.000000001s\"\nmax_wait=\"1h\"", true},
		{"debounce 600s", "debounce=\"600s\"\nmax_wait=\"1h\"", false},
		{"poll 30s", `poll_interval="30s"`, false},
		{"poll 29s", `poll_interval="29s"`, true},
		{"poll 29.999999999s", `poll_interval="29.999999999s"`, true},
		{"poll huge ok", `poll_interval="7d"`, false},
		{"max_wait == debounce", "debounce=\"10s\"\nmax_wait=\"10s\"", false},
		{"max_wait 1ns < debounce", "debounce=\"10s\"\nmax_wait=\"9.999999999s\"", true},
		{"max_wait 0", `max_wait="0"`, true},
		{"max_wait negative", `max_wait="-1s"`, true},
		{"max_wait below default debounce", `max_wait="4s"`, true},
		{"max_wait == default debounce", `max_wait="5s"`, false},
		{"debounce above default max_wait", `debounce="2m"`, true},
		{"max_wait days", `max_wait="1d"`, false},
		{"trash 0 rejected", `trash_retention="0"`, true},
		{"trash forever", `trash_retention="forever"`, false},
		{"trash 23h rejected", `trash_retention="23h"`, true},
		{"trash 24h", `trash_retention="24h"`, false},
		{"trash negative", `trash_retention="-1h"`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", tt.extra)), testEnv())
			if tt.wantErr != (err != nil) {
				t.Fatalf("wantErr=%v got %v", tt.wantErr, err)
			}
		})
	}
	// an invalid debounce must not cascade into a bogus max_wait error
	_, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", "debounce=\"1ms\"")), testEnv())
	if err == nil || strings.Contains(err.Error(), "max_wait") {
		t.Errorf("cascade: %v", err)
	}
}

func TestQAIgnorePatterns(t *testing.T) {
	d := DefaultIgnore()
	for _, w := range []string{".~lock.*", "~$*", "*.swp", "*.swx", "*~", ".goutputstream-*", "*.part", "*.crdownload", "*.tmp", ".DS_Store", ".Trash-*", ".cloudferry-*"} {
		found := false
		for _, p := range d {
			found = found || p == w
		}
		if !found {
			t.Errorf("builtin %q missing", w)
		}
	}
	d[0] = "MUTATED"
	if DefaultIgnore()[0] == "MUTATED" {
		t.Error("DefaultIgnore returns shared slice")
	}
	// all builtin patterns valid
	for _, p := range DefaultIgnore() {
		if _, err := pathMatch(p); err != nil {
			t.Errorf("builtin %q invalid: %v", p, err)
		}
	}
	cfg, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `ignore=["*.bak","*.tmp","*.bak"]`)), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Pairs[0].IgnorePatterns()
	seen := map[string]int{}
	for _, p := range got {
		seen[p]++
	}
	for p, n := range seen {
		if n > 1 {
			t.Errorf("%q duplicated", p)
		}
	}
	if seen["*.bak"] != 1 || len(got) != len(DefaultIgnore())+1 {
		t.Errorf("got %v", got)
	}
	got[0] = "X"
	if cfg.Pairs[0].IgnorePatterns()[0] == "X" {
		t.Error("IgnorePatterns shares storage")
	}
	for _, bad := range []string{`[`, `[a-`, `\\`, `a[`, `[]a]x[`, ``} {
		if _, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `ignore=["`+bad+`"]`)), testEnv()); err == nil {
			t.Errorf("bad pattern %q accepted", bad)
		} else if !strings.Contains(err.Error(), `pair "a": ignore`) {
			t.Errorf("error does not name pair+field: %v", err)
		}
	}
	// Patterns that would hide everything.
	for _, p := range []string{"*", "?*", "**", "[!x]*"} {
		_, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `ignore=["`+p+`"]`)), testEnv())
		t.Logf("catch-all pattern %q: err=%v", p, err)
		if err == nil && p == "*" {
			t.Errorf("pattern %q ignores every file: sync would silently do nothing; reject or warn", p)
		}
	}
	// whitespace-only pattern
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `ignore=[" "]`)), testEnv()); err != nil {
		t.Logf("whitespace pattern rejected: %v", err)
	}
	// pattern that would match the marker/dir names of other features
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "icloud", `ignore=["*.swp"]`)), testEnv()); err != nil {
		t.Errorf("duplicate of builtin must be accepted: %v", err)
	}
}

func pathMatch(p string) (bool, error) { return pathMatchImpl(p) }

func TestQAErrorQuality(t *testing.T) {
	// every problem together, all naming pair + field
	in := `
[[pair]]
name = "A"
local = "rel"
provider = "nope"
remote = "x:y"
remote_path = "/abs"
debounce = "1ms"
max_wait = "x"
poll_interval = "1s"
max_delete_percent = 500
trash_retention = "-1d"
ignore = ["["]
[[pair]]
local = "/"
provider = "icloud"
remote = "r"
`
	_, err := Parse(nativeTOML(in), testEnv())
	if err == nil {
		t.Fatal("accepted")
	}
	s := err.Error()
	for _, w := range []string{`pair "A": name`, `pair "A": local`, `pair "A": provider`, `pair "A": remote:`, `pair "A": remote_path`,
		`pair "A": debounce`, `pair "A": max_wait`, `pair "A": poll_interval`, `pair "A": max_delete_percent`,
		`pair "A": trash_retention`, `pair "A": ignore`, `pair #2: name`, `pair #2: local`} {
		if !strings.Contains(s, w) {
			t.Errorf("missing %q in:\n%s", w, s)
		}
	}
	// no unnamed pair ever shows up as pair ""
	if strings.Contains(s, `pair ""`) {
		t.Errorf("unnamed pair printed as pair \"\":\n%s", s)
	}
}

// Overlap/duplicate errors for unnamed pairs must still be identifiable.
func TestQAUnnamedPairsInCrossChecks(t *testing.T) {
	in := "[[pair]]\nlocal=\"/a\"\nprovider=\"icloud\"\nremote=\"r\"\n[[pair]]\nlocal=\"/a\"\nprovider=\"icloud\"\nremote=\"r\"\n"
	_, err := Parse(nativeTOML(in), testEnv())
	if err == nil {
		t.Fatal("accepted")
	}
	if strings.Contains(err.Error(), `pair ""`) {
		t.Errorf("cross-check error labels unnamed pairs as pair \"\" (unidentifiable):\n%v", err)
	}
}

func TestQADuplicateNames(t *testing.T) {
	in := qaPair("a", "/a", "r1", "") + qaPair("a", "/b", "r2", "") + qaPair("a", "/c", "r3", "")
	_, err := Parse(nativeTOML(in), testEnv())
	if err == nil || strings.Count(err.Error(), "duplicate") != 1 {
		t.Errorf("want one duplicate error, got %v", err)
	}
}

func TestQAProviders(t *testing.T) {
	e := testEnv()
	e.Providers = nil
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "r", "")), e); err == nil {
		t.Error("accepted with empty provider list")
	}
	in := strings.Replace(qaPair("a", "/a", "r", ""), `"icloud"`, `"ICLOUD"`, 1)
	if _, err := Parse(nativeTOML(in), testEnv()); err == nil {
		t.Error("provider matching must be case-sensitive/exact")
	}
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "r", "")), testEnv()); err != nil {
		t.Error(err)
	}
}

func TestQAMountPoint(t *testing.T) {
	e := testEnv()
	e.CheckSyncDir = func(string) error { return errors.New("is a mount point") }
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "r", "")), e); err == nil || !strings.Contains(err.Error(), `pair "a": local`) {
		t.Errorf("mount: %v", err)
	}
	e.CheckSyncDir = func(string) error { return errors.New("boom") }
	if _, err := Parse(nativeTOML(qaPair("a", "/a", "r", "")), e); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Errorf("mount error: %v", err)
	}
}

// Symlinks: Parse never touches the filesystem, so a symlink local that
// resolves to Home / State / another pair's folder passes validation. The
// runtime re-check (CheckLocal on the resolved path) belongs to T-0.1.8.
func TestQASymlinkLocalsNotResolved(t *testing.T) {
	t.Skip("carry-over T-0.1.8: runtime EvalSymlinks re-check")
}

// Parse must not read the filesystem: a Home/State that does not exist, and
// a cwd-relative lookalike, make no difference. Also checks no files appear.
func TestQAParseDoesNotTouchFS(t *testing.T) {
	dir := t.TempDir()
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	e := testEnv()
	e.Dirs.Home = filepath.Join(dir, "nonexistent-home")
	if _, err := Parse(nativeTOML(qaPair("a", "~/CloudFerry", "r", "")), e); err != nil {
		t.Fatal(err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 0 {
		t.Errorf("Parse created %v", ents)
	}
}

func TestQALoad(t *testing.T) {
	dir := t.TempDir()
	_, err := Load(filepath.Join(dir, "missing.toml"), testEnv())
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	// a directory instead of a file
	if _, err := Load(dir, testEnv()); err == nil {
		t.Error("directory accepted")
	}
	bad := filepath.Join(dir, "bad.toml")
	os.WriteFile(bad, []byte("x = = 1"), 0o600)
	if _, err := Load(bad, testEnv()); err == nil || !strings.Contains(err.Error(), bad) {
		t.Errorf("syntax error must name file: %v", err)
	}
	inv := filepath.Join(dir, "inv.toml")
	os.WriteFile(inv, nativeTOML(qaPair("a", "rel", "r", "")), 0o600)
	if _, err := Load(inv, testEnv()); err == nil || !strings.Contains(err.Error(), inv) || !strings.Contains(err.Error(), "local") {
		t.Errorf("validation error must name file and field: %v", err)
	}
	// file with no read permission
	np := filepath.Join(dir, "noperm.toml")
	os.WriteFile(np, nativeTOML(qaPair("a", "/a", "r", "")), 0o000)
	if canDenyRead && os.Geteuid() != 0 {
		if _, err := Load(np, testEnv()); err == nil || !errors.Is(err, os.ErrPermission) {
			t.Errorf("perm: %v", err)
		}
	}
	// load of a good file works and is not shared between calls
	good := filepath.Join(dir, "good.toml")
	os.WriteFile(good, nativeTOML(qaPair("a", "/a", "r", "")), 0o600)
	if _, err := Load(good, testEnv()); err != nil {
		t.Error(err)
	}
	// parse errors name the file but toml errors contain line numbers
	if _, err := Load(bad, testEnv()); err != nil {
		t.Logf("syntax error text: %v", err)
	}
}

func TestQADaemon(t *testing.T) {
	cfg, err := Parse(nativeTOML("[daemon]\n"+qaPair("a", "/a", "r", "")), testEnv())
	if err != nil || cfg.Daemon.RclonePath != "rclone" {
		t.Errorf("%v %+v", err, cfg)
	}
	if _, err := Parse(nativeTOML("[daemon]\nrclone_path=\"\"\n"+qaPair("a", "/a", "r", "")), testEnv()); err == nil {
		t.Error("empty rclone_path accepted")
	}
	// rclone_config is not ~-expanded: record what it does
	cfg, err = Parse(nativeTOML("[daemon]\nrclone_config=\"~/rc.conf\"\n"+qaPair("a", "/a", "r", "")), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("rclone_config %q passed verbatim (a literal '~' dir would be used by rclone)", cfg.Daemon.RcloneConfig)
	if strings.HasPrefix(cfg.Daemon.RcloneConfig, "~") {
		t.Errorf("rclone_config=\"~/rc.conf\" kept as literal ~ : users will expect expansion (or a rejection)")
	}
}

func pathMatchImpl(p string) (bool, error) { return path.Match(p, "") }

func TestQAExampleMatchesDefaults(t *testing.T) {
	b, err := os.ReadFile("../../packaging/config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"rclone_path", "rclone_config", "name", "local", "provider", "remote", "remote_path", "allow_drive_root",
		"debounce", "max_wait", "poll_interval", "max_delete_percent", "trash_retention", "ignore"} {
		if !strings.Contains(string(b), k) {
			t.Errorf("example does not document %q", k)
		}
	}
	ex, err := Parse(b, testEnv())
	if err != nil {
		t.Fatal(err)
	}
	def, err := Parse(nativeTOML(okPair), testEnv())
	if err != nil {
		t.Fatal(err)
	}
	e, d := ex.Pairs[0], def.Pairs[0]
	if e.RemotePath != d.RemotePath || e.Debounce != d.Debounce || e.MaxWait != d.MaxWait || e.PollInterval != d.PollInterval ||
		e.MaxDeletePercent != d.MaxDeletePercent || e.TrashRetention != d.TrashRetention || e.AllowDriveRoot {
		t.Errorf("example values differ from defaults:\n%+v\n%+v", e, d)
	}
	if ex.Daemon != def.Daemon {
		t.Errorf("daemon differs: %+v %+v", ex.Daemon, def.Daemon)
	}
}
