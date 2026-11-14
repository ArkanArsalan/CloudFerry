package main

import (
	"bytes"
	"strings"
	"testing"

	nautilusext "github.com/ArkanArsalan/CloudFerry/integrations/nautilus"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

type fakeFM struct{ got platform.FileManagerExt }

func (f *fakeFM) Install(e platform.FileManagerExt) ([]string, error) {
	f.got = e
	return []string{"do a", "do b"}, nil
}
func (f *fakeFM) Uninstall(platform.FileManagerExt) ([]string, []string, error) {
	return nil, []string{"/x"}, nil
}
func (f *fakeFM) Status(platform.FileManagerExt) (platform.FileManagerStatus, error) {
	return platform.FileManagerStatus{State: "outdated"}, nil
}

func TestIntegrationCommand(t *testing.T) {
	f := &fakeFM{}
	old := newFileManager
	newFileManager = func() (platform.FileManager, error) { return f, nil }
	t.Cleanup(func() { newFileManager = old })
	run := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := cmdIntegration(args, &out, &errb)
		return code, out.String() + errb.String()
	}
	if code, out := run("install"); code != 0 || !strings.Contains(out, "1. do a") {
		t.Errorf("install: %d %q", code, out)
	}
	if !bytes.HasPrefix(f.got.Script, []byte("# Managed by CloudFerry")) || len(f.got.Icons) != 5 {
		t.Errorf("embedded ext: marker %q, %d icons", f.got.Script[:30], len(f.got.Icons))
	}
	for name, b := range nautilusext.Icons() {
		if !bytes.Contains(b[:60], []byte("Managed by CloudFerry")) {
			t.Errorf("%s has no marker", name)
		}
	}
	if code, out := run("uninstall"); code != 0 || !strings.Contains(out, "left alone") {
		t.Errorf("uninstall: %d %q", code, out)
	}
	if code, out := run("status"); code != 0 || !strings.Contains(out, "outdated") {
		t.Errorf("status: %d %q", code, out)
	}
	if code, _ := run("bogus"); code != 2 {
		t.Errorf("bogus: %d", code)
	}
}
