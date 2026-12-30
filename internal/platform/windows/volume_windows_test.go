package windows

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

var fixedNTFS = volumeFacts{driveType: windows.DRIVE_FIXED, device: `\Device\HarddiskVolume3`, fileSystem: "NTFS", busType: 17}

func facts(change func(*volumeFacts)) volumeFacts {
	f := fixedNTFS
	change(&f)
	return f
}

func TestJudgeVolume(t *testing.T) {
	for _, tt := range []struct {
		name string
		f    volumeFacts
		want string // part of the refusal; "" passes
	}{
		{"fixed NTFS", fixedNTFS, ""},
		{"fixed ReFS", facts(func(f *volumeFacts) { f.fileSystem = "ReFS" }), ""},
		{"NVMe, SATA, SAS, RAID and Storage Spaces", facts(func(f *volumeFacts) { f.busType = busSpaces }), ""},
		{"network drive", facts(func(f *volumeFacts) { f.driveType = windows.DRIVE_REMOTE }), "network"},
		{"memory stick", facts(func(f *volumeFacts) { f.driveType = windows.DRIVE_REMOVABLE }), "removable"},
		{"CD", facts(func(f *volumeFacts) { f.driveType = windows.DRIVE_CDROM }), "CD"},
		{"RAM disk", facts(func(f *volumeFacts) { f.driveType = windows.DRIVE_RAMDISK }), "memory"},
		{"no such drive", facts(func(f *volumeFacts) { f.driveType = windows.DRIVE_NO_ROOT_DIR }), "cannot tell"},
		{"unknown drive", facts(func(f *volumeFacts) { f.driveType = windows.DRIVE_UNKNOWN }), "cannot tell"},
		{"USB disk that says it is fixed", facts(func(f *volumeFacts) { f.busType = busUSB }), "USB"},
		{"FireWire disk", facts(func(f *volumeFacts) { f.busType = bus1394 }), "external"},
		{"SD card", facts(func(f *volumeFacts) { f.busType = busSD }), "memory card"},
		{"MMC card", facts(func(f *volumeFacts) { f.busType = busMMC }), "memory card"},
		{"virtual disk", facts(func(f *volumeFacts) { f.busType = busVirtual }), "virtual"},
		{"mounted VHD file", facts(func(f *volumeFacts) { f.busType = busFileBackedVirtual }), "virtual"},
		{"unknown bus", facts(func(f *volumeFacts) { f.busType = 0 }), "cannot tell"},
		{"iSCSI disk", facts(func(f *volumeFacts) { f.busType = 9 }), "network"},
		{"substituted drive", facts(func(f *volumeFacts) { f.device = `\??\C:\Users\Ann` }), "substituted"},
		{"FAT32", facts(func(f *volumeFacts) { f.fileSystem = "FAT32" }), "FAT32"},
		{"exFAT", facts(func(f *volumeFacts) { f.fileSystem = "exFAT" }), "exFAT"},
		{"virtual file system", facts(func(f *volumeFacts) { f.fileSystem = "FUSE-rclone" }), "FUSE-rclone"},
		{"no file system name", facts(func(f *volumeFacts) { f.fileSystem = "" }), "NTFS or ReFS"},
	} {
		err := judgeVolume("X:", tt.f)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.name, err, tt.want)
		}
	}
}

func TestCheckSyncDirForms(t *testing.T) {
	never := func(string) (volumeFacts, error) {
		t.Error("the drive was asked about a path that is refused by its form")
		return fixedNTFS, nil
	}
	for _, p := range []string{"", "docs", `\docs`, "C:docs", `C:\`, `\\server\share`, `\\server\share\docs`, `\\?\C:\docs`, `\\.\C:\docs`} {
		if err := checkSyncDir(p, never, unmanaged); err == nil {
			t.Errorf("%q passed", p)
		}
	}
}

func TestCheckSyncDirRefusesWhatItCannotCheck(t *testing.T) {
	boom := errors.New("boom")
	err := checkSyncDir(t.TempDir(), func(string) (volumeFacts, error) { return volumeFacts{}, boom }, unmanaged)
	if !errors.Is(err, boom) {
		t.Errorf("got %v", err)
	}
	// The same for the folders that another cloud program manages.
	d := t.TempDir()
	err = checkSyncDir(d, readVolume, func(p string) error {
		if p != filepath.Clean(d) {
			t.Errorf("asked about %s, want %s", p, d)
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Errorf("got %v", err)
	}
}

func unmanaged(string) error { return nil }

func TestCheckSyncDirOnThisDrive(t *testing.T) {
	d := t.TempDir()
	for _, p := range []string{d, filepath.Join(d, "not", "there", "yet"), strings.ToUpper(d)} {
		if err := CheckSyncDir(p); err != nil {
			t.Errorf("%s: %v", p, err)
		}
	}
	root := filepath.VolumeName(d) + `\`
	if err := CheckSyncDir(root); err == nil || !strings.Contains(err.Error(), "drive") {
		t.Errorf("%s: %v", root, err)
	}
}

// junction makes link point at target and removes the link again before the
// temporary folder is cleared.
func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	t.Cleanup(func() { os.Remove(link) })
}

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCheckSyncDirRefusesAPathThroughAJunction(t *testing.T) {
	d := t.TempDir()
	target := mkdir(t, filepath.Join(d, "target"))
	mkdir(t, filepath.Join(target, "sub"))
	link := filepath.Join(d, "link")
	junction(t, link, target)
	for _, p := range []string{link, filepath.Join(link, "sub"), filepath.Join(link, "missing")} {
		if err := CheckSyncDir(p); err == nil || !strings.Contains(err.Error(), "junction") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := CheckSyncDir(filepath.Join(target, "sub")); err != nil {
		t.Errorf("the target itself: %v", err)
	}
}

func TestInnerMountsFindsAJunction(t *testing.T) {
	d := t.TempDir()
	root := mkdir(t, filepath.Join(d, "root"))
	deep := mkdir(t, filepath.Join(root, "a", "b"))
	if err := os.WriteFile(filepath.Join(deep, "f.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := InnerMounts(root); err != nil || len(got) != 0 {
		t.Fatalf("a plain tree: %v, %v", got, err)
	}
	outside := mkdir(t, filepath.Join(d, "outside"))
	out := filepath.Join(deep, "out")
	junction(t, out, outside)
	loop := filepath.Join(root, "loop")
	junction(t, loop, root) // must not be walked into
	got, err := InnerMounts(root)
	if want := []string{out, loop}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v\nwant %v", got, err, want)
	}
}

func TestInnerMountsOfAMissingFolderIsEmpty(t *testing.T) {
	if got, err := InnerMounts(filepath.Join(t.TempDir(), "missing")); err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

func TestMountPoints(t *testing.T) {
	m, err := MountPoints()
	if err != nil {
		t.Fatal(err)
	}
	sys := os.Getenv("SystemDrive") + `\`
	if !m[sys] {
		t.Errorf("%s is missing: %v", sys, m)
	}
	for p := range m {
		if p != filepath.Clean(p) {
			t.Errorf("%q is not clean", p)
		}
	}
	if m[t.TempDir()] {
		t.Error("a plain folder is listed")
	}
}

func TestFSType(t *testing.T) {
	got, err := FSType(filepath.Join(t.TempDir(), "missing"))
	if err != nil || got != "NTFS" {
		t.Errorf("got %q, %v", got, err)
	}
}

// freeDrive returns a drive letter that nothing uses.
func freeDrive(t *testing.T) string {
	t.Helper()
	used, err := windows.GetLogicalDrives()
	if err != nil {
		t.Fatal(err)
	}
	for c := 'Z'; c > 'D'; c-- {
		if used&(1<<(c-'A')) == 0 {
			return string(c) + ":"
		}
	}
	t.Fatal("no free drive letter")
	return ""
}

// A substituted drive is a second name of a folder: the overlap rules would not
// see that two pairs share it.
func TestCheckSyncDirRefusesASubstitutedDrive(t *testing.T) {
	d := t.TempDir()
	mkdir(t, filepath.Join(d, "docs"))
	drive := freeDrive(t)
	if out, err := exec.Command("subst", drive, d).CombinedOutput(); err != nil {
		t.Fatalf("subst: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = exec.Command("subst", drive, "/D").Run() })
	if err := CheckSyncDir(drive + `\docs`); err == nil || !strings.Contains(err.Error(), "substituted") {
		t.Errorf("got %v", err)
	}
}
