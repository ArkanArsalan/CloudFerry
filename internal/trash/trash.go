// Package trash implements the local trash that holds files a sync removes or overwrites locally, including its index, restore and retention purge. It must not know about cloud providers or sync scheduling, and every path it touches must resolve inside its own root.
package trash

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

const runStamp = "20060102T150405Z"

var runIDRe = regexp.MustCompile(`^(\d{8}T\d{6}Z)-\d+$`)

// Variables so that tests can act as another drive or a failing disk.
var (
	rename      = os.Rename
	copyContent = io.Copy
)

// Item is one trashed file.
type Item struct {
	RunID   string    // directory name
	RunTime time.Time // parsed from RunID
	Path    string    // slash path relative to the sync folder
	Size    int64
}

// Trash is the trash of one pair: <data>/trash/<pair>. Inside it every
// directory named <UTC stamp>-<n> is one sync run.
type Trash struct{ Root string }

// parseRunID returns the run time of a valid run-id.
func parseRunID(name string) (time.Time, bool) {
	m := runIDRe.FindStringSubmatch(name)
	if m == nil {
		return time.Time{}, false
	}
	ts, err := time.Parse(runStamp, m[1])
	return ts, err == nil
}

// inside reports whether p lies strictly inside dir (both cleaned, lexical).
func inside(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// checkRoot refuses a Root that is empty, relative or a symlink. A missing
// Root is fine (exists is false): the trash is simply empty.
func (t Trash) checkRoot() (exists bool, err error) {
	if t.Root == "" || !filepath.IsAbs(t.Root) {
		return false, errors.New("trash: root must be an absolute path")
	}
	fi, err := os.Lstat(t.Root)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 || !fi.IsDir() {
		return false, fmt.Errorf("trash: %s is not a plain directory", t.Root)
	}
	return true, nil
}

// runDirs lists the valid run directories (plain directories, never symlinks).
func (t Trash) runDirs() (names []string, err error) {
	exists, err := t.checkRoot()
	if err != nil || !exists {
		return nil, err
	}
	ents, err := os.ReadDir(t.Root)
	if err != nil {
		return nil, err
	}
	for _, e := range ents {
		if _, ok := parseRunID(e.Name()); ok && e.Type().IsDir() { // IsDir is false for a symlink
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// runDir returns the validated path of a run directory.
func (t Trash) runDir(runID string) (string, error) {
	if _, ok := parseRunID(runID); !ok {
		return "", fmt.Errorf("trash: %q is not a run id", runID)
	}
	d := filepath.Join(t.Root, runID)
	if !inside(filepath.Clean(t.Root), d) {
		return "", fmt.Errorf("trash: %q is outside the trash", runID)
	}
	return d, nil
}

// List returns every trashed regular file, newest run first, then by path.
// Symlinks and other special files are skipped.
func (t Trash) List() ([]Item, error) {
	names, err := t.runDirs()
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, name := range names {
		rt, _ := parseRunID(name)
		dir := filepath.Join(t.Root, name)
		err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.Type().IsRegular() { // directories are walked; symlinks etc. skipped
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(dir, p)
			if err != nil {
				return err
			}
			items = append(items, Item{RunID: name, RunTime: rt, Path: filepath.ToSlash(rel), Size: fi.Size()})
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		switch {
		case !a.RunTime.Equal(b.RunTime):
			return a.RunTime.After(b.RunTime)
		case a.RunID != b.RunID:
			return a.RunID > b.RunID
		}
		return a.Path < b.Path
	})
	return items, nil
}

// cleanRel validates an item path: relative, no "..", not empty.
func cleanRel(p string) (string, error) {
	if p == "" || strings.ContainsRune(p, 0) || strings.ContainsRune(p, '\\') || path.IsAbs(p) || filepath.IsAbs(p) {
		return "", fmt.Errorf("trash: refusing path %q", p)
	}
	c := path.Clean(p)
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("trash: refusing path %q", p)
	}
	return c, nil
}

// noSymlinks checks that no existing component of p below base is a symlink or
// a junction (which Go reports as irregular).
func noSymlinks(base, p string) error {
	rel, err := filepath.Rel(base, p)
	if err != nil {
		return err
	}
	cur := base
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 {
			return fmt.Errorf("trash: refusing to go through the link %s", cur)
		}
	}
	return nil
}

// Restore moves one trashed file back into localRoot and returns the absolute
// path it was restored to. It never overwrites: an occupied name gets
// ".restored" (then ".restored-2", ...) before the extension.
func (t Trash) Restore(item Item, localRoot string) (restoredAs string, err error) {
	if _, err := t.checkRoot(); err != nil {
		return "", err
	}
	rel, err := cleanRel(item.Path)
	if err != nil {
		return "", err
	}
	runDir, err := t.runDir(item.RunID)
	if err != nil {
		return "", err
	}
	if localRoot == "" || !filepath.IsAbs(localRoot) {
		return "", errors.New("trash: the local folder must be an absolute path")
	}
	localRoot = filepath.Clean(localRoot)
	src := filepath.Join(runDir, filepath.FromSlash(rel))
	dst := filepath.Join(localRoot, filepath.FromSlash(rel))
	if !inside(runDir, src) || !inside(localRoot, dst) {
		return "", fmt.Errorf("trash: refusing path %q", item.Path)
	}
	if err := noSymlinks(t.Root, src); err != nil {
		return "", err
	}
	fi, err := os.Lstat(src)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", fmt.Errorf("trash: %s is not a regular file", item.Path)
	}
	if err := noSymlinks(localRoot, filepath.Dir(dst)); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", err
	}
	if err := noSymlinks(localRoot, filepath.Dir(dst)); err != nil { // re-check after creating
		return "", err
	}
	dst, err = freeName(dst)
	if err != nil {
		return "", err
	}
	if err := rename(src, dst); err != nil {
		if !fsutil.CrossDevice(err) {
			return "", err
		}
		if err := copyFile(src, dst, fi); err != nil {
			return "", err
		}
		if err := os.Remove(src); err != nil {
			return "", err
		}
	}
	// Remove the parents that are now empty, up to and including the run dir.
	for d := filepath.Dir(src); inside(filepath.Dir(runDir), d); d = filepath.Dir(d) {
		if os.Remove(d) != nil { // not empty (or gone): stop
			break
		}
	}
	return dst, nil
}

// NewRun creates a new, empty run directory (same layout and id format as the
// sync runs use) and returns its run id. The Root is created if missing.
func (t Trash) NewRun() (runID string, err error) {
	if exists, err := t.checkRoot(); err != nil {
		return "", err
	} else if !exists {
		if err := os.MkdirAll(t.Root, 0o700); err != nil {
			return "", err
		}
	}
	stamp := time.Now().UTC().Format(runStamp)
	for n := 1; n <= 10000; n++ {
		id := fmt.Sprintf("%s-%d", stamp, n)
		err := os.Mkdir(filepath.Join(t.Root, id), 0o700)
		if err == nil {
			return id, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("trash: cannot create a unique run directory")
}

// Move puts the regular file src into run runID of this trash as rel (a slash
// path), never overwriting. Across file systems it copies, syncs and only then
// removes src. The file is never deleted without a copy in the trash.
func (t Trash) Move(runID, rel, src string) error {
	if _, err := t.checkRoot(); err != nil {
		return err
	}
	rel, err := cleanRel(rel)
	if err != nil {
		return err
	}
	runDir, err := t.runDir(runID)
	if err != nil {
		return err
	}
	dst := filepath.Join(runDir, filepath.FromSlash(rel))
	if !inside(runDir, dst) {
		return fmt.Errorf("trash: refusing path %q", rel)
	}
	fi, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("trash: %s is not a regular file", src)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("trash: %s already exists in the trash", rel)
	}
	if err := rename(src, dst); err != nil {
		if !fsutil.CrossDevice(err) {
			return err
		}
		if err := copyFile(src, dst, fi); err != nil {
			return err
		}
		return os.Remove(src)
	}
	return nil
}

// freeName returns p, or p with ".restored", ".restored-2", ... added before
// the extension, whichever does not exist yet.
func freeName(p string) (string, error) {
	dir, base := filepath.Split(p)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" { // a dot file such as ".bashrc"
		stem, ext = base, ""
	}
	cand := p
	for n := 1; ; n++ {
		if _, err := os.Lstat(cand); errors.Is(err, fs.ErrNotExist) {
			return cand, nil
		} else if err != nil {
			return "", err
		}
		if n > 10000 {
			return "", errors.New("trash: cannot find a free name")
		}
		suffix := ".restored"
		if n > 1 {
			suffix = fmt.Sprintf(".restored-%d", n)
		}
		cand = filepath.Join(dir, stem+suffix+ext)
	}
}

// copyFile copies src to a new file dst (never overwriting), keeping mode and
// mtime. It succeeds only if dst then holds the bytes src holds, because the
// caller removes src next. A failed copy leaves no partial dst.
func copyFile(src, dst string, fi fs.FileInfo) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fi.Mode().Perm())
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			out.Close()
			os.Remove(dst)
		}
	}()
	if _, err = copyContent(out, in); err != nil {
		return err
	}
	if err = out.Sync(); err != nil { // the original is removed next: make the copy durable first
		return err
	}
	if err = out.Close(); err != nil {
		return err
	}
	same, err := sameContent(src, dst)
	if err != nil {
		return err
	}
	if !same {
		return fmt.Errorf("trash: the copy of %s differs from it (was it changed meanwhile?)", src)
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

// Purge removes every run directory whose age (now minus its run time)
// satisfies expired. It returns the number of files that were in them.
func (t Trash) Purge(expired func(age time.Duration) bool, now time.Time) (removed int, err error) {
	names, err := t.runDirs()
	if err != nil {
		return 0, err
	}
	for _, name := range names {
		rt, _ := parseRunID(name)
		if !expired(now.Sub(rt)) {
			continue
		}
		n, err := t.removeRun(name)
		removed += n
		if err != nil {
			return removed, err
		}
	}
	return removed, nil
}

// Empty removes every run directory of this pair.
func (t Trash) Empty() (removed int, err error) {
	return t.Purge(func(time.Duration) bool { return true }, time.Now())
}

// removeRun deletes one validated run directory and returns its file count.
func (t Trash) removeRun(name string) (int, error) {
	dir, err := t.runDir(name)
	if err != nil {
		return 0, err
	}
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() { // never a symlink
		return 0, err
	}
	n := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			n++
		}
		return nil
	})
	return n, os.RemoveAll(dir)
}

// sameContent reports whether the files a and b hold the same bytes.
func sameContent(a, b string) (bool, error) {
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	ba, bb := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		na, errA := io.ReadFull(fa, ba)
		nb, errB := io.ReadFull(fb, bb)
		for _, err := range []error{errA, errB} {
			if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
				return false, err
			}
		}
		if !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if errA != nil { // both ended: they gave the same number of bytes
			return true, nil
		}
	}
}
