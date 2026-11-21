package linux

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// mount is one entry of the mount table.
type mount struct {
	Point string // absolute mount point, unescaped
	FS    string // filesystem type, for example "ext4" or "fuse.rclone"
}

// CheckSyncDir returns nil if path may be used as a sync folder. It returns
// an error naming the mount point and filesystem type if path is a mount
// point (of any type, "/" included) or lies inside a FUSE or network
// filesystem. A path that does not exist yet is judged by its nearest
// existing ancestor. Failure to read the mount table is an error (fail
// closed).
func CheckSyncDir(path string) error {
	mounts, err := readMounts(mountInfoPath)
	if err != nil {
		return err
	}
	// First check, from the mount table alone: no system call touches path,
	// so a mount root (a hung FUSE mount) is refused without a request to it.
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := checkAgainstMounts(abs, mounts); err != nil {
		return err
	}
	resolved, err := resolveExisting(path)
	if err != nil {
		return err
	}
	if err := checkAgainstMounts(resolved, mounts); err != nil {
		return err
	}
	// Second, independent check; both must pass (defence in depth).
	return checkStatfs(existingPart(resolved))
}

// mountInfoPath is the mount table; a variable so tests can point it at a file.
var mountInfoPath = "/proc/self/mountinfo"

func readMounts(file string) ([]mount, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	defer f.Close()
	mounts, err := parseMountInfo(f)
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	return mounts, nil
}

// MountPoints returns the cleaned mount points of the mount table. It reads
// the table only: no system call is made on any of the paths. Failure to read
// it is an error (callers fail closed).
func MountPoints() (map[string]bool, error) {
	mounts, err := readMounts(mountInfoPath)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(mounts))
	for _, m := range mounts {
		out[filepath.Clean(m.Point)] = true
	}
	return out, nil
}

// resolveExisting makes path absolute, resolves symlinks in its nearest
// existing ancestor and appends the part that does not exist.
func resolveExisting(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	existing, tail := abs, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("stat %s: %w", existing, err)
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", fmt.Errorf("no existing ancestor of %s", abs)
		}
		tail = filepath.Join(filepath.Base(existing), tail)
		existing = parent
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", fmt.Errorf("resolve %s: %w", existing, err)
	}
	if tail != "" {
		real = filepath.Join(real, tail)
	}
	return real, nil
}

// parseMountInfo parses /proc/self/mountinfo (proc(5)). The mount point is
// field 5, the filesystem type the first field after the " - " separator.
func parseMountInfo(r io.Reader) ([]mount, error) {
	var out []mount
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		sep := -1
		for i := 6; i < len(fields); i++ {
			if fields[i] == "-" {
				sep = i
				break
			}
		}
		if len(fields) < 5 || sep < 0 || sep+1 >= len(fields) {
			return nil, fmt.Errorf("mountinfo line %d: malformed", n)
		}
		out = append(out, mount{Point: unescapeMount(fields[4]), FS: fields[sep+1]})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// unescapeMount decodes the octal escapes the kernel uses for space, tab,
// newline and backslash.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil && isMountEscape(byte(v)) {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isMountEscape(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\\' }

// checkAgainstMounts applies the sync-folder rules to a resolved absolute
// path and a parsed mount table.
func checkAgainstMounts(resolvedPath string, mounts []mount) error {
	p := filepath.Clean(resolvedPath)
	var best *mount
	for i := range mounts {
		m := &mounts[i]
		mp := filepath.Clean(m.Point)
		if !containsPath(mp, p) {
			continue
		}
		if best == nil || len(mp) >= len(filepath.Clean(best.Point)) {
			best = m
		}
	}
	if best == nil {
		return nil
	}
	mp := filepath.Clean(best.Point)
	if p == mp {
		return fmt.Errorf("%s is a mount point (%s filesystem); a sync folder cannot be a mount point", p, best.FS)
	}
	if badFS(best.FS) {
		return fmt.Errorf("%s lies inside the %s filesystem mounted at %s; sync folders must be on a local filesystem", p, best.FS, mp)
	}
	return nil
}

// containsPath reports whether p equals base or lies inside it, element by
// element.
func containsPath(base, p string) bool {
	if base == p || base == "/" {
		return true
	}
	return strings.HasPrefix(p, base+"/")
}

func badFS(t string) bool {
	if t == "fuse" || strings.HasPrefix(t, "fuse.") {
		return true
	}
	switch t {
	case "nfs", "nfs4", "cifs", "smb3", "smbfs", "9p", "davfs", "ceph", "afs",
		"glusterfs", "lustre", "virtiofs", "vboxsf", "ncpfs", "coda":
		return true
	}
	return false
}

// InnerMounts returns the mount points strictly inside path (not path
// itself), sorted. Failure to read the mount table is an error (fail closed).
// path should already be symlink-resolved.
func InnerMounts(path string) ([]string, error) {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	defer f.Close()
	mounts, err := parseMountInfo(f)
	if err != nil {
		return nil, fmt.Errorf("read mount table: %w", err)
	}
	return innerMounts(path, mounts), nil
}

func innerMounts(path string, mounts []mount) []string {
	p := filepath.Clean(path)
	seen := map[string]bool{}
	var out []string
	for _, m := range mounts {
		mp := filepath.Clean(m.Point)
		if mp != p && containsPath(p, mp) && !seen[mp] {
			seen[mp] = true
			out = append(out, mp)
		}
	}
	sort.Strings(out)
	return out
}

// FSType returns the filesystem type of the mount that contains path (the
// longest matching mount point), for example "ext4" or "tmpfs". A path that
// does not exist yet is judged by its nearest existing ancestor.
func FSType(path string) (string, error) {
	resolved, err := resolveExisting(path)
	if err != nil {
		return "", err
	}
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "", fmt.Errorf("read mount table: %w", err)
	}
	defer f.Close()
	mounts, err := parseMountInfo(f)
	if err != nil {
		return "", fmt.Errorf("read mount table: %w", err)
	}
	return fsTypeOf(resolved, mounts), nil
}

func fsTypeOf(resolvedPath string, mounts []mount) string {
	p := filepath.Clean(resolvedPath)
	best, bestLen := "", -1
	for _, m := range mounts {
		mp := filepath.Clean(m.Point)
		if containsPath(mp, p) && len(mp) >= bestLen {
			best, bestLen = m.FS, len(mp)
		}
	}
	return best
}
