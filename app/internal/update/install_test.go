package update

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	const home = "/home/u"
	const app = "/usr/bin/cloudferry-app"
	local := filepath.FromSlash(home + "/.local/bin/cloudferry-app")
	const (
		dpkg = "dpkg-query -S " + app
		rpm  = "rpm -qf --qf %{NAME} " + app
		pac  = "pacman -Qqo " + app
	)
	type owns map[string]string // command line: its output; any other command fails

	tests := []struct {
		name, path, arch string
		tools            string // programs found by look
		owns             owns
		want             Kind
	}{
		{"deb", app, "amd64", "pkexec", owns{dpkg: "cloudferry: " + app + "\n"}, "deb"},
		{"dnf", app, "amd64", "pkexec dnf", owns{rpm: "cloudferry"}, "dnf"},
		{"zypper", app, "amd64", "pkexec zypper", owns{rpm: "cloudferry"}, "zypper"},
		{"dnf first", app, "amd64", "pkexec zypper dnf", owns{rpm: "cloudferry"}, "dnf"},
		{"pacman", app, "amd64", "pkexec", owns{pac: "cloudferry\n"}, "pacman"},
		{"tarball", local, "amd64", "", nil, "tarball"},
		{"rpm without installer", app, "amd64", "pkexec", owns{rpm: "cloudferry"}, ""},
		{"deb without pkexec", app, "amd64", "", owns{dpkg: "cloudferry: " + app}, ""},
		{"rpm without pkexec", app, "amd64", "dnf", owns{rpm: "cloudferry"}, ""},
		{"pacman without pkexec", app, "amd64", "", owns{pac: "cloudferry"}, ""},
		{"other deb", app, "amd64", "pkexec", owns{dpkg: "cloudferry-app: " + app}, ""},
		{"other rpm", app, "amd64", "pkexec dnf", owns{rpm: "cloudferry-app"}, ""},
		{"other pacman", app, "amd64", "pkexec", owns{pac: "cloudferry-git"}, ""},
		{"not owned", app, "amd64", "pkexec dnf", nil, ""},
		{"other path", "/opt/cloudferry-app", "amd64", "pkexec dnf", nil, ""},
		{"no path", "", "amd64", "pkexec", nil, ""},
		{"arm tarball", local, "arm64", "", nil, ""},
		{"arm deb", app, "arm64", "pkexec", owns{dpkg: "cloudferry: " + app}, ""},
	}
	defer func(arch string) { goarch = arch }(goarch)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			goarch = tt.arch
			look := func(name string) (string, error) {
				for _, tool := range strings.Fields(tt.tools) {
					if tool == name {
						return "/usr/bin/" + name, nil
					}
				}
				return "", exec.ErrNotFound
			}
			run := func(_ context.Context, name string, args ...string) (string, int, error) {
				if out, ok := tt.owns[strings.Join(append([]string{name}, args...), " ")]; ok {
					return out, 0, nil
				}
				if name == "rpm" {
					return "cloudferry", 1, nil // a failed query never counts, whatever it prints
				}
				return "cloudferry", 0, errors.New("not found")
			}
			if got := Detect(context.Background(), tt.path, home, look, run); got != tt.want {
				t.Errorf("Detect = %q, want %q", got, tt.want)
			}
		})
	}
}
