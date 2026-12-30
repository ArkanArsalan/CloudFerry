package watcher

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// volumeSerial is the serial number Windows gives for the drive of path.
func volumeSerial(path string) (uint32, error) {
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(path) + `\`)
	if err != nil {
		return 0, err
	}
	var serial uint32
	err = windows.GetVolumeInformation(root, nil, 0, &serial, nil, nil, nil, 0)
	return serial, err
}

func TestWindowsDeviceOfIsTheVolume(t *testing.T) {
	dir := t.TempDir()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	want, err := volumeSerial(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := deviceOf(dir, fi); !ok || got != uint64(want) {
		t.Errorf("deviceOf = %#x, %v, want %#x", got, ok, want)
	}
	if _, ok := deviceOf(filepath.Join(dir, "gone"), fi); ok {
		t.Error("a folder that is gone has a volume")
	}
	if !SameDevice(dir, fi, dir, fi) {
		t.Error("a folder is not on its own volume")
	}
	// Another drive of this computer, if it has one.
	for _, drive := range []string{`A:\`, `B:\`, `C:\`, `D:\`, `E:\`, `F:\`, `Z:\`} {
		other, err := volumeSerial(drive)
		ofi, serr := os.Stat(drive)
		if err != nil || serr != nil || other == want {
			continue
		}
		if SameDevice(dir, fi, drive, ofi) {
			t.Errorf("%s counts as the same volume", drive)
		}
		return
	}
	t.Log("this computer has one volume: the other case did not run")
}

// The watcher leaves out every folder that is not on the root's volume, so no
// ordinary folder may ever count as another one, also in a big tree.
func TestWindowsDeviceOfManyFolders(t *testing.T) {
	root := t.TempDir()
	rootFi, err := os.Stat(root)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for i := range 2000 {
		dirs = append(dirs, filepath.Join(root, strconv.Itoa(i%50), strconv.Itoa(i)))
		if err := os.MkdirAll(dirs[i], 0o700); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	for _, d := range dirs {
		if !SameDevice(root, rootFi, d, rootFi) {
			t.Fatalf("%s counts as another volume", d)
		}
	}
	t.Logf("%d folders in %v", len(dirs), time.Since(start))
}

// Two folders whose volume cannot be told are never on "the same volume", or
// the watcher would enter a folder that may be on another one.
func TestWindowsUnknownVolumesAreNeverTheSame(t *testing.T) {
	dir := t.TempDir()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Names that Windows cannot open.
	a, b := filepath.Join(dir, "a<b"), filepath.Join(dir, "c<d")
	if got, ok := deviceOf(a, fi); !ok || got != unknownVolume {
		t.Fatalf("deviceOf = %#x, %v, want an unknown volume", got, ok)
	}
	if SameDevice(a, fi, b, fi) {
		t.Error("two unknown volumes count as the same")
	}
	w, err := New(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	w.rootDev = unknownVolume
	if w.sameDevice(b, fi) {
		t.Error("a folder of an unknown volume would be entered")
	}
}
