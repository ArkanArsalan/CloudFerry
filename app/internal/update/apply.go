package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const (
	notInstalled    = "The new version was not installed."
	partlyInstalled = "The update was only partly installed. Try again."
	maxOutput       = 64 << 10
)

// install runs the installer for this kind. The Windows setup is only started
// here: the version is compared at the next start of the app. For a package the version of the
// installed program decides about success: zypper, for one, can fail after
// installing. The script of the .tar.gz must also succeed, because it installs
// more than that program.
func (u *Updater) install(dir, file, sum string, rel Release) error {
	// The file may have been on the disk for a long time, waiting.
	if err := verify(file, sum); err != nil {
		return err
	}
	if u.o.Kind == kindInno {
		var err error
		u.setupEnded, err = u.startSetup(file, rel.Version)
		return err
	}
	name, args, err := u.installCommand(dir, file, rel)
	if err != nil {
		return err
	}
	// Never cancelled: a half-done install is worse than a slow one.
	out, code, err := u.o.Run(context.Background(), name, args...)
	installed := u.installed(rel.Version)
	clean := err == nil && code == 0
	cause := fmt.Errorf("%s: exit code %d, error %v, output: %s", name, code, err, out)
	switch {
	case installed && (clean || u.o.Kind != "tarball"):
		if !clean {
			log.Printf("update to %s: installed, although %v", rel.Version, cause)
		}
		return nil
	case installed:
		return failure{partlyInstalled, cause}
	case err != nil:
		return failure{"The installer could not be started.", cause}
	case code == 126 && name == "pkexec":
		return failure{"You cancelled the password.", cause}
	case code == 127 && name == "pkexec":
		return failure{"You are not allowed to install programs on this computer.", cause}
	case code != 0 && lastLine(out) != "":
		return failure{lastLine(out), cause}
	}
	return failure{notInstalled, cause}
}

func (u *Updater) installCommand(dir, file string, rel Release) (string, []string, error) {
	switch u.o.Kind {
	case "deb":
		// Nothing can answer a question of dpkg about a changed config file: keep the old one.
		return "pkexec", []string{"apt-get", "install", "-y", "-o", "DPkg::Lock::Timeout=60",
			"-o", "Dpkg::Options::=--force-confdef", "-o", "Dpkg::Options::=--force-confold", file}, nil
	case "dnf":
		return "pkexec", []string{"dnf", "install", "-y", file}, nil
	case "zypper":
		return "pkexec", []string{"zypper", "--non-interactive", "install", "--allow-unsigned-rpm", file}, nil
	case "pacman":
		return "pkexec", []string{"pacman", "-U", "--noconfirm", file}, nil
	case "tarball":
		unpacked := filepath.Join(dir, "unpacked")
		if err := unpack(file, unpacked, u.maxUnpacked); err != nil {
			return "", nil, failure{unpackReason(err), err}
		}
		script := filepath.Join(unpacked, strings.TrimSuffix(rel.FileName, ".tar.gz"), "install.sh")
		if _, err := os.Stat(script); err != nil {
			return "", nil, failure{damaged, err}
		}
		nautilus := "--no-nautilus"
		if ownNautilusExtension() {
			nautilus = "--nautilus"
		}
		// Through bash: env would read a path with "=" as a variable.
		return "env", []string{"CLOUDFERRY_UPDATE=1", "bash", script, nautilus}, nil
	}
	return "", nil, fmt.Errorf("no installer for kind %q", u.o.Kind)
}

// unpackReason tells a full disk from a broken archive.
func unpackReason(err error) string {
	if errors.Is(err, syscall.ENOSPC) {
		return cannotSave
	}
	return damaged
}

// ownNautilusExtension reports whether the user installed the Files extension
// for themselves. Path and marker are those of internal/platform/linux.
func ownNautilusExtension() bool {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		data = filepath.Join(home, ".local", "share")
	}
	b, err := os.ReadFile(filepath.Join(data, "nautilus-python", "extensions", "cloudferry_nautilus.py"))
	return err == nil && bytes.Contains(b[:min(len(b), 256)], []byte("Managed by CloudFerry"))
}

// unpack extracts a .tar.gz of folders and files into dest, at most limit bytes.
// The release archive has no links, so none are accepted.
func unpack(archive, dest string, limit int64) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(h.Name, "/")
		if !filepath.IsLocal(name) || slices.Contains(strings.Split(name, "/"), "..") {
			return fmt.Errorf("unsafe path %q", h.Name)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o700)
		case tar.TypeReg:
			if h.Size > limit {
				return fmt.Errorf("unpacked files are %w", errTooLarge)
			}
			limit -= h.Size // the reader gives no more than h.Size
			err = unpackFile(root, name, os.FileMode(0o600|h.Mode&0o100), r)
		default:
			return fmt.Errorf("%q is not a file or folder", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func unpackFile(root *os.Root, name string, mode os.FileMode, r io.Reader) error {
	if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer f.Close() // for the error path; closed below otherwise
	if _, err := io.Copy(f, r); err != nil {
		return err
	}
	return f.Close()
}

// installed reports whether the program next to the app now has version want.
func (u *Updater) installed(want Version) bool {
	program := filepath.Join(filepath.Dir(u.o.AppPath), "cloudferry")
	out, code, err := u.o.Run(context.Background(), program, "version")
	f := strings.Fields(out) // "cloudferry 1.2.0"
	if err != nil || code != 0 || len(f) == 0 {
		return false
	}
	v, ok := ParseVersion(f[len(f)-1])
	return ok && v == want
}

// restart makes the new daemon run, then has the app started again. The
// download is already removed.
func (u *Updater) restart(version string, skip <-chan struct{}) {
	u.change(func(s *State) { s.Phase = PhaseRestarting })
	// The password dialog can stay open for long: work may have started since.
	// Not for ever, because the installed version is not running yet.
	ctx, done := context.WithTimeout(context.Background(), u.restartWait)
	defer done()
	if err := u.waitUntilFree(ctx, skip, func() {}); err != nil {
		log.Printf("restart after the update: work still runs after %s", u.restartWait)
	}
	for _, args := range [][]string{{"--user", "daemon-reload"}, {"--user", "restart", "cloudferry.service"}} {
		out, code, err := u.o.Run(context.Background(), "systemctl", args...)
		if err == nil && code == 0 {
			continue
		}
		log.Printf("restart after the update: systemctl %v: exit code %d, error %v, output: %s", args, code, err, out)
		// 5: the unit is not installed (install.sh --no-service), so there is nothing to restart.
		if err == nil && code == 5 && args[1] == "restart" {
			continue
		}
		u.finish(PhaseInstalled, "CloudFerry could not restart. Log out and in again to finish.")
		return
	}
	u.o.Relaunch(version)
}

// lastLine is the last line with text, at most 300 characters.
func lastLine(out string) string {
	lines := strings.FieldsFunc(out, func(r rune) bool { return r == '\n' || r == '\r' })
	for _, l := range slices.Backward(lines) {
		if l = strings.TrimSpace(l); l != "" {
			r := []rune(l)
			return string(r[:min(len(r), 300)])
		}
	}
	return ""
}

// ExecRunner is the Runner of the real program; out holds the end of what the
// command wrote. The output goes to a file, not a pipe: a package manager then
// cannot block on a reader, and is not stopped by a broken pipe if the app
// quits during an install.
func ExecRunner(ctx context.Context, name string, args ...string) (string, int, error) {
	f, done, err := outputFile()
	if err != nil {
		return "", -1, err
	}
	defer done()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = f, f
	noWindow(cmd)
	if err := cmd.Run(); cmd.ProcessState == nil {
		return "", -1, err
	}
	info, err := f.Stat()
	if err != nil {
		return "", -1, err
	}
	out, err := io.ReadAll(io.NewSectionReader(f, max(0, info.Size()-maxOutput), maxOutput))
	return string(out), cmd.ProcessState.ExitCode(), err
}
