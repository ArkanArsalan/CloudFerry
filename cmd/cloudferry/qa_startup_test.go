//go:build linux

package main

// Start at login (FR-42): the daemon API on top of the real Linux service with
// a fake systemctl and cgroup, and the package scripts with a fake systemctl.
// SAFETY: the real systemctl is never run.

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform/linux"
)

func TestQAStartupThroughTheAPI(t *testing.T) {
	for _, c := range []struct {
		name, cgroup string
		managed      bool
	}{
		{"service", "0::/user.slice/user-1000.slice/user@1000.service/app.slice/cloudferry.service\n", true},
		{"test copy in a terminal", "0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-dev.scope\n", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			var calls []string
			enabled := true
			autostart := t.TempDir()
			svc := &linux.Service{
				AutostartDir:       filepath.Join(autostart, "user"),
				SystemAutostartDir: filepath.Join(autostart, "etc"),
				App:                func() (string, error) { return "/opt/cloudferry-app", nil },
				Cgroup:             func() ([]byte, error) { return []byte(c.cgroup), nil },
				Systemctl: func(args ...string) ([]byte, error) {
					calls = append(calls, strings.Join(args, " "))
					switch args[0] {
					case "enable":
						enabled = true
					case "disable":
						enabled = false
					case "is-enabled":
						if enabled {
							return []byte("enabled\n"), nil
						}
						return []byte("disabled\n"), os.ErrInvalid // exit 1
					}
					return nil, nil
				},
			}
			dir := t.TempDir()
			be := &daemonBackend{startup: &startupSwitch{path: filepath.Join(dir, startupFile), svc: svc,
				log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
			cl, _ := onboardingBackend(t, qaEnv(dir), filepath.Join(dir, "config.toml"), be)

			v, err := cl.SetStartup(false)
			if err != nil || v.StartAtLogin || v.Managed != c.managed || v.Enabled {
				t.Fatalf("PUT off: %+v %v", v, err)
			}
			v, err = cl.Startup()
			if err != nil || v.StartAtLogin || (v.Note == "") != c.managed {
				t.Fatalf("GET: %+v %v", v, err)
			}
			_, err = os.Stat(filepath.Join(autostart, "user", autostartEntry))
			if (err == nil) != c.managed {
				t.Errorf("autostart entry written: %v, managed %v (%v)", err == nil, c.managed, err)
			}
			if !c.managed && len(calls) != 0 {
				t.Errorf("systemctl was called by a daemon that is not the service: %v", calls)
			}
			for _, call := range calls {
				if strings.Contains(call, "--now") || !strings.HasSuffix(call, " cloudferry.service") {
					t.Errorf("unexpected systemctl call %q", call)
				}
			}
		})
	}
}

// The package scripts: installing never enables the service for everybody, an
// upgrade does not run the removal step, and a failing systemctl is ignored.
func TestQAStartupPackageScripts(t *testing.T) {
	for _, c := range []struct {
		script, arg, want string
	}{
		{"postinstall.sh", "configure", "--global disable cloudferry.service\n"},
		{"postinstall.sh", "2", "--global disable cloudferry.service\n"},
		{"preremove.sh", "upgrade", ""},
		{"preremove.sh", "1", ""},
		{"preremove.sh", "remove", "--global disable cloudferry.service\n"},
		{"preremove.sh", "0", "--global disable cloudferry.service\n"},
		{"postupgrade-arch.sh", "1.1.0", "--global disable cloudferry.service\n"},
	} {
		t.Run(c.script+" "+c.arg, func(t *testing.T) {
			bin := t.TempDir()
			log := filepath.Join(bin, "calls")
			fake := "#!/bin/sh\necho \"$@\" >> \"" + log + "\"\nexit 1\n"
			if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte(fake), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", filepath.Join("..", "..", "packaging", "nfpm", c.script), c.arg)
			cmd.Env = []string{"PATH=" + bin} // nothing but the fake can be found
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if got, _ := os.ReadFile(log); string(got) != c.want {
				t.Errorf("systemctl calls %q, want %q", got, c.want)
			}
		})
	}
}

const autostartEntry = "io.github.arkanarsalan.cloudferry.desktop"

func TestQAServiceRefresh(t *testing.T) {
	e := newTestEnv(t)
	unitDir := filepath.Join(e.root, "units")
	unit := filepath.Join(unitDir, linux.ServiceName)
	var calls []string
	old := newService
	newService = func() (serviceOps, error) {
		return &linux.Service{UnitDir: unitDir, Systemctl: func(args ...string) ([]byte, error) {
			calls = append(calls, strings.Join(args, " "))
			return nil, nil
		}}, nil
	}
	t.Cleanup(func() { newService = old })
	choice := filepath.Join(e.root, "xs", "cloudferry", startupFile)
	if err := writeFileAtomic(choice, []byte(`{"start_at_login":false}`)); err != nil {
		t.Fatal(err)
	}
	refresh := func() (int, string) {
		var o, er bytes.Buffer
		code := run([]string{"service", "refresh"}, &o, &er)
		return code, o.String() + er.String()
	}

	if code, out := refresh(); code != 0 || !strings.Contains(out, "Nothing to do") || len(calls) != 0 {
		t.Errorf("no unit: %d %q %v", code, out, calls)
	}
	if err := writeFileAtomic(unit, []byte("# Managed by CloudFerry\nold\n")); err != nil {
		t.Fatal(err)
	}
	code, out := refresh()
	if code != 0 || !strings.Contains(out, "Updated") || strings.Join(calls, "|") != "daemon-reload" {
		t.Errorf("own unit: %d %q %v", code, out, calls)
	}
	if b, err := os.ReadFile(choice); err != nil || string(b) != `{"start_at_login":false}` {
		t.Errorf("the choice changed: %q %v", b, err)
	}

	calls = nil
	if err := writeFileAtomic(unit, []byte("[Service]\n")); err != nil {
		t.Fatal(err)
	}
	if code, out := refresh(); code != 0 || !strings.Contains(out, "left as it is") || strings.Count(out, "\n") != 1 || len(calls) != 0 {
		t.Errorf("foreign unit: %d %q %v", code, out, calls)
	}
	if b, _ := os.ReadFile(unit); string(b) != "[Service]\n" {
		t.Errorf("foreign unit changed: %q", b)
	}

	packaged := systemUnitPaths
	systemUnitPaths = []string{touch(t, linux.ServiceName)}
	t.Cleanup(func() { systemUnitPaths = packaged })
	if code, out := refresh(); code != 0 || !strings.Contains(out, "Nothing to do") || len(calls) != 0 {
		t.Errorf("package: %d %q %v", code, out, calls)
	}
}

// scripts/install.sh and uninstall.sh on a fake release download, with a
// temporary HOME and fake programs: the real CloudFerry and systemctl never run.
func TestQAInstallScriptAutostart(t *testing.T) {
	if _, err := os.Stat(filepath.Join("/etc/xdg/autostart", autostartEntry)); err == nil {
		t.Skip("the CloudFerry package is installed on this machine")
	}
	rel := t.TempDir()
	log := filepath.Join(rel, "calls")
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(rel, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"scripts/install.sh", "scripts/uninstall.sh",
		"packaging/desktop/cloudferry-app.desktop", "packaging/desktop/cloudferry-autostart.desktop"} {
		b, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		put(name, string(b))
	}
	put("bin/cloudferry", "#!/bin/sh\necho \"$@\" >> '"+log+"'\n")
	put("app/build/bin/cloudferry-app", "#!/bin/sh\n")
	put("app/build/appicon.svg", "<svg/>")
	put("lib/cloudferry/rclone", "#!/bin/sh\n")
	put("fake/ldconfig", "#!/bin/sh\necho libgtk-4.so.1 libwebkitgtk-6.0.so.4\n")

	// A HOME that needs every kind of escaping.
	home := filepath.Join(t.TempDir(), "h o%m$e`\"\\")
	entry := filepath.Join(home, "conf", "autostart", autostartEntry)
	conf := filepath.Join(home, "conf")
	script := func(name string, update string, args ...string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{filepath.Join(rel, "scripts", name)}, args...)...)
		cmd.Dir = rel // a relative XDG_CONFIG_HOME would end up here
		cmd.Env = []string{"PATH=" + filepath.Join(rel, "fake") + ":/usr/bin:/bin", "HOME=" + home,
			"XDG_CONFIG_HOME=" + conf, "XDG_DATA_HOME=" + filepath.Join(home, "data"),
			"CLOUDFERRY_UPDATE=" + update}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", name, err, out)
		}
		return string(out)
	}
	calls := func() string {
		b, _ := os.ReadFile(log)
		_ = os.Remove(log)
		return string(b)
	}

	script("install.sh", "", "--no-nautilus", "--dry-run")
	if _, err := os.Stat(entry); !os.IsNotExist(err) || calls() != "" {
		t.Fatalf("dry run changed something: %v", err)
	}

	script("install.sh", "", "--no-nautilus")
	if got := calls(); got != "service install\n" {
		t.Errorf("install: %q", got)
	}
	got, err := os.ReadFile(entry)
	if err != nil {
		t.Fatal(err)
	}
	// The same entry as the daemon writes.
	svc := &linux.Service{AutostartDir: t.TempDir(), SystemAutostartDir: t.TempDir(),
		App: func() (string, error) { return filepath.Join(home, ".local", "bin", "cloudferry-app"), nil }}
	if err := svc.SetTrayAutostart(true); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(svc.AutostartDir, autostartEntry))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("install.sh wrote\n%s\nthe daemon writes\n%s", got, want)
	}

	if err := os.WriteFile(entry, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	script("install.sh", "1", "--no-nautilus")
	if got := calls(); got != "service refresh\n" {
		t.Errorf("update: %q", got)
	}
	if b, _ := os.ReadFile(entry); string(b) != "mine\n" {
		t.Errorf("update touched the entry: %q", b)
	}

	script("uninstall.sh", "")
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Errorf("uninstall kept the entry: %v", err)
	}
	calls()

	// An update never brings back an entry that is gone.
	script("install.sh", "1", "--no-nautilus")
	if _, err := os.Stat(entry); !os.IsNotExist(err) || calls() != "service refresh\n" {
		t.Errorf("update wrote the entry: %v", err)
	}

	// A relative XDG_CONFIG_HOME is ignored, as the Go code does.
	conf = "relative"
	entry = filepath.Join(home, ".config", "autostart", autostartEntry)
	script("install.sh", "", "--no-nautilus")
	if _, err := os.Stat(entry); err != nil {
		t.Errorf("relative XDG_CONFIG_HOME: %v", err)
	}
	script("uninstall.sh", "")
	if _, err := os.Stat(entry); !os.IsNotExist(err) {
		t.Errorf("relative XDG_CONFIG_HOME, uninstall kept the entry: %v", err)
	}
	if _, err := os.Stat(filepath.Join(rel, "relative")); !os.IsNotExist(err) {
		t.Errorf("the relative folder was used: %v", err)
	}
	calls()

	// An entry that cannot be written is a warning; the service is still set up.
	conf = filepath.Join(home, "broken")
	dir := filepath.Join(conf, "autostart")
	entry = filepath.Join(dir, autostartEntry)
	if err := os.MkdirAll(conf, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		block func() error
	}{
		{"a file", func() error { return os.WriteFile(dir, nil, 0o644) }},
		{"a read-only folder", func() error { return os.Mkdir(dir, 0o500) }},
		{"no template", func() error {
			return os.Remove(filepath.Join(rel, "packaging/desktop/cloudferry-autostart.desktop"))
		}},
	} {
		if c.name == "a read-only folder" && os.Geteuid() == 0 {
			continue
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := c.block(); err != nil {
			t.Fatal(err)
		}
		out := script("install.sh", "", "--no-nautilus")
		if !strings.Contains(out, "Warning: could not write "+entry) {
			t.Errorf("%s: no warning: %s", c.name, out)
		}
		if got := calls(); got != "service install\n" {
			t.Errorf("%s: %q", c.name, got)
		}
		if left, _ := os.ReadDir(dir); len(left) != 0 {
			t.Errorf("%s: files left: %v", c.name, left)
		}
	}
}

// An update shows only the last line of a failed install.sh, so that line has
// to say what is missing. And "cloudferry" is copied last of the programs: the
// app reads its version to tell whether the update is installed.
func TestQAInstallScriptUpdateFailures(t *testing.T) {
	rel := t.TempDir()
	calls := filepath.Join(rel, "calls")
	put := func(name, text string) {
		t.Helper()
		p := filepath.Join(rel, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"scripts/install.sh", "packaging/desktop/cloudferry-app.desktop",
		"packaging/desktop/cloudferry-autostart.desktop"} {
		b, err := os.ReadFile(filepath.Join("..", "..", name))
		if err != nil {
			t.Fatal(err)
		}
		put(name, string(b))
	}
	fake := "#!/bin/sh\necho \"$0 $@\" >> '" + calls + "'\n"
	put("bin/cloudferry", fake)
	put("app/build/bin/cloudferry-app", "#!/bin/sh\n")
	put("app/build/appicon.svg", "<svg/>")
	put("lib/cloudferry/rclone", "#!/bin/sh\n")
	put("fake/dnf", fake) // only looked up, never run
	install := func(home, update string) (string, error) {
		cmd := exec.Command("bash", filepath.Join(rel, "scripts", "install.sh"), "--no-nautilus")
		cmd.Env = []string{"PATH=" + filepath.Join(rel, "fake") + ":/usr/bin:/bin", "HOME=" + home,
			"CLOUDFERRY_UPDATE=" + update}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}

	put("fake/ldconfig", "#!/bin/sh\n") // no library is there
	for update, want := range map[string]string{
		"1": "Missing: gtk4 webkitgtk6.0. Install them with: sudo dnf install gtk4 webkitgtk6.0\n",
		"": "Missing: gtk4 webkitgtk6.0\nInstall them with:  sudo dnf install gtk4 webkitgtk6.0\n" +
			"(or run this script again with --deps)\n",
	} {
		home := t.TempDir()
		out, err := install(home, update)
		if err == nil || out != want {
			t.Errorf("CLOUDFERRY_UPDATE=%q: %v, output %q, want %q", update, err, out, want)
		}
		if _, err := os.Stat(filepath.Join(home, ".local")); !os.IsNotExist(err) {
			t.Errorf("CLOUDFERRY_UPDATE=%q installed something: %v", update, err)
		}
	}

	put("fake/ldconfig", "#!/bin/sh\necho libgtk-4.so.1 libwebkitgtk-6.0.so.4\n")
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// A file where the folder of rclone must be: the script stops there.
	if err := os.WriteFile(filepath.Join(home, ".local", "lib"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := install(home, "1"); err == nil {
		t.Fatalf("no failure: %s", out)
	}
	if _, err := os.Stat(filepath.Join(bin, "cloudferry-app")); err != nil {
		t.Errorf("app not copied: %v", err)
	}
	if _, err := os.Stat(filepath.Join(bin, "cloudferry")); !os.IsNotExist(err) {
		t.Errorf("cloudferry copied before rclone: %v", err)
	}
	if b, _ := os.ReadFile(calls); len(b) != 0 {
		t.Errorf("ran %q", b)
	}
}
