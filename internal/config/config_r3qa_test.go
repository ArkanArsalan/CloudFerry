package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func r3msgs(err error) string {
	if err == nil {
		return "<nil>"
	}
	return strings.ReplaceAll(err.Error(), "\n", " | ")
}

func TestR3QAExplore(t *testing.T) {
	pairs := func(s string) string { return okPair + s }
	cases := []struct{ name, toml string }{
		{"[[Pair]]", "[[Pair]]\nname=\"a\"\n"},
		{"[[PAIR]]", "[[PAIR]]\nname=\"a\"\n"},
		{"pair then Pair", okPair + "[[Pair]]\nname=\"b\"\nlocal=\"~/b\"\nprovider=\"icloud\"\nremote=\"icloud\"\n"},
		{"[Daemon]", okPair + "[Daemon]\nrclone_path=\"x\"\n"},
		{"RCLONE_PATH", okPair + "[daemon]\nRCLONE_PATH=\"x\"\n"},
		{"Rclone_Config", okPair + "[daemon]\nRclone_Config=\"x\"\n"},
		{"Max_Delete_Percent", pairs("Max_Delete_Percent=5\n")},
		{"Local", pairs("Local=\"/x\"\n")},
		{"maxDeletePercent", pairs("maxDeletePercent=5\n")},
		{"max-delete-percent", pairs("max-delete-percent=5\n")},
		{"max_delete_percnt", pairs("max_delete_percnt=5\n")},
		{"quoted trailing space", pairs("\"name \"=\"x\"\n")},
		{"dotted top", "a.b=1\n" + okPair},
		{"dotted daemon", "[daemon]\na.b=1\n" + okPair},
		{"dotted pair", pairs("a.b=1\n")},
		{"nested table in pair", pairs("[pair.sub]\nx=1\n")},
		{"nested table 3 children", pairs("[pair.sub]\nx=1\ny=2\n[pair.sub2]\nz=1\n")},
		{"pair = x", "pair = \"x\"\n"},
		{"pair = {}", "pair = {}\n"},
		{"[pair]", "[pair]\nname=\"a\"\n"},
		{"pair=[1,2]", "pair=[1,2]\n"},
		{"pair=[]", "pair=[]\n"},
		{"pair=[1,{}]", "pair=[1,{name=\"a\"}]\n"},
		{"daemon=1", "daemon=1\n" + okPair},
		{"daemon=[]", "daemon=[]\n" + okPair},
		{"[[daemon]]", "[[daemon]]\nrclone_path=\"x\"\n" + okPair},
		{"unknown top table w children", "[foo]\na=1\n[foo.bar]\nb=2\n" + okPair},
		{"type err + unknown", pairWith("debounce = 5\nbogus = 1")},
		{"type err only", pairWith("debounce = 5")},
		{"3rd pair unknown", okPair + "[[pair]]\nname=\"b\"\nlocal=\"~/b\"\nprovider=\"icloud\"\nremote=\"icloud\"\nremote_path=\"B\"\n[[pair]]\nname=\"c\"\nzzz=1\n"},
		{"unnamed pair unknown", okPair + "[[pair]]\nzzz=1\n"},
		{"two unknown same pair", pairWith("zzz=1\nyyy=2\n")},
		{"empty", ""},
	}
	for _, c := range cases {
		_, err := Parse(nativeTOML(c.toml), testEnv())
		t.Logf("%-28s -> %s", c.name, r3msgs(err))
	}
}

func TestR3QARemote(t *testing.T) {
	mk := func(r1, p1, r2, p2 string) string {
		return fmt.Sprintf("[[pair]]\nname=\"a\"\nlocal=\"~/a\"\nprovider=\"icloud\"\nremote=%q\nremote_path=%q\n[[pair]]\nname=\"b\"\nlocal=\"~/b\"\nprovider=\"icloud\"\nremote=%q\nremote_path=%q\n", r1, p1, r2, p2)
	}
	for _, c := range [][4]string{
		{"icloud", "Docs", "icloud", "docs"}, {"icloud", "Docs/Work", "icloud", "docs"},
		{"icloud", "DOCS/x", "icloud", "docs/X/y"}, {"icloud", "a", "other", "a"},
		{"icloud", "a", "iCloud", "a"}, {"icloud", "É", "icloud", "é"}, {"icloud", "I", "icloud", "ı"},
		{"icloud", "ß", "icloud", "SS"}, {"icloud", "K", "icloud", "K"},
	} {
		_, err := Parse(nativeTOML(mk(c[0], c[1], c[2], c[3])), testEnv())
		t.Logf("%v -> rejected=%v", c, err != nil)
	}
}

func TestR3QAIgnore(t *testing.T) {
	for _, p := range []string{"{a,b}", "a{", "}", "**", "a**b", "*.bak", `\{`, "[{]", `a\}`} {
		_, err := Parse(nativeTOML(pairWith(fmt.Sprintf("ignore=[%q]", p))), testEnv())
		t.Logf("%q -> %s", p, r3msgs(err))
	}
}

func TestR3QARcloneContain(t *testing.T) {
	for _, c := range []struct{ local, rc string }{
		{"~/cf", "~/cf/rclone.conf"}, {"~/cf", "~/cf/sub/rclone.conf"}, {"~/cf/sub", "~/cf/rclone.conf"},
		{"~/cf", "~/cf2/rclone.conf"}, {"~/cf", ""}, {"~/cf", "/home/u/cf/x.conf"}, {"~/cf", "~/cf"}, {"~/cf", "~/cf/../cf/r.conf"},
	} {
		s := fmt.Sprintf("[daemon]\nrclone_config=%q\n[[pair]]\nname=\"a\"\nlocal=%q\nprovider=\"icloud\"\nremote=\"icloud\"\n", c.rc, c.local)
		_, err := Parse(nativeTOML(s), testEnv())
		t.Logf("local=%s rc=%q -> %s", c.local, c.rc, r3msgs(err))
	}
}

func TestR3QAEnv(t *testing.T) {
	mut := []struct {
		n string
		f func(*Env)
	}{
		{"Home empty", func(e *Env) { e.Dirs.Home = "" }}, {"Config empty", func(e *Env) { e.Dirs.Config = "" }},
		{"State empty", func(e *Env) { e.Dirs.State = "" }}, {"Data empty", func(e *Env) { e.Dirs.Data = "" }},
		{"Runtime empty", func(e *Env) { e.Dirs.Runtime = "" }},
		{"Home rel", func(e *Env) { e.Dirs.Home = "h" }}, {"Config rel", func(e *Env) { e.Dirs.Config = "h" }},
		{"State rel", func(e *Env) { e.Dirs.State = "h" }}, {"Data rel", func(e *Env) { e.Dirs.Data = "h" }},
		{"Runtime rel", func(e *Env) { e.Dirs.Runtime = "h" }},
		{"nil check", func(e *Env) { e.CheckSyncDir = nil }},
		{"providers nil", func(e *Env) { e.Providers = nil }}, {"providers empty", func(e *Env) { e.Providers = []string{} }},
	}
	for _, m := range mut {
		e := testEnv()
		m.f(&e)
		cfg, err := Parse(nativeTOML(okPair), e)
		var ve *ValidationError
		if err == nil || cfg != nil || errors.As(err, &ve) {
			t.Errorf("%s: err=%v cfg=%v", m.n, err, cfg)
		}
		// CheckLocal with incomplete env must not skip safety checks silently
		errs := CheckLocal(native("/home/u/x"), e, nil, "")
		t.Logf("%s: CheckLocal -> %v", m.n, errs)
	}
}

func TestR3QATrash(t *testing.T) {
	for _, s := range []string{"forever", "Forever", " forever", "forever ", "FOREVER", "0", "0s", "0d", "23h59m59.999999999s", "24h", "1d", "0.99d", "1m", "30s", "30d", "36500d", "36501d", "", "-1d", "1d-1h", "inf"} {
		cfg, err := Parse(nativeTOML(pairWith(fmt.Sprintf("trash_retention=%q", s))), testEnv())
		if err != nil {
			t.Logf("%q -> ERR %s", s, r3msgs(err))
		} else {
			t.Logf("%q -> forever=%v ret=%v", s, cfg.Pairs[0].TrashForever, cfg.Pairs[0].TrashRetention)
		}
	}
	cfg, _ := Parse(nativeTOML(okPair), testEnv())
	if p := cfg.Pairs[0]; p.TrashForever || p.TrashRetention != 30*24*time.Hour {
		t.Errorf("default %+v", p)
	}
	h := time.Hour
	for _, c := range []struct {
		p    Pair
		age  time.Duration
		want bool
	}{
		{Pair{TrashRetention: 24 * h}, 24 * h, false}, {Pair{TrashRetention: 24 * h}, 24*h + 1, true},
		{Pair{TrashRetention: 24 * h}, 24*h - 1, false}, {Pair{TrashRetention: 24 * h}, -h, false},
		{Pair{TrashRetention: 24 * h}, 1<<63 - 1, true}, {Pair{TrashForever: true}, 1<<63 - 1, false},
		{Pair{TrashForever: true}, 0, false}, {Pair{TrashForever: true}, -h, false},
		{Pair{}, 1, false}, // zero value Pair (retention below minimum) never expires
	} {
		if got := c.p.TrashExpired(c.age); got != c.want {
			t.Errorf("%+v age %v: got %v", c.p, c.age, got)
		}
	}
}

func FuzzR3QATrash(f *testing.F) {
	for _, s := range []string{"forever", "0", "24h", "1d", "0.99d", "36500d", "1d12h", "-1h", "0d1s", "1e3d", "+1d", ".5d", "99999999999d"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		forever, d, err := parseTrashRetention(s)
		if err != nil {
			return
		}
		if !((forever && d == 0) || (!forever && d >= 24*time.Hour)) {
			t.Fatalf("%q -> %v %v", s, forever, d)
		}
	})
}

func TestR3QACheckLocal(t *testing.T) {
	env := testEnv()
	cfgText := "[daemon]\nrclone_config=\"/home/u/rc/rclone.conf\"\n" + okPair + "[[pair]]\nname=\"two\"\nlocal=\"~/two\"\nprovider=\"icloud\"\nremote=\"icloud\"\nremote_path=\"T\"\n"
	cfg, err := Parse(nativeTOML(cfgText), env)
	if err != nil {
		t.Fatal(err)
	}
	show := func(n string, errs []error) { t.Logf("%-28s -> %v", n, errs) }
	show("relative", CheckLocal("rel/x", env, cfg, ""))
	show("overlap other", CheckLocal(native("/home/u/CloudFerry/sub"), env, cfg, "two"))
	show("self excluded", CheckLocal(native("/home/u/CloudFerry/sub"), env, cfg, "icloud"))
	show("self no match", CheckLocal(native("/home/u/CloudFerry/sub"), env, cfg, "nope"))
	show("self empty", CheckLocal(native("/home/u/CloudFerry/sub"), env, cfg, ""))
	show("cfg nil", CheckLocal(native("/home/u/ok"), env, nil, ""))
	show("contains rclone cfg", CheckLocal(native("/home/u/rc"), env, cfg, ""))
	show("home", CheckLocal(native("/home/u"), env, cfg, ""))
	show("state", CheckLocal(native("/home/u/.local/state/cloudferry/x"), env, cfg, ""))
	show("root", CheckLocal(native("/"), env, cfg, ""))
	show("uncleaned", CheckLocal(native("/home/u/ok/../CloudFerry"), env, cfg, ""))
	env.CheckSyncDir = func(p string) error { return fmt.Errorf("fake reject %s", p) }
	show("fake reject", CheckLocal(native("/mnt/x"), env, cfg, ""))
	env.CheckSyncDir = nil
	show("nil check", CheckLocal(native("/mnt/x"), env, cfg, ""))
}

func TestR3QALoad(t *testing.T) {
	d := t.TempDir()
	env := testEnv()
	_, err := Load(filepath.Join(d, "nope.toml"), env)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing: %v", err)
	}
	bad := filepath.Join(d, "bad.toml")
	os.WriteFile(bad, []byte(pairWith("bogus=1\nbogus2=2")), 0o600)
	_, err = Load(bad, env)
	var ve *ValidationError
	if !errors.As(err, &ve) || len(ve.Errs) != 2 || !strings.HasPrefix(err.Error(), bad+": ") {
		t.Errorf("bad: %v", err)
	}
	if u, ok := err.(interface{ Unwrap() []error }); !ok || len(u.Unwrap()) != 2 {
		t.Error("unwrap")
	}
	if n := len(strings.Split(err.Error(), "\n")); n != 2 {
		t.Errorf("lines %d", n)
	}
	t.Log("dir:", r3msgs(func() error { _, e := Load(d, env); return e }()))
	un := filepath.Join(d, "un.toml")
	os.WriteFile(un, []byte(okPair), 0)
	t.Log("unreadable (uid", os.Getuid(), "):", r3msgs(func() error { _, e := Load(un, env); return e }()))
	em := filepath.Join(d, "empty.toml")
	os.WriteFile(em, nil, 0o600)
	_, err = Load(em, env)
	t.Log("empty:", r3msgs(err))
	if !errors.As(err, &ve) || ve.Path != em {
		t.Error("empty path")
	}
	// parse syntax error carries path
	sy := filepath.Join(d, "sy.toml")
	os.WriteFile(sy, []byte("[[pair"), 0o600)
	_, err = Load(sy, env)
	t.Log("syntax:", r3msgs(err))
	// incomplete env through Load
	e2 := env
	e2.CheckSyncDir = nil
	_, err = Load(bad, e2)
	t.Log("load incomplete env:", r3msgs(err))
}
