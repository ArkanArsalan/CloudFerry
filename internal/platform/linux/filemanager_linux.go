package linux

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

const (
	extName = "cloudferry_nautilus.py"
	// fmMarker is in the first lines of every file CloudFerry writes for the
	// file manager. A file without it is never replaced or removed.
	fmMarker = "Managed by CloudFerry"
)

// Nautilus installs the nautilus-python extension and emblem icons in the user's data dir.
type Nautilus struct {
	DataHome        string                 // $XDG_DATA_HOME (default ~/.local/share)
	HostLibs        []string               // any of these existing means nautilus-python is installed
	UpdateIconCache func(dir string) error // nil: gtk4-update-icon-cache when available and useful
}

var _ platform.FileManager = (*Nautilus)(nil)

// NewNautilus returns a Nautilus installer for the current user.
func NewNautilus(getenv func(string) string) (*Nautilus, error) {
	dh := getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(dh) {
		home := getenv("HOME")
		if home == "" || !filepath.IsAbs(home) {
			return nil, errors.New("HOME is not set to an absolute path")
		}
		dh = filepath.Join(filepath.Clean(home), ".local", "share")
	}
	return &Nautilus{DataHome: dh, HostLibs: []string{
		"/usr/lib64/nautilus/extensions-4/libnautilus-python.so",
		"/usr/lib/nautilus/extensions-4/libnautilus-python.so",
		"/usr/lib/x86_64-linux-gnu/nautilus/extensions-4/libnautilus-python.so",
		"/usr/lib/aarch64-linux-gnu/nautilus/extensions-4/libnautilus-python.so",
	}}, nil
}

func (n *Nautilus) scriptPath() string {
	return filepath.Join(n.DataHome, "nautilus-python", "extensions", extName)
}
func (n *Nautilus) iconDir() string {
	return filepath.Join(n.DataHome, "icons", "hicolor", "scalable", "emblems")
}
func (n *Nautilus) hicolor() string { return filepath.Join(n.DataHome, "icons", "hicolor") }

type target struct {
	path string
	data []byte
}

func (n *Nautilus) targets(ext platform.FileManagerExt) []target {
	ts := []target{{n.scriptPath(), ext.Script}}
	names := make([]string, 0, len(ext.Icons))
	for name := range ext.Icons {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		ts = append(ts, target{filepath.Join(n.iconDir(), filepath.Base(name)), ext.Icons[name]})
	}
	return ts
}

// inspect: exists, marked, same content.
func inspect(t target) (exists, marked, same bool, err error) {
	b, err := os.ReadFile(t.path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, false, false, nil
	}
	if err != nil {
		return false, false, false, err
	}
	head := b
	if len(head) > 256 {
		head = head[:256]
	}
	return true, bytes.Contains(head, []byte(fmMarker)), bytes.Equal(b, t.data), nil
}

func (n *Nautilus) host() bool {
	for _, p := range n.HostLibs {
		if _, err := os.Stat(p); err == nil {
			return true
		}
	}
	return false
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".cloudferry.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (n *Nautilus) refreshIcons() {
	if n.UpdateIconCache != nil {
		_ = n.UpdateIconCache(n.hicolor())
		return
	}
	if _, err := os.Stat(filepath.Join(n.hicolor(), "index.theme")); err != nil {
		return // no theme index here: the cache would be ignored anyway
	}
	if bin, err := exec.LookPath("gtk4-update-icon-cache"); err == nil {
		_ = exec.Command(bin, "-f", "-t", n.hicolor()).Run()
	}
}

// Install writes the script and icons, each atomically. If any target exists
// without the marker, nothing is written.
func (n *Nautilus) Install(ext platform.FileManagerExt) ([]string, error) {
	if len(ext.Script) == 0 || !bytes.Contains(ext.Script[:min(len(ext.Script), 256)], []byte(fmMarker)) {
		return nil, errors.New("internal error: the extension has no CloudFerry marker")
	}
	ts := n.targets(ext)
	for _, t := range ts {
		exists, marked, _, err := inspect(t)
		if err != nil {
			return nil, fmt.Errorf("cannot read %s: %w", t.path, err)
		}
		if exists && !marked {
			return nil, fmt.Errorf("%s already exists and was not written by CloudFerry; not touching it", t.path)
		}
	}
	for _, t := range ts {
		if err := writeAtomic(t.path, t.data); err != nil {
			return nil, fmt.Errorf("cannot write %s: %w", t.path, err)
		}
	}
	n.refreshIcons()
	var steps []string
	if !n.host() {
		steps = append(steps, "Install the Python host for Nautilus extensions: sudo dnf install nautilus-python")
	}
	steps = append(steps, "Restart Nautilus so it loads the extension: nautilus -q   (then open Nautilus again)")
	return steps, nil
}

// Uninstall removes the files that carry the marker.
func (n *Nautilus) Uninstall(ext platform.FileManagerExt) (removed, skipped []string, err error) {
	for _, t := range n.targets(ext) {
		exists, marked, _, err := inspect(t)
		if err != nil {
			return removed, skipped, fmt.Errorf("cannot read %s: %w", t.path, err)
		}
		switch {
		case !exists:
		case !marked:
			skipped = append(skipped, t.path)
		default:
			if err := os.Remove(t.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return removed, skipped, err
			}
			removed = append(removed, t.path)
		}
	}
	if len(removed) > 0 {
		n.refreshIcons()
	}
	return removed, skipped, nil
}

// Status compares what is on disk with the embedded copy.
func (n *Nautilus) Status(ext platform.FileManagerExt) (platform.FileManagerStatus, error) {
	st := platform.FileManagerStatus{Host: n.host()}
	present, same, total := 0, 0, 0
	for _, t := range n.targets(ext) {
		total++
		exists, marked, eq, err := inspect(t)
		if err != nil {
			return st, fmt.Errorf("cannot read %s: %w", t.path, err)
		}
		switch {
		case !exists:
		case !marked:
			st.Foreign = append(st.Foreign, t.path)
		default:
			present++
			if eq {
				same++
			}
		}
	}
	switch {
	case present == 0:
		st.State = "not installed"
	case same == total:
		st.State = "installed"
	default:
		st.State = "outdated"
	}
	return st, nil
}
