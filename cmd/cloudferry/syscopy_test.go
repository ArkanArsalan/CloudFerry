package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func init() { systemUnitPaths, systemNautilusPaths = nil, nil } // ignore a real install on the test machine

func touch(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestServiceInstallSkippedWithSystemUnit(t *testing.T) {
	newTestEnv(t) // install resets the start-at-login choice in the state folder
	f := &fakeSvc{}
	oldSvc, oldPaths := newService, systemUnitPaths
	newService = func() (serviceOps, error) { return f, nil }
	systemUnitPaths = []string{touch(t, "cloudferry.service")}
	t.Cleanup(func() { newService, systemUnitPaths = oldSvc, oldPaths })

	var o, e bytes.Buffer
	if code := run([]string{"service", "install"}, &o, &e); code != 0 {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	if f.calls != 0 || !strings.Contains(o.String(), "Not needed") || !strings.Contains(o.String(), "enable --now") {
		t.Errorf("calls %d, out %q", f.calls, o.String())
	}
}

type statusFM struct{ fakeFM }

func (*statusFM) Status(platform.FileManagerExt) (platform.FileManagerStatus, error) {
	return platform.FileManagerStatus{State: "installed", Host: true}, nil
}

func TestIntegrationSystemCopy(t *testing.T) {
	f := &statusFM{}
	oldFM, oldPaths := newFileManager, systemNautilusPaths
	newFileManager = func() (platform.FileManager, error) { return f, nil }
	systemNautilusPaths = []string{touch(t, "cloudferry_nautilus.py")}
	t.Cleanup(func() { newFileManager, systemNautilusPaths = oldFM, oldPaths })

	var o, e bytes.Buffer
	if code := run([]string{"integration", "install"}, &o, &e); code != 0 || !strings.Contains(o.String(), "Not needed") || f.got.Script != nil {
		t.Errorf("install: exit %d out %q err %q", code, o.String(), e.String())
	}
	o.Reset()
	run([]string{"integration", "status"}, &o, &e)
	if !strings.Contains(o.String(), "System-wide copy") || !strings.Contains(o.String(), "duplicate") {
		t.Errorf("status: %q", o.String())
	}
}
