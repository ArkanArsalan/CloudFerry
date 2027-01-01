package update

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
)

// Kind is how CloudFerry was installed: "deb", "dnf", "zypper", "pacman",
// "tarball", "inno" (the Windows installer), or "" when only the download page
// can help.
type Kind string

// Runner runs a command without a shell. code is the exit code; err means the
// command could not run.
type Runner func(ctx context.Context, name string, args ...string) (out string, code int, err error)

// goarch is a variable for the tests.
var goarch = runtime.GOARCH

// Detect decides from the path of the running app how it was installed. look
// is exec.LookPath.
func Detect(ctx context.Context, appPath, home string, look func(string) (string, error), run Runner) Kind {
	if goarch != "amd64" || appPath == "" { // releases are built for amd64 only
		return ""
	}
	if kind, only := detectSetup(appPath); only {
		return kind
	}
	if home != "" && appPath == filepath.Join(home, ".local", "bin", "cloudferry-app") {
		return "tarball"
	}
	if _, err := look("pkexec"); err != nil {
		return ""
	}
	says := func(want, name string, args ...string) bool {
		out, code, err := run(ctx, name, args...)
		return err == nil && code == 0 && strings.TrimSpace(out) == want
	}
	switch {
	case says("cloudferry: "+appPath, "dpkg-query", "-S", appPath):
		return "deb"
	case says("cloudferry", "rpm", "-qf", "--qf", "%{NAME}", appPath):
		for _, k := range []Kind{"dnf", "zypper"} {
			if _, err := look(string(k)); err == nil {
				return k
			}
		}
	case says("cloudferry", "pacman", "-Qqo", appPath):
		return "pacman"
	}
	return ""
}
