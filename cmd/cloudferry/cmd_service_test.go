package main

import (
	"bytes"
	"strings"
	"testing"
)

type fakeSvc struct{ calls int }

func (f *fakeSvc) Install(string) error    { f.calls++; return nil }
func (f *fakeSvc) Uninstall() error        { f.calls++; return nil }
func (f *fakeSvc) Status() (string, error) { f.calls++; return "", nil }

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
		{[]string{"service", "--help"}, 0, "journalctl --user -u cloudferry", ""},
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
	if f.calls != 0 {
		t.Errorf("service was called %d times", f.calls)
	}
}
