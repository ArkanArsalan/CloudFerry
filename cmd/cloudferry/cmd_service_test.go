package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeSvc struct {
	calls   int
	tray    []bool
	removed int
	trayErr error
}

func (f *fakeSvc) Install(string) error    { f.calls++; return nil }
func (f *fakeSvc) Uninstall() error        { f.calls++; return nil }
func (f *fakeSvc) Status() (string, error) { f.calls++; return "", nil }
func (f *fakeSvc) SetEnabled(bool) error   { f.calls++; return nil }
func (f *fakeSvc) IsEnabled() (bool, error) {
	f.calls++
	return false, nil
}
func (f *fakeSvc) Managed() bool { return false }
func (f *fakeSvc) Refresh(string) (bool, error) {
	f.calls++
	return true, nil
}
func (f *fakeSvc) SetTrayAutostart(on bool) error {
	f.tray = append(f.tray, on)
	return f.trayErr
}
func (f *fakeSvc) RemoveTrayAutostart() error {
	f.removed++
	return f.trayErr
}

func TestServiceArgs(t *testing.T) {
	f := &fakeSvc{}
	old := newService
	newService = func() (serviceOps, error) { return f, nil }
	t.Cleanup(func() { newService = old })

	for _, tc := range []struct {
		args       []string
		code       int
		out, errOn string // substring wanted on stdout / stderr
	}{
		{[]string{"service", "bogus"}, 2, "", `unknown command "bogus"`},
		{[]string{"service", "install", "extra"}, 2, "", "unexpected argument"},
		{[]string{"service", "refresh", "extra"}, 2, "", "unexpected argument"},
		{[]string{"service", "--help"}, 0, onWindows("journalctl --user -u cloudferry", "stop the running daemon"), ""},
	} {
		var o, e bytes.Buffer
		if code := run(tc.args, &o, &e); code != tc.code {
			t.Errorf("%v: exit %d, want %d", tc.args, code, tc.code)
		}
		if !strings.Contains(o.String(), tc.out) || !strings.Contains(e.String(), tc.errOn) {
			t.Errorf("%v: stdout %q stderr %q", tc.args, o.String(), e.String())
		}
		if tc.code == 0 && e.Len() != 0 {
			t.Errorf("%v: stderr not empty: %q", tc.args, e.String())
		}
	}
	var usage bytes.Buffer
	run([]string{"help"}, &usage, &usage)
	if !strings.Contains(usage.String(), "service install|uninstall|refresh|status") {
		t.Errorf("main usage: %q", usage.String())
	}
	if f.calls != 0 {
		t.Errorf("service was called %d times", f.calls)
	}
}

func TestServiceInstallWithoutConfig(t *testing.T) {
	e := newTestEnv(t)
	f := &fakeSvc{}
	old := newService
	newService = func() (serviceOps, error) { return f, nil }
	t.Cleanup(func() { newService = old })

	// "service install" always reads the default config path.
	def := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "cloudferry", "config.toml")
	svcInstall := func() (int, string, string) {
		var o, er bytes.Buffer
		c := run([]string{"service", "install"}, &o, &er)
		return c, o.String(), er.String()
	}
	code, out, errs := svcInstall()
	if code != 0 || f.calls != 1 || !strings.Contains(out, "No folders set up yet") || strings.Contains(out, "no pair is linked") {
		t.Errorf("no config: code=%d calls=%d stdout=%q stderr=%q", code, f.calls, out, errs)
	}

	bad := fmt.Sprintf("[[pair]]\nname = \"BAD NAME\"\nlocal = %q\nprovider = \"nope\"\nremote = \"r\"\n", e.local)
	if err := os.MkdirAll(filepath.Dir(def), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(def, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, errs = svcInstall()
	if code != 1 || f.calls != 1 || !strings.Contains(errs, "problems") {
		t.Errorf("invalid config: code=%d calls=%d stderr=%q", code, f.calls, errs)
	}
}
