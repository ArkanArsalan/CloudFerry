package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// loginSvc is a fake service with start-at-login state.
type loginSvc struct {
	fakeSvc
	managed, enabled bool
	err              error
	set              []bool
	trayErr          error
	calls            []string // SetEnabled and SetTrayAutostart, in order
}

func (s *loginSvc) Managed() bool            { return s.managed }
func (s *loginSvc) IsEnabled() (bool, error) { return s.enabled, nil }
func (s *loginSvc) SetEnabled(on bool) error {
	s.set = append(s.set, on)
	s.calls = append(s.calls, fmt.Sprintf("enabled %v", on))
	if s.err == nil {
		s.enabled = on
	}
	return s.err
}

func (s *loginSvc) SetTrayAutostart(on bool) error {
	s.calls = append(s.calls, fmt.Sprintf("tray %v", on))
	return s.trayErr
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
	if fi, err := os.Stat(s.path); err != nil || fi.Mode().Perm() != privateFile() {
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

func TestStartupTrayIcon(t *testing.T) {
	svc := &loginSvc{managed: true}
	s := testStartup(t.TempDir(), svc)
	if err := s.applySaved(); err != nil || !reflect.DeepEqual(svc.calls, []string{"enabled true"}) {
		t.Fatalf("daemon start: %v %v", svc.calls, err)
	}
	for _, on := range []bool{false, true} {
		svc.calls = nil
		v, err := s.set(on)
		want := []string{fmt.Sprintf("enabled %v", on), fmt.Sprintf("tray %v", on)}
		if err != nil || v.Note != "" || !reflect.DeepEqual(svc.calls, want) {
			t.Errorf("set(%v): %+v %v %v", on, v, svc.calls, err)
		}
	}

	svc.trayErr = errors.New("denied")
	v, err := s.set(false)
	if err != nil || v.StartAtLogin || v.Enabled || v.Note != "Could not change the tray icon "+onWindows("at login", "when you sign in")+": denied" {
		t.Errorf("tray fails: %+v %v", v, err)
	}

	svc.err, svc.calls = errors.New("boom"), nil
	v, err = s.set(true)
	if err != nil || v.Note != "Could not change the service: boom; Could not change the tray icon "+onWindows("at login", "when you sign in")+": denied" {
		t.Errorf("both fail: %+v %v", v, err)
	}
	if !reflect.DeepEqual(svc.calls, []string{"enabled true", "tray true"}) {
		t.Errorf("both fail: %v", svc.calls)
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
		if f, ok := svc.(*loginSvc); ok && len(f.calls) != 0 {
			t.Errorf("%s: service changed: %v", name, f.calls)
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
	svc := &fakeSvc{}
	old := newService
	newService = func() (serviceOps, error) { return svc, nil }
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
	if svc.removed != 1 || len(svc.tray) != 0 {
		t.Errorf("uninstall: removed %d, set %v", svc.removed, svc.tray)
	}
	if code := run([]string{"service", "install"}, &o, &er); code != 0 {
		t.Fatal(er.String())
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("install must reset the choice: %v", err)
	}
	if !reflect.DeepEqual(svc.tray, []bool{true}) {
		t.Errorf("install: tray %v", svc.tray)
	}

	// The tray icon entry failing is a warning only.
	svc.trayErr = errors.New("denied")
	for _, c := range []string{"install", "uninstall"} {
		er.Reset()
		if code := run([]string{"service", c}, &o, &er); code != 0 || !strings.Contains(er.String(), "warning") || !strings.Contains(er.String(), "denied") {
			t.Errorf("%s: code %d, stderr %q", c, code, er.String())
		}
	}
}
