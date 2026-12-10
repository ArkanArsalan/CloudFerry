package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// loginSvc is a fake service with start-at-login state.
type loginSvc struct {
	fakeSvc
	managed, enabled bool
	err              error
	set              []bool
}

func (s *loginSvc) Managed() bool            { return s.managed }
func (s *loginSvc) IsEnabled() (bool, error) { return s.enabled, nil }
func (s *loginSvc) SetEnabled(on bool) error {
	s.set = append(s.set, on)
	if s.err == nil {
		s.enabled = on
	}
	return s.err
}

func testStartup(dir string, svc serviceOps) *startupSwitch {
	return &startupSwitch{path: filepath.Join(dir, startupFile), svc: svc, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func TestStartupSwitch(t *testing.T) {
	dir := t.TempDir()
	svc := &loginSvc{managed: true}
	s := testStartup(dir, svc)

	// No file: on, and applied.
	if err := s.applySaved(); err != nil || !svc.enabled {
		t.Fatalf("default: %v enabled=%v", err, svc.enabled)
	}
	if v := s.get(); !v.StartAtLogin || !v.Enabled || !v.Managed || v.Note != "" {
		t.Errorf("default view %+v", v)
	}

	// Off is saved, applied and survives a restart.
	if v, err := s.set(false); err != nil || v.StartAtLogin || v.Enabled || v.Note != "" {
		t.Fatalf("off: %+v %v", v, err)
	}
	if fi, err := os.Stat(s.path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v", err)
	}
	svc.set = nil
	if err := testStartup(dir, svc).applySaved(); err != nil || !reflect.DeepEqual(svc.set, []bool{false}) {
		t.Errorf("restart: %v %v", svc.set, err)
	}

	// systemd changed behind our back.
	svc.enabled = true
	if v := s.get(); v.Note == "" {
		t.Errorf("mismatch without a note: %+v", v)
	}

	// A failing systemctl: saved, reported in the note.
	svc.enabled, svc.err = false, errors.New("boom")
	v, err := s.set(true)
	if err != nil || !v.StartAtLogin || v.Enabled || v.Note != "Could not change the service: boom" || !s.choice() {
		t.Errorf("failing apply: %+v %v", v, err)
	}

	for _, broken := range []string{"{", "{}"} {
		if err := os.WriteFile(s.path, []byte(broken), 0o600); err != nil {
			t.Fatal(err)
		}
		if !s.choice() {
			t.Errorf("broken file %q must read as on", broken)
		}
	}
}

func TestStartupUnmanaged(t *testing.T) {
	for name, svc := range map[string]serviceOps{"not the service": &loginSvc{}, "no platform service": nil} {
		s := testStartup(t.TempDir(), svc)
		if err := s.applySaved(); err != nil {
			t.Fatal(err)
		}
		v, err := s.set(false)
		if err != nil || v.StartAtLogin || v.Enabled || v.Managed || v.Note != unmanagedNote {
			t.Errorf("%s: %+v %v", name, v, err)
		}
		if f, ok := svc.(*loginSvc); ok && len(f.set) != 0 {
			t.Errorf("%s: systemctl called: %v", name, f.set)
		}
	}
}

func TestStartupSaveFails(t *testing.T) {
	file := touch(t, "not-a-dir")
	svc := &loginSvc{managed: true}
	if _, err := testStartup(file, svc).set(false); err == nil || len(svc.set) != 0 {
		t.Errorf("err %v, calls %v", err, svc.set)
	}
}

func TestServiceInstallResetsStartup(t *testing.T) {
	e := newTestEnv(t)
	old := newService
	newService = func() (serviceOps, error) { return &fakeSvc{}, nil }
	t.Cleanup(func() { newService = old })
	path := filepath.Join(e.root, "xs", "cloudferry", startupFile)
	if err := writeFileAtomic(path, []byte(`{"start_at_login":false}`)); err != nil {
		t.Fatal(err)
	}
	var o, er bytes.Buffer
	if code := run([]string{"service", "uninstall"}, &o, &er); code != 0 {
		t.Fatal(er.String())
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("uninstall must keep the choice: %v", err)
	}
	if code := run([]string{"service", "install"}, &o, &er); code != 0 {
		t.Fatal(er.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("install must reset the choice: %v", err)
	}
}
