package windows

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

type testService struct {
	*Service
	t        *testing.T
	dir, cmd string
}

// newTestService is a service whose registry keys lie below a key of this test
// only, so the real Run value is never read or written.
func newTestService(t *testing.T) testService {
	t.Helper()
	base := `Software\CloudFerry-` + randomName(t)
	dir := filepath.Join(t.TempDir(), "Jörg Müller", "CloudFerry")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"cloudferry.exe", "cloudferry-app.exe"} {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, sub := range []string{`\Run`, `\Explorer\StartupApproved\Run`, `\Explorer\StartupApproved`, `\Explorer`, ""} {
			_ = registry.DeleteKey(registry.CURRENT_USER, base+sub)
		}
	})
	exe := filepath.Join(dir, "cloudferry.exe")
	return testService{
		Service: &Service{Root: registry.CURRENT_USER, Base: base, InstallDir: dir, Self: func() (string, error) { return exe, nil }},
		t:       t, dir: dir, cmd: `"` + filepath.Join(dir, "cloudferry-app.exe") + `" --background`,
	}
}

func (s testService) put(sub, value string, set func(registry.Key, string) error) {
	s.t.Helper()
	k, _, err := registry.CreateKey(s.Root, s.Base+sub, registry.SET_VALUE)
	if err != nil {
		s.t.Fatal(err)
	}
	defer k.Close()
	if err := set(k, value); err != nil {
		s.t.Fatal(err)
	}
}

func (s testService) setRun(command string) {
	s.put(`\Run`, "CloudFerry", func(k registry.Key, n string) error { return k.SetStringValue(n, command) })
}

func (s testService) setApproved(first byte) {
	s.put(`\Explorer\StartupApproved\Run`, "CloudFerry", func(k registry.Key, n string) error {
		return k.SetBinaryValue(n, []byte{first, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0})
	})
}

// value is the text of the value, "" if there is none.
func (s testService) value(sub string) string {
	s.t.Helper()
	k, err := registry.OpenKey(s.Root, s.Base+sub, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	if v, _, err := k.GetStringValue("CloudFerry"); err == nil {
		return v
	}
	if b, _, err := k.GetBinaryValue("CloudFerry"); err == nil {
		return string(b)
	}
	return ""
}

func (s testService) run() string      { return s.value(`\Run`) }
func (s testService) approved() string { return s.value(`\Explorer\StartupApproved\Run`) }

func (s testService) enabled(want bool) {
	s.t.Helper()
	if got, err := s.IsEnabled(); err != nil || got != want {
		s.t.Fatalf("IsEnabled = %v, %v; want %v (run %q)", got, err, want, s.run())
	}
}

func (s testService) do(what string, err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatalf("%s: %v", what, err)
	}
}

func TestServiceSwitch(t *testing.T) {
	s := newTestService(t)
	s.enabled(false)
	s.do("off while off", s.SetEnabled(false))
	s.do("on", s.SetEnabled(true))
	if s.run() != s.cmd {
		t.Fatalf("Run value %q, want %q", s.run(), s.cmd)
	}
	s.enabled(true)
	s.do("off", s.SetEnabled(false))
	if s.run() != "" {
		t.Fatalf("Run value left: %q", s.run())
	}
	s.enabled(false)
	s.do("tray on", s.SetTrayAutostart(true))
	s.enabled(true)
	s.do("tray off", s.SetTrayAutostart(false))
	s.enabled(false)
}

func TestServiceWindowsStartupSettings(t *testing.T) {
	s := newTestService(t)
	s.do("on", s.SetEnabled(true))
	for _, on := range []byte{0x02, 0x06} {
		s.setApproved(on)
		s.enabled(true)
	}
	s.setApproved(0x03)
	s.enabled(false)
	// What the daemon does at every start must not undo the user's choice.
	s.do("daemon start", s.SetEnabled(true))
	s.enabled(false)
	if ok, err := s.Refresh(filepath.Join(s.dir, "cloudferry.exe")); !ok || err != nil {
		t.Fatalf("Refresh = %v, %v", ok, err)
	}
	s.enabled(false)
	// The switch in the app does.
	s.do("switch on", s.SetTrayAutostart(true))
	s.enabled(true)
	if s.approved() != "" {
		t.Fatal("StartupApproved left")
	}
	// Off then on, and "off" left over without an entry.
	s.setApproved(0x03)
	s.do("off", s.SetEnabled(false))
	s.do("on", s.SetEnabled(true))
	s.enabled(true)
}

func TestServiceRefresh(t *testing.T) {
	s := newTestService(t)
	daemon := filepath.Join(s.dir, "cloudferry.exe")
	if ok, err := s.Refresh(daemon); ok || err != nil || s.run() != "" {
		t.Fatalf("Refresh without an entry = %v, %v, run %q", ok, err, s.run())
	}
	s.setRun(strings.ToUpper(s.cmd))
	if ok, err := s.Refresh(daemon); !ok || err != nil || s.run() != s.cmd {
		t.Fatalf("Refresh of our entry = %v, %v, run %q", ok, err, s.run())
	}
}

func TestServiceForeignEntry(t *testing.T) {
	s := newTestService(t)
	const foreign = `"C:\Other\cloudferry-app.exe" --background`
	s.setRun(foreign)
	s.setApproved(0x03)
	daemon := filepath.Join(s.dir, "cloudferry.exe")
	s.enabled(false)
	for what, err := range map[string]error{"SetEnabled": s.SetEnabled(true), "SetTrayAutostart": s.SetTrayAutostart(true),
		"Install": s.Install(daemon), "Uninstall": s.Uninstall()} {
		if err == nil {
			t.Errorf("%s of a foreign entry did not fail", what)
		}
	}
	s.do("off", s.SetEnabled(false))
	s.do("tray off", s.SetTrayAutostart(false))
	s.do("remove", s.RemoveTrayAutostart())
	if ok, err := s.Refresh(daemon); ok || err != nil {
		t.Errorf("Refresh = %v, %v", ok, err)
	}
	if s.run() != foreign || s.approved() == "" {
		t.Fatalf("foreign entry touched: %q, approved %q", s.run(), s.approved())
	}
}

func TestServiceInstall(t *testing.T) {
	s := newTestService(t)
	daemon := filepath.Join(s.dir, "cloudferry.exe")
	other := filepath.Join(t.TempDir(), "cloudferry.exe")
	for _, bad := range []string{"cloudferry.exe", other, daemon + "\n"} {
		if err := s.Install(bad); err == nil || s.run() != "" {
			t.Errorf("Install(%q) = %v, run %q", bad, err, s.run())
		}
	}
	s.setApproved(0x03)
	s.do("install", s.Install(daemon))
	if s.run() != s.cmd {
		t.Fatalf("Run value %q", s.run())
	}
	s.enabled(true)
	out, err := s.Status()
	if err != nil || !strings.Contains(out, "start at sign-in: on") {
		t.Fatalf("Status %q, %v", out, err)
	}
	s.setApproved(0x03)
	if out, _ := s.Status(); !strings.Contains(out, "off (switched off in Windows' startup settings)") {
		t.Fatalf("Status %q", out)
	}
	s.do("uninstall", s.Uninstall())
	s.do("remove", s.RemoveTrayAutostart())
	s.do("uninstall again", s.Uninstall())
	if s.run() != "" || s.approved() != "" {
		t.Fatalf("left: %q %q", s.run(), s.approved())
	}

	s.do("remove the app", os.Remove(filepath.Join(s.dir, "cloudferry-app.exe")))
	for what, err := range map[string]error{"Install": s.Install(daemon), "SetEnabled": s.SetEnabled(true)} {
		if err == nil || s.run() != "" {
			t.Errorf("%s without the app = %v, run %q", what, err, s.run())
		}
	}
}

// A copy that does not run from the installed folder (a test copy) never
// writes.
func TestServiceNotInstalledCopy(t *testing.T) {
	s := newTestService(t)
	if !s.Managed() {
		t.Fatal("the installed copy is not managed")
	}
	s.Self = func() (string, error) { return filepath.Join(strings.ToUpper(s.dir), "cloudferry.exe"), nil }
	if !s.Managed() {
		t.Fatal("other capitals: not managed")
	}
	copyDir := t.TempDir()
	s.Self = func() (string, error) { return filepath.Join(copyDir, "cloudferry.exe"), nil }
	if s.Managed() {
		t.Fatal("a copy elsewhere is managed")
	}
	daemon := filepath.Join(s.dir, "cloudferry.exe")
	check := func() {
		for what, err := range map[string]error{"SetEnabled on": s.SetEnabled(true), "SetEnabled off": s.SetEnabled(false),
			"SetTrayAutostart": s.SetTrayAutostart(true), "Install": s.Install(daemon), "Uninstall": s.Uninstall(),
			"RemoveTrayAutostart": s.RemoveTrayAutostart()} {
			if err == nil {
				t.Errorf("%s from a copy did not fail", what)
			}
		}
		if ok, err := s.Refresh(daemon); ok || err != nil {
			t.Errorf("Refresh = %v, %v", ok, err)
		}
	}
	check()
	if _, err := registry.OpenKey(s.Root, s.Base, registry.QUERY_VALUE); err != registry.ErrNotExist {
		t.Fatalf("a key was created: %v", err)
	}
	s.setRun(s.cmd)
	check()
	if s.run() != s.cmd {
		t.Fatalf("the installed entry was changed: %q", s.run())
	}
}

func TestNewService(t *testing.T) {
	s, err := NewService(func(n string) string { return map[string]string{"LOCALAPPDATA": `C:\Users\a\AppData\Local`}[n] })
	if err != nil || s.InstallDir != `C:\Users\a\AppData\Local\Programs\CloudFerry` ||
		s.Base != `Software\Microsoft\Windows\CurrentVersion` || s.Root != registry.CURRENT_USER {
		t.Fatalf("%+v, %v", s, err)
	}
	if _, err := NewService(func(string) string { return "" }); err == nil {
		t.Fatal("no LOCALAPPDATA: no error")
	}
}
