package linux

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const wantUnit = `# Managed by CloudFerry. Changes are overwritten by "cloudferry service install".
[Unit]
Description=CloudFerry two-way cloud sync
Documentation=https://github.com/ArkanArsalan/CloudFerry
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/opt/cf/cloudferry run
Restart=on-failure
RestartSec=30
TimeoutStopSec=45
KillMode=mixed

[Install]
WantedBy=default.target
`

type fakeCtl struct {
	calls [][]string
	out   string
	err   error
}

func (f *fakeCtl) run(args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	return []byte(f.out), f.err
}

func newTestService(t *testing.T) (*Service, *fakeCtl, string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	dir, err := UserUnitDir(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeCtl{}
	return &Service{UnitDir: dir, Systemctl: f.run}, f, root
}

func fakeBinary(t *testing.T, root string) string {
	t.Helper()
	b := filepath.Join(root, "cloudferry")
	if err := os.WriteFile(b, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestUnitTextGolden(t *testing.T) {
	s := &Service{}
	if got := s.UnitText("/opt/cf/cloudferry"); got != wantUnit {
		t.Errorf("unit text:\n%s", got)
	}
	want := "ExecStart=\"/opt/my cf/cloudferry\" run\n"
	if got := s.UnitText("/opt/my cf/cloudferry"); !strings.Contains(got, want) {
		t.Errorf("space in path: want line %q in\n%s", want, got)
	}
}

func TestInstall(t *testing.T) {
	s, f, root := newTestService(t)
	bin := fakeBinary(t, root)
	if err := s.Install(bin); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(s.UnitDir, "cloudferry.service")
	b, err := os.ReadFile(path)
	if err != nil || string(b) != s.UnitText(bin) {
		t.Fatalf("unit file wrong: %v\n%s", err, b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	want := [][]string{{"daemon-reload"}, {"enable", "--now", "cloudferry.service"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("systemctl calls %v, want %v", f.calls, want)
	}
	// Re-install over our own file works.
	if err := s.Install(bin); err != nil {
		t.Errorf("reinstall: %v", err)
	}

	// A foreign file is refused and left untouched.
	s2, f2, root2 := newTestService(t)
	if err := os.MkdirAll(s2.UnitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(s2.UnitDir, "cloudferry.service")
	os.WriteFile(foreign, []byte("[Unit]\nDescription=mine\n"), 0o644)
	if err := s2.Install(fakeBinary(t, root2)); err == nil {
		t.Error("foreign unit was not refused")
	}
	if b, _ := os.ReadFile(foreign); string(b) != "[Unit]\nDescription=mine\n" {
		t.Errorf("foreign file changed: %s", b)
	}
	if len(f2.calls) != 0 {
		t.Errorf("systemctl called: %v", f2.calls)
	}

	// A relative path is refused.
	if err := s2.Install("cloudferry"); err == nil {
		t.Error("relative path accepted")
	}
}

func TestUninstall(t *testing.T) {
	s, f, root := newTestService(t)
	if err := s.Install(fakeBinary(t, root)); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	if err := s.Uninstall(); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"disable", "--now", "cloudferry.service"}, {"daemon-reload"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("systemctl calls %v, want %v", f.calls, want)
	}
	path := filepath.Join(s.UnitDir, "cloudferry.service")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("unit file still there: %v", err)
	}

	// An unmarked file is not removed, and nothing is stopped.
	os.WriteFile(path, []byte("[Unit]\n"), 0o644)
	other := filepath.Join(s.UnitDir, "rclone-icloud.service")
	os.WriteFile(other, []byte("x"), 0o644)
	f.calls = nil
	if err := s.Uninstall(); err == nil {
		t.Error("unmarked unit: expected an error")
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("unmarked file removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("other unit removed: %v", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("systemctl called: %v", f.calls)
	}
}

func TestManaged(t *testing.T) {
	const app = "/user.slice/user-1000.slice/user@1000.service/app.slice/"
	for _, tc := range []struct {
		name, cgroup string
		want         bool
	}{
		{"v2 service", "0::" + app + "cloudferry.service\n", true},
		{"v1 service", "5:memory:/user.slice\n1:name=systemd:" + app + "cloudferry.service\n", true},
		{"terminal", "0::" + app + "app-gnome-terminal.scope\n", false},
		{"similar name", "0::" + app + "cloudferry-app.service\n", false},
		{"not the last element", "0::" + app + "cloudferry.service/child\n", false},
		{"empty", "", false},
	} {
		s := &Service{Cgroup: func() ([]byte, error) { return []byte(tc.cgroup), nil }}
		if got := s.Managed(); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestSetEnabledAndIsEnabled(t *testing.T) {
	s, f, _ := newTestService(t)
	if err := s.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"enable", "cloudferry.service"}, {"disable", "cloudferry.service"}}
	if !reflect.DeepEqual(f.calls, want) {
		t.Errorf("systemctl calls %v, want %v (never --now)", f.calls, want)
	}
	for out, on := range map[string]bool{"enabled\n": true, "enabled-runtime\n": true, "disabled\n": false, "static\n": false} {
		f.out = out
		if got, err := s.IsEnabled(); got != on || err != nil {
			t.Errorf("%q: %v %v", out, got, err)
		}
	}
	f.out, f.err = "disabled\n", errors.New("exit status 1")
	if got, err := s.IsEnabled(); got || err != nil {
		t.Errorf("disabled exits 1: %v %v", got, err)
	}
	f.out = "Failed to connect to bus\n"
	if _, err := s.IsEnabled(); err == nil {
		t.Error("want an error")
	}
	if err := s.SetEnabled(true); err == nil {
		t.Error("want an error")
	}
}
