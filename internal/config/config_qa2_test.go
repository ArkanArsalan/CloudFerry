package config

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

const qaMaxPlain = time.Duration(1<<63 - 1)

func TestQA2ParseDurationBoundaries(t *testing.T) {
	d := 24 * time.Hour
	tests := []struct {
		in      string
		want    time.Duration
		wantErr bool
	}{
		{"36500d", 36500 * d, false},
		{"36500d1ns", 0, true},
		{"36499d24h", 36500 * d, false},
		{"36499d24h1ns", 0, true},
		{"36500.0000001d", 0, true},
		{"36501d", 0, true},
		{"0d", 0, false},
		{"0d0s", 0, false},
		{"0.000000000000001d", 0, false},
		{"1d-1h", 0, true},
		{"1d+1h", 25 * time.Hour, false},
		{"1d0", 0, true},
		{"1d+0", 0, true},
		{"1d-0", 0, true},
		{"1d0.0", 0, true},
		{"+0", 0, false},
		{"-0", 0, false},
		{"-0s", 0, false},
		{"d1h", 0, true},
		{"1d 1h", 0, true},
		{"1d1d", 0, true},
		{"٣d", 0, true},
		{"３d", 0, true},
		{"1.5.5d", 0, true},
		{"1e3d", 0, true},
		{"0x10d", 0, true},
		{"1_0d", 0, true},
		{"NaNd", 0, true},
		{"Infd", 0, true},
		{"+Infd", 0, true},
		{"-0d", 0, true},
		{"--1d", 0, true},
		{"+5d", 5 * d, false},
		{".5d", 12 * time.Hour, false},
		{"1.d", d, false},
		{"+.5d", 12 * time.Hour, false},
		{".d", 0, true},
		{"+d", 0, true},
		{"", 0, true},
		{" ", 0, true},
		{"2562047h", 2562047 * time.Hour, false},
		{"9223372036854775807ns", qaMaxPlain, false},
		{"9223372036854775808ns", 0, true},
		{"2562048h", 0, true},
		{"1h-30m", 0, true},
		{"99999999999999999999999d", 0, true},
		{strings.Repeat("9", 400) + "d", 0, true},
		{"0." + strings.Repeat("0", 400) + "1d", 0, false},
		{"1d" + "2562047h", 0, true},
		{"0d2562047h", 0, true}, // days form is capped at 36500 days in total
		{"0d1h", time.Hour, false},
	}
	for _, tt := range tests {
		got, err := parseDuration(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("parseDuration(%q) = %v, %v; wantErr %v", tt.in, got, err, tt.wantErr)
			continue
		}
		if err == nil && got != tt.want {
			t.Errorf("parseDuration(%q) = %v, want %v", tt.in, got, tt.want)
		}
		if err != nil && got != 0 {
			t.Errorf("parseDuration(%q) returned %v with error", tt.in, got)
		}
	}
}

func checkDur(t *testing.T, s string) {
	t.Helper()
	d, err := parseDuration(s)
	if err != nil {
		return
	}
	if d < 0 {
		t.Fatalf("parseDuration(%q) = %v (negative) with nil error", s, d)
	}
	if daysRe.MatchString(s) && d > maxDayDuration {
		t.Fatalf("parseDuration(%q) = %v exceeds the day cap", s, d)
	}
}

func FuzzQAParseDuration(f *testing.F) {
	for _, s := range []string{"", "0", "1d", "36500d", "36499d24h1ns", "1d-1h", "-0", "+5d", ".5d", "1.d", "9223372036854775807ns",
		"1d1h1m1s1ms1us1ns", "0.0000000001d", "1d+0", "٣d", "1e3d", "1h-30m", "0d2562047h", "NaNd", "-1d", "1.5.5d"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) { checkDur(t, s) })
}

// FuzzQATimingFields pushes the string through Parse for all four timing
// fields; no accepted value may be negative.
func FuzzQATimingFields(f *testing.F) {
	for _, s := range []string{"5s", "1d", "36500d", "-1s", "0", "forever", "23h", "24h", "9223372036854775807ns", "1d-1h", "2562047h"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if strings.ContainsAny(s, "\"\\\n\r") || !strconvSafe(s) {
			return
		}
		for _, field := range []string{"debounce", "max_wait", "poll_interval", "trash_retention"} {
			cfg, err := Parse(nativeTOML(pairWith(field+` = "`+s+`"`)), testEnv())
			if err != nil {
				continue
			}
			p := cfg.Pairs[0]
			for n, v := range map[string]time.Duration{"debounce": p.Debounce, "max_wait": p.MaxWait, "poll_interval": p.PollInterval, "trash_retention": p.TrashRetention} {
				if v < 0 {
					t.Fatalf("%s=%q gave negative %s = %v", field, s, n, v)
				}
			}
			if !p.TrashForever && p.TrashRetention < 24*time.Hour {
				t.Fatalf("%s=%q: TrashForever false but TrashRetention = %v", field, s, p.TrashRetention)
			}
			if p.TrashForever && p.TrashRetention != 0 {
				t.Fatalf("%s=%q: forever with retention %v", field, s, p.TrashRetention)
			}
			if p.Debounce < time.Second || p.MaxWait < p.Debounce || p.PollInterval < 30*time.Second {
				t.Fatalf("%s=%q violated bounds: %+v", field, s, p)
			}
		}
	})
}

func strconvSafe(s string) bool { return strconv.Quote(s) == `"`+s+`"` }

// A deterministic random-ish sweep so the property is checked on every run.
func TestQAParseDurationNeverNegativeSweep(t *testing.T) {
	parts := []string{"", "+", "-", "0", "1", "9", "36500", "36499", ".", "5", "d", "h", "m", "s", "ns", "us", "ms", "9223372036854775807", "2562047", "e", "x", "_", " "}
	var rec func(prefix string, depth int)
	rec = func(prefix string, depth int) {
		checkDur(t, prefix)
		if depth == 0 {
			return
		}
		for _, p := range parts {
			rec(prefix+p, depth-1)
		}
	}
	rec("", 4)
}

func TestQA2TimingFieldsViaParse(t *testing.T) {
	for _, field := range []string{"debounce", "max_wait", "poll_interval", "trash_retention"} {
		for _, v := range []string{"-1s", "-1d", "1d-1h", "99999999999d", "9223372036854775808ns", "NaNd", "1e3d"} {
			if _, err := Parse(nativeTOML(pairWith(field+` = "`+v+`"`)), testEnv()); err == nil {
				t.Errorf("%s = %q accepted", field, v)
			}
		}
	}
	cfg, err := Parse(nativeTOML(pairWith(`trash_retention = "36500d"`)), testEnv())
	if err != nil || cfg.Pairs[0].TrashRetention != 36500*24*time.Hour {
		t.Errorf("36500d: %v %+v", err, cfg)
	}
	cfg, err = Parse(nativeTOML(pairWith(`trash_retention = "2562047h"`)), testEnv())
	if err != nil || cfg.Pairs[0].TrashRetention != 2562047*time.Hour {
		t.Errorf("2562047h: %v", err)
	}
	// poll_interval with days: 1d ok, over the cap rejected
	if _, err := Parse(nativeTOML(pairWith(`poll_interval = "36501d"`)), testEnv()); err == nil {
		t.Error("poll_interval 36501d accepted")
	}
}

func TestQA2ControlChars(t *testing.T) {
	for _, c := range []struct {
		name, esc string
		reject    bool
	}{
		{"tab", `\t`, true}, {"U+0085", `\u0085`, true}, {"DEL", `\u007F`, true}, {"NUL-ish U+0001", `\u0001`, true},
		{"U+009F", `\u009F`, true},
		{"ZWSP U+200B", `​`, false}, {"NBSP", ` `, false},
	} {
		for _, f := range []struct{ field, build string }{
			{"local", `[[pair]]
name="a"
local="/data/x` + c.esc + `y"
provider="icloud"
remote="icloud"
`},
			{"remote_path", pairWith(`remote_path = "a` + c.esc + `b"`)},
			{"rclone_path", "[daemon]\nrclone_path=\"r" + c.esc + "c\"\n" + okPair},
			{"rclone_config", "[daemon]\nrclone_config=\"/r" + c.esc + "c\"\n" + okPair},
		} {
			_, err := Parse(nativeTOML(f.build), testEnv())
			if c.reject && (err == nil || !strings.Contains(err.Error(), "control")) {
				t.Errorf("%s in %s: want control-char error, got %v", c.name, f.field, err)
			}
			if !c.reject {
				t.Logf("%s in %s: accepted=%v err=%v", c.name, f.field, err == nil, err)
			}
		}
	}
	// remote: ZWSP is rejected by the name regexp even if not by the control check
	if _, err := Parse(nativeTOML(strings.Replace(okPair, `remote = "icloud"`, `remote = "ic​loud"`, 1)), testEnv()); err == nil {
		t.Error("ZWSP in remote accepted")
	}
	for _, esc := range []string{`\t`, `\u0085`, `\u007F`} {
		if _, err := Parse(nativeTOML(strings.Replace(okPair, `remote = "icloud"`, `remote = "ic`+esc+`loud"`, 1)), testEnv()); err == nil || !strings.Contains(err.Error(), "control") {
			t.Errorf("remote %s: %v", esc, err)
		}
	}
}

func TestQA2AncestorOfHome(t *testing.T) {
	tests := []struct {
		home, local string
		want        string // "" accepted
	}{
		{"/home/u", "/home", "must not contain the home directory"},
		{"/home/u", "/", "file system root"},
		{"/home/u", "/home/u", "home directory itself"},
		{"/home/u", "/home/u/", "home directory itself"},
		{"/home/u", "/home/u/x", ""},
		{"/home/user2", "/home/u", ""},
		{"/home/u", "/home/user2", ""},
		{"/home/u", "/home/u2", ""},
		{"/home/u", "/hom", ""},
		{"/home/u", "/home/../home", "must not contain the home directory"},
		{"/home/u", "/home//", "must not contain the home directory"},
		{"/home/u/", "/home", "must not contain the home directory"},
		{"/home/u/", "/home/u", "home directory itself"},
		{"/home/u/", "/home/u/x", ""},
		{"/home/u/../u", "/home", "must not contain the home directory"},
		{"/", "/", "file system root"},
		{"/", "/x", ""},
		{"/", "/x/y", ""},
	}
	for _, tt := range tests {
		env := testEnv()
		env.Dirs = Dirs{Home: native(tt.home), Config: native("/c/cf"), State: native("/s/cf"), Data: native("/d/cf"), Runtime: native("/r/cf")}
		_, err := Parse(nativeTOML(qaPair("a", tt.local, "icloud", "")), env)
		switch {
		case tt.want == "" && err != nil:
			t.Errorf("home %q local %q rejected: %v", tt.home, tt.local, err)
		case tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)):
			t.Errorf("home %q local %q: want %q, got %v", tt.home, tt.local, tt.want, err)
		}
	}
}

func countOcc(s, sub string) int { return strings.Count(s, sub) }

func TestQA2UnknownKeys(t *testing.T) {
	pair := func(name, extra string) string {
		n := ""
		if name != "" {
			n = "name = \"" + name + "\"\n"
		}
		return "[[pair]]\n" + n + "local = \"/data/" + name + "x\"\nprovider = \"icloud\"\nremote = \"r" + name + "\"\nremote_path = \"p" + name + "\"\n" + extra
	}
	t.Run("first and third", func(t *testing.T) {
		cfg := pair("a", "debonce = \"1s\"\n") + pair("b", "") + pair("c", "max_delete_precent = 5\n")
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil {
			t.Fatal("accepted")
		}
		s := err.Error()
		if countOcc(s, `pair "a": unknown key "debonce"`) != 1 || countOcc(s, `pair "c": unknown key "max_delete_precent"`) != 1 || countOcc(s, "unknown key") != 2 {
			t.Errorf("%v", s)
		}
	})
	t.Run("unnamed pair", func(t *testing.T) {
		cfg := pair("a", "") + pair("", "zzz = 1\n")
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || countOcc(err.Error(), `pair #2: unknown key "zzz"`) != 1 {
			t.Errorf("%v", err)
		}
	})
	t.Run("same key in two pairs", func(t *testing.T) {
		cfg := pair("a", "x = 1\n") + pair("b", "x = 2\n")
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || countOcc(err.Error(), `pair "a": unknown key "x"`) != 1 || countOcc(err.Error(), `pair "b": unknown key "x"`) != 1 {
			t.Errorf("%v", err)
		}
	})
	t.Run("several keys in one pair, once each", func(t *testing.T) {
		_, err := Parse(nativeTOML(pair("a", "x = 1\ny = 2\nz = 3\n")), testEnv())
		if err == nil || countOcc(err.Error(), "unknown key") != 3 {
			t.Errorf("%v", err)
		}
	})
	t.Run("nested table in pair", func(t *testing.T) {
		cfg := pair("a", "") + "[pair.extra]\nk = 1\n"
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || countOcc(err.Error(), "unknown key") != 1 || !strings.Contains(err.Error(), `pair "a": unknown key "extra"`) {
			t.Errorf("%v", err)
		}
	})
	t.Run("nested table in second pair", func(t *testing.T) {
		cfg := pair("a", "") + pair("b", "") + "[pair.extra]\nk = 1\n"
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || countOcc(err.Error(), "unknown key") != 1 || !strings.Contains(err.Error(), `pair "b": unknown key "extra"`) {
			t.Errorf("%v", err)
		}
	})
	t.Run("unknown top-level table", func(t *testing.T) {
		cfg := "[foo]\nk = 1\n[foo.bar]\nz = 2\n" + pair("a", "")
		_, err := Parse(nativeTOML(cfg), testEnv())
		// D-022: an unknown table is one error, its children are not reported
		if err == nil || countOcc(err.Error(), "unknown key") != 1 || !strings.Contains(err.Error(), `unknown key "foo"`) {
			t.Fatalf("want exactly one error for foo: %v", err)
		}
	})
	t.Run("unknown daemon key and table", func(t *testing.T) {
		cfg := "[daemon]\nrclone_pth = \"x\"\n[daemon.sub]\nq = 1\n" + pair("a", "")
		_, err := Parse(nativeTOML(cfg), testEnv())
		t.Logf("daemon: %v", err)
		if err == nil || countOcc(err.Error(), `daemon: unknown key "rclone_pth"`) != 1 || !strings.Contains(err.Error(), `daemon: unknown key "sub`) {
			t.Errorf("%v", err)
		}
	})
	t.Run("inline table pair", func(t *testing.T) {
		cfg := `pair = [{name="a", local="/data/a", provider="icloud", remote="r", typo=1}, {name="b", local="/data/b", provider="icloud", remote="r2", typo2=2}]` + "\n"
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || countOcc(err.Error(), "unknown key") != 2 || !strings.Contains(err.Error(), `pair "a": unknown key "typo"`) || !strings.Contains(err.Error(), `pair "b": unknown key "typo2"`) {
			t.Errorf("%v", err)
		}
	})
	t.Run("dotted key in pair", func(t *testing.T) {
		_, err := Parse(nativeTOML(pair("a", "foo.bar = 1\n")), testEnv())
		if err == nil || countOcc(err.Error(), "unknown key") != 1 {
			t.Errorf("%v", err)
		}
	})
	t.Run("unknown key plus bad value both reported", func(t *testing.T) {
		_, err := Parse(nativeTOML(pair("a", "typo = 1\nmax_delete_percent = 100\n")), testEnv())
		if err == nil || !strings.Contains(err.Error(), "unknown key") || !strings.Contains(err.Error(), "max_delete_percent") {
			t.Errorf("%v", err)
		}
	})
	t.Run("case-variant key", func(t *testing.T) {
		// BurntSushi/toml matches field names case-insensitively, so the first
		// decode accepts "Local"; the generic pass must not disagree silently.
		cfg := "[[pair]]\nname=\"a\"\nLocal=\"/data/a\"\nprovider=\"icloud\"\nremote=\"r\"\n"
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || !strings.Contains(err.Error(), `unknown key "Local"`) {
			t.Errorf("D-022: capitalised key must be rejected: %v", err)
		}
	})
	t.Run("first decode fails: single error", func(t *testing.T) {
		cfg := "[[pair]]\nname = 5\ntypo = 1\n"
		_, err := Parse(nativeTOML(cfg), testEnv())
		if err == nil || strings.Contains(err.Error(), "unknown key") {
			t.Errorf("%v", err)
		}
	})
}

func TestQA2IgnoreEverything(t *testing.T) {
	for _, p := range []string{"*", "**", "***", "?*", "*?", "[!/]*", "[^/]*", "*[!/]", "[a-z]*"[:0] + "*[^/]*", "[\\x00-\\xff]*"[:0] + "?**"} {
		if p == "" {
			continue
		}
		_, err := Parse(nativeTOML(pairWith(`ignore = ['`+p+`']`)), testEnv())
		if err == nil || !(strings.Contains(err.Error(), "would ignore every file") || strings.Contains(err.Error(), "must not contain '/'") || strings.Contains(err.Error(), "not supported")) {
			t.Errorf("%q not rejected: %v", p, err)
		}
	}
	for _, p := range []string{"*.*", ".*", "*.bak", "a*", "[!x]*", "[^x]*", "*a", "??", "?", "[!a-z]*"} {
		_, err := Parse(nativeTOML(pairWith(`ignore = ['`+p+`']`)), testEnv())
		if err != nil {
			t.Errorf("%q rejected: %v", p, err)
		}
	}
	// the error names the pair
	_, err := Parse(nativeTOML(pairWith(`ignore = ["*"]`)), testEnv())
	if err == nil || !strings.Contains(err.Error(), `pair "icloud": ignore:`) {
		t.Errorf("%v", err)
	}
}

func TestQA2RcloneConfig(t *testing.T) {
	tests := []struct {
		in   string
		want string // expanded value, "" = default (empty)
		err  string
	}{
		{"~", "/home/u", ""},
		{"~/", "/home/u", ""},
		{"~/x", "/home/u/x", ""},
		{"~/x/../y", "/home/u/y", ""},
		{"~user/x", "", "must be an absolute path"},
		{"~user", "", "must be an absolute path"},
		{"rc.conf", "", "must be an absolute path"},
		{"./rc.conf", "", "must be an absolute path"},
		{"/a/../b/rc.conf", "/b/rc.conf", ""},
		{"/a//b/./c", "/a/b/c", ""},
		{"/a\\tb", "", "control"},
		{"", "", ""},
	}
	for _, tt := range tests {
		toml := "[daemon]\nrclone_config = '" + strings.ReplaceAll(tt.in, `\t`, "\t") + "'\n" + okPair
		if strings.Contains(tt.in, `\t`) {
			toml = "[daemon]\nrclone_config = \"/a\\tb\"\n" + okPair
		}
		cfg, err := Parse(nativeTOML(toml), testEnv())
		if tt.err != "" {
			if err == nil || !strings.Contains(err.Error(), tt.err) {
				t.Errorf("%q: want %q, got %v", tt.in, tt.err, err)
			}
			continue
		}
		if err != nil || unix(cfg.Daemon.RcloneConfig) != tt.want {
			t.Errorf("%q: got %q, %v; want %q", tt.in, cfg.Daemon.RcloneConfig, err, tt.want)
		}
	}
	// no home known
	env := testEnv()
	env.Dirs.Home = ""
	if _, err := Parse(nativeTOML("[daemon]\nrclone_config = '~/x'\n"+strings.Replace(okPair, "~/CloudFerry", "/data/x", 1)), env); err == nil {
		t.Error("~ with empty home accepted")
	}
}

func TestQA2MaxDeletePercent(t *testing.T) {
	for v, ok := range map[string]bool{"-1": false, "0": false, "1": true, "25": true, "99": true, "100": false, "101": false} {
		_, err := Parse(nativeTOML(pairWith("max_delete_percent = "+v)), testEnv())
		if ok != (err == nil) {
			t.Errorf("%s: ok=%v err=%v", v, ok, err)
		}
		if !ok && !strings.Contains(err.Error(), "between 1 and 99") {
			t.Errorf("%s: message: %v", v, err)
		}
	}
}

func TestQA2CrossPairLabels(t *testing.T) {
	cfg := "[[pair]]\nlocal='/a'\nprovider='icloud'\nremote='r'\nremote_path='p'\n[[pair]]\nlocal='/a/b'\nprovider='icloud'\nremote='r'\nremote_path='p/q'\n"
	_, err := Parse(nativeTOML(cfg), testEnv())
	if err == nil {
		t.Fatal("accepted")
	}
	s := err.Error()
	if !strings.Contains(s, "pair #1: local") || !strings.Contains(s, "pair #2 local") || strings.Contains(s, `pair ""`) {
		t.Errorf("%v", s)
	}
}

func TestQA2MaxWaitMessage(t *testing.T) {
	_, err := Parse(nativeTOML(pairWith(`debounce = "2m"`)), testEnv())
	if err == nil || !strings.Contains(err.Error(), "default 1m0s") {
		t.Errorf("%v", err)
	}
	_, err = Parse(nativeTOML(pairWith("debounce = \"2m\"\nmax_wait = \"90s\"")), testEnv())
	if err == nil || strings.Contains(err.Error(), "default") {
		t.Errorf("explicit max_wait should not mention default: %v", err)
	}
}
