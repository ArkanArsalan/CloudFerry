package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func tomlTags(t *testing.T, v any) []string {
	t.Helper()
	rt := reflect.TypeOf(v)
	var out []string
	for i := 0; i < rt.NumField(); i++ {
		out = append(out, rt.Field(i).Tag.Get("toml"))
	}
	sort.Strings(out)
	return out
}

func sorted(s []string) []string {
	c := append([]string(nil), s...)
	sort.Strings(c)
	return c
}

func TestKeyListsMatchStructTags(t *testing.T) {
	for _, tt := range []struct {
		name string
		list []string
		v    any
	}{
		{"top", topKeys, rawConfig{}}, {"daemon", daemonKeys, rawDaemon{}}, {"pair", pairKeys, rawPair{}},
	} {
		if got := tomlTags(t, tt.v); !reflect.DeepEqual(got, sorted(tt.list)) {
			t.Errorf("%s: key list %v != struct tags %v", tt.name, sorted(tt.list), got)
		}
	}
}

func TestEnvIncomplete(t *testing.T) {
	tests := []struct {
		name  string
		tweak func(*Env)
		want  string
	}{
		{"empty env", func(e *Env) { *e = Env{} }, "env.Dirs.Home is not set"},
		{"no home", func(e *Env) { e.Dirs.Home = "" }, "env.Dirs.Home is not set"},
		{"no config", func(e *Env) { e.Dirs.Config = "" }, "env.Dirs.Config is not set"},
		{"no state", func(e *Env) { e.Dirs.State = "" }, "env.Dirs.State is not set"},
		{"no data", func(e *Env) { e.Dirs.Data = "" }, "env.Dirs.Data is not set"},
		{"no runtime", func(e *Env) { e.Dirs.Runtime = "" }, "env.Dirs.Runtime is not set"},
		{"relative home", func(e *Env) { e.Dirs.Home = "home/u" }, "env.Dirs.Home is not an absolute path"},
		{"relative runtime", func(e *Env) { e.Dirs.Runtime = "run" }, "env.Dirs.Runtime is not an absolute path"},
		{"nil checker", func(e *Env) { e.CheckSyncDir = nil }, "env.CheckSyncDir is not set"},
		{"no providers", func(e *Env) { e.Providers = nil }, "env.Providers is empty"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := testEnv()
			tt.tweak(&e)
			cfg, err := Parse(nativeTOML(okPair), e)
			if err == nil || cfg != nil {
				t.Fatalf("accepted: %v", cfg)
			}
			if !strings.HasPrefix(err.Error(), "config: internal error: ") || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
			var ve *ValidationError
			if errors.As(err, &ve) {
				t.Error("an incomplete Env is a programming error, not a ValidationError")
			}
		})
	}
	if _, err := Parse(nativeTOML(okPair), testEnv()); err != nil {
		t.Fatal(err)
	}
}

func TestTrashRetentionRules(t *testing.T) {
	cfg, err := Parse(nativeTOML(okPair), testEnv())
	if err != nil || cfg.Pairs[0].TrashForever || cfg.Pairs[0].TrashRetention != 30*24*time.Hour {
		t.Fatalf("default: %v %+v", err, cfg)
	}
	cfg, err = Parse(nativeTOML(pairWith(`trash_retention = "forever"`)), testEnv())
	if err != nil || !cfg.Pairs[0].TrashForever || cfg.Pairs[0].TrashRetention != 0 {
		t.Fatalf("forever: %v %+v", err, cfg)
	}
	for _, v := range []string{"0", "0s", "0d"} {
		_, err := Parse(nativeTOML(pairWith(`trash_retention = "`+v+`"`)), testEnv())
		if err == nil || !strings.Contains(err.Error(), `use "forever" to keep trash indefinitely`) {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"1s", "1m", "30m", "23h", "23h59m59s", "0.5d", "1h"} {
		_, err := Parse(nativeTOML(pairWith(`trash_retention = "`+v+`"`)), testEnv())
		if err == nil || !strings.Contains(err.Error(), `must be at least 24h (use "d" for days; "m" means minutes)`) {
			t.Errorf("%q: %v", v, err)
		}
	}
	for _, v := range []string{"24h", "1d", "30d", "36500d"} {
		if _, err := Parse(nativeTOML(pairWith(`trash_retention = "`+v+`"`)), testEnv()); err != nil {
			t.Errorf("%q: %v", v, err)
		}
	}
}

func TestTrashExpired(t *testing.T) {
	ret := Pair{TrashRetention: 48 * time.Hour}
	forever := Pair{TrashForever: true}
	tests := []struct {
		name string
		p    Pair
		age  time.Duration
		want bool
	}{
		{"younger", ret, 47 * time.Hour, false},
		{"exactly equal does not expire", ret, 48 * time.Hour, false},
		{"one ns older expires", ret, 48*time.Hour + 1, true},
		{"much older", ret, 1000 * time.Hour, true},
		{"zero age", ret, 0, false},
		{"forever, zero age", forever, 0, false},
		{"forever, huge age", forever, 1<<63 - 1, false},
	}
	for _, tt := range tests {
		if got := tt.p.TrashExpired(tt.age); got != tt.want {
			t.Errorf("%s: got %v want %v", tt.name, got, tt.want)
		}
	}
}

func TestUnknownKeysExactCase(t *testing.T) {
	tests := []struct {
		name, toml, want string
		count            int // expected number of "unknown key" reports
	}{
		{"[[Pair]] after [[pair]]", okPair + strings.Replace(strings.Replace(okPair, "[[pair]]", "[[Pair]]", 1), "~/CloudFerry", "~/Two", 1), `unknown key "Pair"`, 1},
		{"[[Pair]] alone", strings.Replace(okPair, "[[pair]]", "[[Pair]]", 1), `unknown key "Pair"`, 1},
		{"[Daemon]", "[Daemon]\nrclone_path=\"x\"\n" + okPair, `unknown key "Daemon"`, 1},
		{"RCLONE_PATH", "[daemon]\nRCLONE_PATH = \"x\"\n" + okPair, `daemon: unknown key "RCLONE_PATH"`, 1},
		{"Max_Delete_Percent", pairWith(`Max_Delete_Percent = 5`), `pair "icloud": unknown key "Max_Delete_Percent"`, 1},
		{"capital Name", strings.Replace(okPair, "name =", "Name =", 1), `unknown key "Name"`, 1},
		{"nested unknown table once", "[foo]\na = 1\n[foo.bar]\nb = 2\n" + okPair, `unknown key "foo"`, 1},
		{"unknown pair subtable once", okPair + "[pair.sub]\nk = 1\n[pair.sub.deeper]\nz = 1\n", `pair "icloud": unknown key "sub"`, 1},
		{"unknown daemon subtable once", "[daemon.sub]\nk = 1\n[daemon.sub.deeper]\nz = 1\n" + okPair, `daemon: unknown key "sub"`, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(nativeTOML(tt.toml), testEnv())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("want %q, got %v", tt.want, err)
			}
			if n := strings.Count(err.Error(), "unknown key"); n != tt.count {
				t.Errorf("%d unknown-key reports, want %d: %v", n, tt.count, err)
			}
		})
	}
}

func TestPairShape(t *testing.T) {
	for name, in := range map[string]string{
		"table":            "[pair]\nname = \"a\"\nlocal = \"/a\"\nprovider = \"icloud\"\nremote = \"r\"\n",
		"string":           "pair = \"x\"\n",
		"integer":          "pair = 5\n",
		"array of strings": "pair = [\"a\", \"b\"]\n",
		"mixed array":      "pair = [{name=\"a\", local=\"/a\", provider=\"icloud\", remote=\"r\"}, 3]\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(nativeTOML(in), testEnv())
			if err == nil || !strings.Contains(err.Error(), "pair") {
				t.Fatalf("accepted or odd error: %v", err)
			}
		})
	}
	// an inline array of tables is fine
	in := `pair = [{name="a", local="/data/a", provider="icloud", remote="r"}]` + "\n"
	if _, err := Parse(nativeTOML(in), testEnv()); err != nil {
		t.Errorf("inline array of tables: %v", err)
	}
	// daemon must be a table
	if _, err := Parse(nativeTOML("daemon = 1\n"+okPair), testEnv()); err == nil {
		t.Error("daemon = 1 accepted")
	}
}

func TestRemoteOverlapCaseInsensitive(t *testing.T) {
	two := func(remote2, path1, path2 string) string {
		return `
[[pair]]
name = "a"
local = "~/A"
provider = "icloud"
remote = "icloud"
remote_path = "` + path1 + `"
[[pair]]
name = "b"
local = "~/B"
provider = "icloud"
remote = "` + remote2 + `"
remote_path = "` + path2 + `"
`
	}
	if _, err := Parse(nativeTOML(two("icloud", "Docs", "docs")), testEnv()); err == nil || !strings.Contains(err.Error(), "remote_path") {
		t.Errorf("Docs vs docs on the same remote accepted: %v", err)
	}
	if _, err := Parse(nativeTOML(two("icloud", "Docs", "DOCS/sub")), testEnv()); err == nil {
		t.Error("Docs vs DOCS/sub on the same remote accepted")
	}
	if _, err := Parse(nativeTOML(two("other", "Docs", "docs")), testEnv()); err != nil {
		t.Errorf("Docs vs docs on different remotes rejected: %v", err)
	}
	// the remote NAME stays exact
	if _, err := Parse(nativeTOML(two("ICloud", "Docs", "docs")), testEnv()); err != nil {
		t.Errorf("remote names differing in case are different remotes: %v", err)
	}
	if _, err := Parse(nativeTOML(two("icloud", "Docs", "Docs2")), testEnv()); err != nil {
		t.Errorf("Docs vs Docs2: %v", err)
	}
}

func TestIgnorePatternRestrictions(t *testing.T) {
	for _, p := range []string{"{a,b}", "a{", "}a", "*.{jpg,png}", "a**b", "x**", "{}"} {
		_, err := Parse(nativeTOML(pairWith(`ignore = ['`+p+`']`)), testEnv())
		if err == nil || !strings.Contains(err.Error(), "not supported; write one pattern per entry") {
			t.Errorf("%q: %v", p, err)
		}
	}
	for _, p := range []string{"*.bak", "a*b", "[ab]c", "?x", "~$*"} {
		if _, err := Parse(nativeTOML(pairWith(`ignore = ['`+p+`']`)), testEnv()); err != nil {
			t.Errorf("%q rejected: %v", p, err)
		}
	}
}

func TestLocalContainingRcloneConfig(t *testing.T) {
	rc := func(cfgPath, local string) string {
		return "[daemon]\nrclone_config = \"" + cfgPath + "\"\n" + strings.Replace(okPair, "~/CloudFerry", local, 1)
	}
	for name, in := range map[string]string{
		"config inside local":    rc("/data/sync/rclone.conf", "/data/sync"),
		"config deep inside":     rc("/data/sync/a/b/rclone.conf", "/data/sync"),
		"local is config's dir":  rc("/data/rclone.conf", "/data"),
		"local contains tilde":   rc("~/.config/rclone/rclone.conf", "~/.config"),
		"local is the file path": rc("/data/rclone.conf", "/data/rclone.conf"),
	} {
		_, err := Parse(nativeTOML(in), testEnv())
		if err == nil || !strings.Contains(err.Error(), "rclone config") || !strings.Contains(err.Error(), "credentials") {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, in := range map[string]string{
		"config outside":        rc("/etc/rclone.conf", "/data/sync"),
		"sibling by prefix":     rc("/data/sync2/rclone.conf", "/data/sync"),
		"config in parent only": rc("/data/rclone.conf", "/data/sync"),
		"no config set":         "[daemon]\n" + okPair,
	} {
		if _, err := Parse(nativeTOML(in), testEnv()); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCheckLocal(t *testing.T) {
	env := testEnv()
	cfg, err := Parse(nativeTOML(okPair+`
[[pair]]
name = "two"
local = "/data/two"
provider = "icloud"
remote = "other"
`), env)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Dirs != env.Dirs {
		t.Errorf("cfg.Dirs = %+v", cfg.Dirs)
	}
	has := func(errs []error, sub string) bool {
		for _, e := range errs {
			if strings.Contains(e.Error(), sub) {
				return true
			}
		}
		return false
	}
	// against another pair
	if errs := CheckLocal(native("/data/two/sub"), env, cfg, "icloud"); !has(errs, `overlaps pair "two"`) {
		t.Errorf("nested in other pair: %v", errs)
	}
	if errs := CheckLocal(native("/data"), env, cfg, "icloud"); !has(errs, `overlaps pair "two"`) {
		t.Errorf("containing other pair: %v", errs)
	}
	if errs := CheckLocal(native("/data/two"), env, cfg, "icloud"); !has(errs, `overlaps pair "two"`) {
		t.Errorf("equal to other pair: %v", errs)
	}
	// own path is not "another pair"
	if errs := CheckLocal(native("/data/two"), env, cfg, "two"); len(errs) != 0 {
		t.Errorf("self excluded: %v", errs)
	}
	if errs := CheckLocal(native("/data/elsewhere"), env, cfg, "icloud"); len(errs) != 0 {
		t.Errorf("clean path: %v", errs)
	}
	// the same single-pair rules as in Parse
	if errs := CheckLocal(native("/"), env, nil, ""); !has(errs, "file system root") {
		t.Errorf("root: %v", errs)
	}
	if errs := CheckLocal(native("/home"), env, nil, ""); !has(errs, "must not contain the home directory") {
		t.Errorf("ancestor of home: %v", errs)
	}
	if errs := CheckLocal(native("/home/u/.local/state/cloudferry/x"), env, nil, ""); !has(errs, "state directory") {
		t.Errorf("state dir: %v", errs)
	}
	if errs := CheckLocal("rel/path", env, nil, ""); len(errs) != 1 {
		t.Errorf("relative: %v", errs)
	}
	// CheckSyncDir is consulted, with the path as given (cleaned)
	var seen []string
	e2 := env
	e2.CheckSyncDir = func(p string) error { seen = append(seen, p); return errors.New("inside fuse.rclone mount /x") }
	if errs := CheckLocal(native("/data//resolved/"), e2, nil, ""); !has(errs, "fuse.rclone") || len(seen) != 1 || unix(seen[0]) != "/data/resolved" {
		t.Errorf("sync dir check: %v %v", errs, seen)
	}
	e2.CheckSyncDir = nil
	if errs := CheckLocal(native("/data/x"), e2, nil, ""); len(errs) == 0 {
		t.Error("nil checker must fail closed")
	}
	// rclone config from cfg
	cfg.Daemon.RcloneConfig = native("/data/elsewhere/rclone.conf")
	if errs := CheckLocal(native("/data/elsewhere"), env, cfg, "icloud"); !has(errs, "rclone config") {
		t.Errorf("rclone config: %v", errs)
	}
}

func TestLoadValidationError(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(filepath.Join(dir, "none.toml"), testEnv()); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	p := filepath.Join(dir, "c.toml")
	in := okPair + "typo = 1\nmax_delete_percent = 100\n"
	if err := os.WriteFile(p, []byte(in), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(p, testEnv())
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("not a ValidationError: %T %v", err, err)
	}
	if ve.Path != p || len(ve.Errs) != 2 {
		t.Errorf("path %q errs %v", ve.Path, ve.Errs)
	}
	lines := strings.Split(err.Error(), "\n")
	if len(lines) != 2 {
		t.Fatalf("want one problem per line: %q", err)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, p+": ") {
			t.Errorf("line lacks file name: %q", l)
		}
	}
	if u, ok := any(ve).(interface{ Unwrap() []error }); !ok || len(u.Unwrap()) != 2 {
		t.Error("Unwrap() []error missing")
	}
	// a syntax error is also a ValidationError naming the file
	if err := os.WriteFile(p, []byte("[[pair"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(p, testEnv()); !errors.As(err, &ve) || !strings.Contains(err.Error(), p) {
		t.Errorf("syntax error: %v", err)
	}
}

func TestTrashExpiredNeverPurgesInvalidPair(t *testing.T) {
	if (Pair{}).TrashExpired(1000 * time.Hour) {
		t.Error("zero Pair must never expire")
	}
	if (Pair{TrashRetention: 23 * time.Hour}).TrashExpired(1000 * time.Hour) {
		t.Error("retention below minimum must never expire")
	}
	p := Pair{TrashRetention: 24 * time.Hour}
	if p.TrashExpired(24*time.Hour) || !p.TrashExpired(24*time.Hour+1) {
		t.Error("24h pair boundary wrong")
	}
}

func TestCheckLocalFixes(t *testing.T) {
	errs := CheckLocal(native("/x"), Env{}, nil, "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "internal error") {
		t.Errorf("empty Env: %v", errs)
	}
	e := testEnv()
	e.Dirs.State = ""
	errs = CheckLocal(native("/x"), e, nil, "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "internal error") {
		t.Errorf("empty State: %v", errs)
	}
	errs = CheckLocal(native("/home/u/a\nb"), testEnv(), nil, "")
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "control characters") {
		t.Errorf("control char: %v", errs)
	}
}

func TestParseTrashRetentionForeverSpelling(t *testing.T) {
	for _, v := range []string{"Forever", " forever"} {
		_, _, err := parseTrashRetention(v)
		if err == nil || !strings.Contains(err.Error(), `use lowercase "forever"`) {
			t.Errorf("%q: %v", v, err)
		}
	}
}
