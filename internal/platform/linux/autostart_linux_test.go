package linux

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const entryName = "io.github.arkanarsalan.cloudferry.desktop"

// testAutostart is a Service whose autostart folders are temporary ones and
// whose app is at app ("": not installed).
func testAutostart(t *testing.T, system bool, app string) *Service {
	t.Helper()
	root := t.TempDir()
	s := &Service{
		AutostartDir:       filepath.Join(root, "user", "autostart"),
		SystemAutostartDir: filepath.Join(root, "etc"),
		App: func() (string, error) {
			if app == "" {
				return "", fs.ErrNotExist
			}
			return app, nil
		},
	}
	if system {
		write(t, filepath.Join(s.SystemAutostartDir, entryName), "[Desktop Entry]\n")
	}
	return s
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func userEntry(t *testing.T, s *Service) string {
	t.Helper()
	p := filepath.Join(s.AutostartDir, entryName)
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("mode %v %v, want 0644", fi.Mode(), err)
	}
	if left, _ := os.ReadDir(s.AutostartDir); len(left) != 1 {
		t.Errorf("temporary files left: %v", left)
	}
	return string(b)
}

func noUserEntry(t *testing.T, s *Service) {
	t.Helper()
	if _, err := os.Lstat(filepath.Join(s.AutostartDir, entryName)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the user entry is there: %v", err)
	}
}

func TestTrayAutostartOff(t *testing.T) {
	for _, system := range []bool{true, false} {
		for _, old := range []string{"", "[Desktop Entry]\nExec=other\n"} {
			s := testAutostart(t, system, "/opt/cloudferry-app")
			if old != "" {
				write(t, filepath.Join(s.AutostartDir, entryName), old)
				if err := os.Chmod(filepath.Join(s.AutostartDir, entryName), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := s.SetTrayAutostart(false); err != nil {
				t.Fatal(err)
			}
			if got := userEntry(t, s); !strings.HasPrefix(got, "[Desktop Entry]\n") || !strings.Contains(got, "\nHidden=true\n") {
				t.Errorf("system=%v old=%q: %q", system, old, got)
			}
		}
	}
}

func TestTrayAutostartOnWithSystemEntry(t *testing.T) {
	s := testAutostart(t, true, "/opt/cloudferry-app")
	if err := s.SetTrayAutostart(true); err != nil { // no user file
		t.Fatal(err)
	}
	write(t, filepath.Join(s.AutostartDir, entryName), "[Desktop Entry]\nHidden=true\n")
	if err := s.SetTrayAutostart(true); err != nil {
		t.Fatal(err)
	}
	noUserEntry(t, s)
}

func TestTrayAutostartOnWithoutSystemEntry(t *testing.T) {
	for app, want := range map[string][2]string{
		"/opt/cloudferry-app": {`"/opt/cloudferry-app"`, "/opt/cloudferry-app"},
		"/o p/cloudferry-app": {`"/o p/cloudferry-app"`, "/o p/cloudferry-app"},
		// Desktop Entry Specification: quoting first, then the string escape
		// doubles every backslash; "%%" is a literal percent in Exec only, and such
		// a path runs through env (GLib cannot find it as the program).
		"/o p/100%/a\"b$c`d\\e/cloudferry-app": {
			`env "/o p/100%%/a\\"b\\$c\\` + "`" + `d\\\\e/cloudferry-app"`,
			"/o p/100%/a\"b$c`d\\\\e/cloudferry-app",
		},
	} {
		s := testAutostart(t, false, app)
		write(t, filepath.Join(s.AutostartDir, entryName), "[Desktop Entry]\nHidden=true\n")
		if err := os.Chmod(filepath.Join(s.AutostartDir, entryName), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := s.SetTrayAutostart(true); err != nil {
			t.Fatal(err)
		}
		got := userEntry(t, s)
		for _, line := range []string{"[Desktop Entry]", "Type=Application", "Name=CloudFerry", "Icon=cloudferry",
			"Terminal=false", "X-GNOME-Autostart-enabled=true", "Exec=" + want[0] + " --background", "TryExec=" + want[1]} {
			if !strings.Contains("\n"+got, "\n"+line+"\n") {
				t.Errorf("app %q: no line %q in\n%s", app, line, got)
			}
		}
		if strings.Contains(got, "Hidden") {
			t.Errorf("still hidden:\n%s", got)
		}
	}
}

func TestTrayAutostartOnWithoutApp(t *testing.T) {
	s := testAutostart(t, false, "")
	if err := s.SetTrayAutostart(true); err != nil {
		t.Fatal(err)
	}
	noUserEntry(t, s)
	write(t, filepath.Join(s.AutostartDir, entryName), "[Desktop Entry]\nHidden=true\n")
	if err := s.SetTrayAutostart(true); err != nil {
		t.Fatal(err)
	}
	noUserEntry(t, s)
}

func TestTrayAutostartErrors(t *testing.T) {
	s := testAutostart(t, false, "/a\nb/cloudferry-app")
	if err := s.SetTrayAutostart(true); err == nil {
		t.Error("a line break in the path: no error")
	}
	noUserEntry(t, s)

	s = testAutostart(t, false, "")
	s.App = func() (string, error) { return "", errors.New("boom") }
	if err := s.SetTrayAutostart(true); err == nil {
		t.Error("a failing app lookup: no error")
	}

	// Never write relative to the current directory.
	s = testAutostart(t, false, "/opt/cloudferry-app")
	s.AutostartDir = ""
	if err := s.SetTrayAutostart(false); err == nil {
		t.Error("no autostart folder: no error")
	}
	if err := s.RemoveTrayAutostart(); err == nil {
		t.Error("remove with no autostart folder: no error")
	}
}

func TestTrayAutostartUnwritable(t *testing.T) {
	s := testAutostart(t, false, "/opt/cloudferry-app")
	file := filepath.Join(t.TempDir(), "file")
	write(t, file, "x")
	s.AutostartDir = filepath.Join(file, "autostart")
	for _, on := range []bool{false, true} {
		if err := s.SetTrayAutostart(on); err == nil {
			t.Errorf("on=%v: no error", on)
		}
	}
}

func TestRemoveTrayAutostart(t *testing.T) {
	s := testAutostart(t, true, "")
	if err := s.RemoveTrayAutostart(); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(s.AutostartDir, entryName), "[Desktop Entry]\n")
	if err := s.RemoveTrayAutostart(); err != nil {
		t.Fatal(err)
	}
	noUserEntry(t, s)
	if _, err := os.Stat(filepath.Join(s.SystemAutostartDir, entryName)); err != nil {
		t.Errorf("the system entry must stay: %v", err)
	}
}

func TestNewServiceAutostartDirs(t *testing.T) {
	for _, c := range []struct{ xdg, want string }{
		{"/x/conf", "/x/conf/autostart"},
		{"relative", "/home/u/.config/autostart"},
	} {
		s, err := NewService(func(k string) string {
			return map[string]string{"HOME": "/home/u", "XDG_CONFIG_HOME": c.xdg}[k]
		})
		if err != nil || s.AutostartDir != c.want || s.SystemAutostartDir != "/etc/xdg/autostart" {
			t.Errorf("%q: %+v %v", c.xdg, s, err)
		}
	}
}

func TestRefresh(t *testing.T) {
	var calls []string
	s := &Service{UnitDir: t.TempDir(), Systemctl: func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return nil, nil
	}}
	bin := filepath.Join(t.TempDir(), "cloudferry")
	if err := os.WriteFile(bin, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(s.UnitDir, ServiceName)

	if written, err := s.Refresh(bin); written || err != nil || len(calls) != 0 {
		t.Fatalf("no unit: %v %v %v", written, err, calls)
	}
	if _, err := os.Stat(unit); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("no unit: one was written: %v", err)
	}

	write(t, unit, unitMarker+"\nold\n")
	if written, err := s.Refresh(bin); !written || err != nil || strings.Join(calls, "|") != "daemon-reload" {
		t.Fatalf("own unit: %v %v %v", written, err, calls)
	}
	if b, _ := os.ReadFile(unit); string(b) != s.UnitText(bin) {
		t.Errorf("unit %q", b)
	}

	calls = nil
	write(t, unit, "[Service]\n")
	// Someone else's unit is left alone, and an update does not fail because of it.
	if written, err := s.Refresh(bin); written || err != nil || len(calls) != 0 {
		t.Fatalf("foreign unit: %v %v %v", written, err, calls)
	}
	if err := s.Install(bin); err == nil || len(calls) != 0 {
		t.Fatalf("install over a foreign unit: %v %v", err, calls)
	}
	if b, _ := os.ReadFile(unit); string(b) != "[Service]\n" {
		t.Errorf("foreign unit changed: %q", b)
	}
}
