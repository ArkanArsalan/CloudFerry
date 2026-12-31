package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestInstallCommand(t *testing.T) {
	tests := []struct {
		kind       Kind
		name, want string
	}{
		{"deb", debName, aptPrefix},
		{"dnf", "cloudferry-1.2.0-1.x86_64.rpm", "pkexec dnf install -y "},
		{"zypper", "cloudferry-1.2.0-1.x86_64.rpm", "pkexec zypper --non-interactive install --allow-unsigned-rpm "},
		{"pacman", "cloudferry-1.2.0-1-x86_64.pkg.tar.zst", "pkexec pacman -U --noconfirm "},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind), func(t *testing.T) {
			f := newFixture(t, tt.kind)
			f.publish(tt.name, f.body)
			f.start()
			f.waitRelaunch()
			line := f.commands()[0]
			file, ok := strings.CutPrefix(line, tt.want)
			if !ok || filepath.Base(file) != tt.name || filepath.Dir(filepath.Dir(file)) != f.cache {
				t.Errorf("command = %q", line)
			}
		})
	}
}

func TestInstallResult(t *testing.T) {
	const same = "cloudferry v1.1.0\n"
	const cancelled = "You cancelled the password."
	const notAllowed = "You are not allowed to install programs on this computer."
	const notInstalled = "The new version was not installed."
	tests := []struct {
		name, version string
		install       answer
		want          string // empty: installed
	}{
		{"zypper 102", "cloudferry 1.2.0", answer{code: 102, out: "reboot needed"}, ""},
		{"zypper 106", "cloudferry v1.2.0", answer{code: 106}, ""},
		{"error but installed", "cloudferry 1.2.0", answer{code: -1, err: os.ErrNotExist}, ""},
		{"password cancelled", same, answer{code: 126, out: "Request dismissed"}, cancelled},
		{"not allowed", same, answer{code: 127, out: "Not authorized"}, notAllowed},
		{"last line", same, answer{code: 100, out: "Reading\r\nE: Could not get lock\n\n  \n"}, "E: Could not get lock"},
		{"long line", same, answer{code: 1, out: strings.Repeat("é", 400)}, strings.Repeat("é", 300)},
		{"no output", same, answer{code: 1}, notInstalled},
		{"exit 0, old version", same, answer{out: "Complete!"}, notInstalled},
		{"other version", "cloudferry 1.3.0", answer{}, notInstalled},
		{"release candidate", "cloudferry 1.2.0-rc1", answer{}, notInstalled},
		{"unreadable version", "cloudferry dev", answer{}, notInstalled},
		{"could not run", same, answer{code: -1, err: os.ErrNotExist}, "The installer could not be started."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logged := captureLog(t)
			f := newFixture(t, "zypper")
			f.publish("cloudferry-1.2.0-1.x86_64.rpm", f.body)
			f.install, f.version = tt.install, tt.version
			f.start()
			if tt.want == "" {
				f.waitRelaunch()
				// A success that did not look like one is written down.
				clean := tt.install.code == 0 && tt.install.err == nil
				want := fmt.Sprintf("exit code %d, error %v, output: %s", tt.install.code, tt.install.err, tt.install.out)
				if got := logged.String(); strings.Contains(got, want) == clean {
					t.Errorf("log = %q, want %q: %v", got, want, !clean)
				}
				return
			}
			s := f.waitFor(PhaseFailed)
			if s.Error != tt.want {
				t.Errorf("error = %q, want %q", s.Error, tt.want)
			}
			if len(f.commands()) != 2 || len(f.files()) != 0 || len(f.relaunch) != 0 {
				t.Errorf("commands %q, files %v", f.commands(), f.files())
			}
		})
	}
}

type entry struct {
	name, body string
	kind       byte
	mode       int64
}

func archive(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	w := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Typeflag: e.kind, Mode: e.mode, Size: int64(len(e.body))}
		if e.kind == tar.TypeSymlink || e.kind == tar.TypeLink {
			h.Linkname, h.Size = e.body, 0
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := w.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const (
	tarName = "cloudferry-1.2.0-linux-x86_64.tar.gz"
	top     = "cloudferry-1.2.0-linux-x86_64/"
)

func dir(name string) entry { return entry{name: name, kind: tar.TypeDir, mode: 0o755} }
func file(name, body string) entry {
	return entry{name: name, body: body, kind: tar.TypeReg, mode: 0o644}
}
func script(name string) entry {
	return entry{name: name, body: "#!/bin/sh\n", kind: tar.TypeReg, mode: 0o755}
}

func TestTarball(t *testing.T) {
	marked := "# CloudFerry. Managed by CloudFerry.\n"
	tests := []struct{ name, extension, flag string }{
		{"no extension", "", "--no-nautilus"},
		{"own extension", marked, "--nautilus"},
		{"someone else's file", "print()\n", "--no-nautilus"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			if tt.extension != "" {
				p := filepath.Join(data, "nautilus-python", "extensions", "cloudferry_nautilus.py")
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(tt.extension), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			f := newFixture(t, "tarball")
			f.publish(tarName, archive(t, dir(top), script(top+"install.sh"), file(top+"bin/cloudferry", "new")))
			var runnable bool
			var unpacked string
			f.onRun = func(_ string, args []string) {
				info, err := os.Stat(args[2])
				// Windows has no execute bit: the script is run through bash.
				runnable = err == nil && (runtime.GOOS == "windows" || info.Mode()&0o100 != 0)
				b, _ := os.ReadFile(filepath.Join(filepath.Dir(args[2]), "bin", "cloudferry"))
				unpacked = string(b)
			}
			f.start()
			f.waitRelaunch()
			line := filepath.ToSlash(f.commands()[0])
			if !strings.HasPrefix(line, "env CLOUDFERRY_UPDATE=1 bash "+filepath.ToSlash(f.cache)+"/") ||
				!strings.HasSuffix(line, "/"+top+"install.sh "+tt.flag) {
				t.Errorf("command = %q", line)
			}
			if !runnable || unpacked != "new" || len(f.files()) != 0 {
				t.Errorf("runnable %v, unpacked %q, files %v", runnable, unpacked, f.files())
			}
		})
	}
}

// For the .tar.gz no pkexec runs, so 126 and 127 do not mean a password problem.
func TestTarballFails(t *testing.T) {
	f := newFixture(t, "tarball")
	f.publish(tarName, archive(t, script(top+"install.sh")))
	f.install = answer{code: 127, out: "Missing: gtk4\nError: rclone is too old.\n"}
	f.version = "cloudferry 1.1.0"
	f.start()
	if s := f.waitFor(PhaseFailed); s.Error != "Error: rclone is too old." || s.Partial {
		t.Errorf("error = %q, partial = %v", s.Error, s.Partial)
	}
}

// The script installs more than the program whose version is read, so for the
// .tar.gz the script must also succeed.
func TestTarballPartly(t *testing.T) {
	for name, a := range map[string]answer{
		"failed":      {code: 1, out: "Error: no space left"},
		"did not run": {code: -1, err: os.ErrNotExist},
		"was stopped": {code: -1},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "tarball")
			f.publish(tarName, archive(t, script(top+"install.sh")))
			f.install = a // "cloudferry version" already prints 1.2.0
			f.start()
			if s := f.waitFor(PhaseFailed); s.Error != "The update was only partly installed. Try again." || !s.Partial {
				t.Errorf("error = %q, partial = %v", s.Error, s.Partial)
			}
			if len(f.commands()) != 2 || len(f.relaunch) != 0 || len(f.files()) != 0 {
				t.Errorf("commands %q, files %v", f.commands(), f.files())
			}
			if s := f.check(); s.Phase != PhaseFailed || !s.Partial {
				t.Errorf("after Check: %+v", s)
			}
			if err := f.u.Start(); err != nil {
				t.Fatal(err)
			}
			f.waitFor(PhaseFailed)
			f.set(func() {
				for _, s := range f.states {
					if s.Phase == PhaseDownloading && s.Partial {
						t.Errorf("a new try still says partial: %+v", s)
					}
				}
			})
		})
	}
}

func TestTarballDamaged(t *testing.T) {
	for name, body := range map[string][]byte{
		"not an archive": []byte("plain text"),
		"no install.sh":  archive(t, file(top+"README.md", "x")),
		"escapes":        archive(t, script(top+"install.sh"), file("../out", "x")),
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, "tarball")
			f.publish(tarName, body)
			f.start()
			if s := f.waitFor(PhaseFailed); s.Error != "The download is damaged. Try again." {
				t.Errorf("error = %q", s.Error)
			}
			if len(f.commands()) != 0 || len(f.files()) != 0 {
				t.Errorf("commands %q, files %v", f.commands(), f.files())
			}
		})
	}
}

func TestUnpackReason(t *testing.T) {
	full := &fs.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC}
	if got := unpackReason(full); got != "Could not save the download. Check the free disk space and try again." {
		t.Errorf("full disk: %q", got)
	}
	if got := unpackReason(io.ErrUnexpectedEOF); got != "The download is damaged. Try again." {
		t.Errorf("broken archive: %q", got)
	}
}

func TestUnpackRefuses(t *testing.T) {
	link := func(kind byte, target string) entry { return entry{name: "a/link", body: target, kind: kind} }
	tests := map[string][]entry{
		"absolute path":    {file("/etc/passwd", "x")},
		"parent":           {file("../out", "x")},
		"parent inside":    {file("a/../out", "x")},
		"symlink outside":  {link(tar.TypeSymlink, "/etc")},
		"relative symlink": {link(tar.TypeSymlink, "../..")},
		"hard link":        {link(tar.TypeLink, "/etc/passwd")},
		"device":           {{name: "a/dev", kind: tar.TypeChar}},
		"same file twice":  {file("a", "x"), file("a", "y")},
		"over the limit":   {file("a", "12345678"), file("b", "123")},
	}
	for name, entries := range tests {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "a.tar.gz")
			if err := os.WriteFile(src, archive(t, entries...), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := unpack(src, filepath.Join(root, "out"), 10); err == nil {
				t.Error("accepted")
			}
			if _, err := os.Lstat(filepath.Join(root, "passwd")); err == nil {
				t.Error("wrote outside")
			}
		})
	}
	if f := newFixture(t, "tarball"); f.u.maxUnpacked != 500<<20 {
		t.Errorf("maxUnpacked = %d", f.u.maxUnpacked)
	}
}

func TestExecRunner(t *testing.T) {
	ctx := context.Background()
	t.Setenv("TMPDIR", t.TempDir()) // where the output file goes
	out, code, err := ExecRunner(ctx, "sh", "-c", "echo one; echo two >&2; exit 3")
	if out != "one\ntwo\n" || code != 3 || err != nil {
		t.Errorf("got %q, %d, %v", out, code, err)
	}
	// Much output neither blocks nor stays in memory: the end is kept.
	out, code, err = ExecRunner(ctx, "sh", "-c", "head -c 1000000 /dev/zero; echo end")
	if len(out) != maxOutput || !strings.HasSuffix(out, "end\n") || code != 0 || err != nil {
		t.Errorf("got %d bytes, %d, %v", len(out), code, err)
	}
	// A program left behind that holds the output does not hold up the result.
	if out, code, err = ExecRunner(ctx, "sh", "-c", "sleep 2 & echo done"); out != "done\n" || code != 0 || err != nil {
		t.Errorf("got %q, %d, %v", out, code, err)
	}
	if _, _, err := ExecRunner(ctx, "/does/not/exist"); err == nil {
		t.Error("no error for a missing program")
	}
}
