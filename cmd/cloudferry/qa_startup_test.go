//go:build linux

package main

// Start at login (FR-42): the daemon API on top of the real Linux service with
// a fake systemctl and cgroup, and the package scripts with a fake systemctl.
// SAFETY: the real systemctl is never run.

import (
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
			svc := &linux.Service{
				Cgroup: func() ([]byte, error) { return []byte(c.cgroup), nil },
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
