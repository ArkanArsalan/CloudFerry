package linux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const sampleMountInfo = `22 28 0:21 / /sys rw,nosuid,nodev,noexec,relatime shared:7 - sysfs sysfs rw
28 1 0:26 / / rw,relatime shared:1 - ext4 /dev/sda1 rw
40 28 0:35 /@home /home rw,relatime shared:30 - btrfs /dev/nvme0n1p2 rw,subvol=/@home
51 40 0:44 / /home/u/iCloud rw,nosuid,nodev,relatime shared:55 - fuse.rclone iCloud: rw,user_id=1000
52 40 0:45 / /home/u/My\040Drive rw,relatime - fuse.rclone gd: rw
53 28 0:46 / /mnt/nas rw,relatime - nfs4 srv:/x rw
54 53 0:47 / /mnt/nas/local rw,relatime - ext4 /dev/sdb1 rw
55 28 0:48 / /mnt/ntfs rw,relatime - fuseblk /dev/sdc1 rw
`

func TestParseMountInfo(t *testing.T) {
	ms, err := parseMountInfo(strings.NewReader(sampleMountInfo))
	if err != nil {
		t.Fatal(err)
	}
	want := []mount{
		{"/sys", "sysfs"}, {"/", "ext4"}, {"/home", "btrfs"}, {"/home/u/iCloud", "fuse.rclone"},
		{"/home/u/My Drive", "fuse.rclone"}, {"/mnt/nas", "nfs4"}, {"/mnt/nas/local", "ext4"}, {"/mnt/ntfs", "fuseblk"},
	}
	if len(ms) != len(want) {
		t.Fatalf("got %d mounts, want %d: %+v", len(ms), len(want), ms)
	}
	for i := range want {
		if ms[i] != want[i] {
			t.Errorf("mount %d = %+v, want %+v", i, ms[i], want[i])
		}
	}
}

func TestParseMountInfoEscapes(t *testing.T) {
	line := `1 0 0:1 / /a\040b\011c\012d\134e rw - ext4 x rw` + "\n"
	ms, err := parseMountInfo(strings.NewReader(line))
	if err != nil || len(ms) != 1 {
		t.Fatalf("%v %v", ms, err)
	}
	if ms[0].Point != "/a b\tc\nd\\e" {
		t.Errorf("point = %q", ms[0].Point)
	}
}

func TestParseMountInfoOptionalFields(t *testing.T) {
	// several optional fields before the separator; a "-" inside them must not confuse us
	line := "1 0 0:1 / /x rw shared:1 master:2 - fuse.sshfs u@h: rw\n"
	ms, err := parseMountInfo(strings.NewReader(line))
	if err != nil || len(ms) != 1 || ms[0].FS != "fuse.sshfs" {
		t.Fatalf("%v %v", ms, err)
	}
}

func TestParseMountInfoMalformed(t *testing.T) {
	for _, in := range []string{"garbage\n", "1 0 0:1 / /x rw ext4\n", "1 0 0:1 / /x rw - \n"} {
		if _, err := parseMountInfo(strings.NewReader(in)); err == nil {
			t.Errorf("%q: want error", in)
		}
	}
}

func TestCheckAgainstMounts(t *testing.T) {
	ms, err := parseMountInfo(strings.NewReader(sampleMountInfo))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, path string
		wantErr    string // "" = allowed; else substring (mount point)
	}{
		{"fuse mount itself", "/home/u/iCloud", "/home/u/iCloud"},
		{"folder inside fuse mount", "/home/u/iCloud/CloudFerry", "fuse.rclone"},
		{"missing path under fuse mount", "/home/u/iCloud/not/yet/there", "/home/u/iCloud"},
		{"sibling with same prefix", "/home/u/iCloud2", ""},
		{"plain documents", "/home/u/Documents", ""},
		{"folder on btrfs home", "/home/u/Sync", ""},
		{"btrfs mount itself", "/home", "btrfs"},
		{"root", "/", "ext4"},
		{"escaped-space mount itself", "/home/u/My Drive", "/home/u/My Drive"},
		{"inside escaped-space mount", "/home/u/My Drive/x", "fuse.rclone"},
		{"prefix of escaped-space mount", "/home/u/My", ""},
		{"inside nfs", "/mnt/nas/data", "nfs4"},
		{"nested local mount inside nfs is allowed", "/mnt/nas/local/sync", ""},
		{"nested mount itself rejected", "/mnt/nas/local", "ext4"},
		{"inside fuseblk (ntfs-3g) is allowed", "/mnt/ntfs/x", ""},
		{"on sysfs mount root of other tree", "/etc/x", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAgainstMounts(tt.path, ms)
			switch {
			case tt.wantErr == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tt.wantErr != "" && err == nil:
				t.Errorf("want error mentioning %q, got nil", tt.wantErr)
			case err != nil && !strings.Contains(err.Error(), tt.wantErr):
				t.Errorf("error %q lacks %q", err, tt.wantErr)
			}
		})
	}
}

func TestCheckAgainstMountsLongestWins(t *testing.T) {
	ms := []mount{{"/", "ext4"}, {"/a", "fuse.x"}, {"/a/b", "ext4"}, {"/a/b/c", "nfs"}}
	if err := checkAgainstMounts("/a/b/d", ms); err != nil {
		t.Errorf("/a/b/d should follow /a/b (ext4): %v", err)
	}
	if err := checkAgainstMounts("/a/b/c/d", ms); err == nil || !strings.Contains(err.Error(), "/a/b/c") {
		t.Errorf("/a/b/c/d: %v", err)
	}
	if err := checkAgainstMounts("/a/z", ms); err == nil || !strings.Contains(err.Error(), "/a") {
		t.Errorf("/a/z: %v", err)
	}
	// table order must not matter
	rev := []mount{ms[3], ms[2], ms[1], ms[0]}
	if err := checkAgainstMounts("/a/b/d", rev); err != nil {
		t.Errorf("reversed table: %v", err)
	}
}

func TestBadFS(t *testing.T) {
	for _, f := range []string{"fuse", "fuse.rclone", "nfs", "nfs4", "cifs", "smb3", "smbfs", "9p", "davfs",
		"ceph", "afs", "glusterfs", "lustre", "virtiofs", "vboxsf", "ncpfs", "coda"} {
		if !badFS(f) {
			t.Errorf("%s should be rejected", f)
		}
	}
	for _, f := range []string{"ext4", "btrfs", "xfs", "tmpfs", "fuseblk", "overlay", "vfat", "nfsd"} {
		if badFS(f) {
			t.Errorf("%s should be allowed", f)
		}
	}
}

func TestCheckSyncDirLive(t *testing.T) {
	if _, err := os.Stat("/proc/self/mountinfo"); err != nil {
		t.Skip("no mountinfo")
	}
	if err := CheckSyncDir("/proc"); err == nil {
		t.Error("/proc must be rejected")
	}
	if err := CheckSyncDir("/"); err == nil {
		t.Error("/ must be rejected")
	}
	tmp := t.TempDir()
	t.Logf("CheckSyncDir(%s) = %v", tmp, CheckSyncDir(tmp))
	sub := filepath.Join(tmp, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CheckSyncDir(sub); err != nil {
		if strings.Contains(err.Error(), "fuse") || strings.Contains(err.Error(), "nfs") {
			t.Skipf("temp dir on a network/FUSE filesystem: %v", err)
		}
		t.Errorf("subdirectory of temp dir: %v", err)
	}
	// a path that does not exist gives the same answer as its existing ancestor
	if err := CheckSyncDir(filepath.Join(sub, "no", "such")); (err != nil) != (CheckSyncDir(sub) != nil) {
		t.Errorf("missing path judged differently from its ancestor: %v", err)
	}
}

func TestCheckSyncDirSymlinkAndRelative(t *testing.T) {
	if _, err := os.Stat("/proc/self/mountinfo"); err != nil {
		t.Skip("no mountinfo")
	}
	tmp := t.TempDir()
	link := filepath.Join(tmp, "toproc")
	if err := os.Symlink("/proc", link); err != nil {
		t.Fatal(err)
	}
	if err := CheckSyncDir(link); err == nil {
		t.Error("symlink to /proc must be rejected")
	}
	dangling := filepath.Join(tmp, "dangling")
	if err := os.Symlink(filepath.Join(tmp, "gone"), dangling); err != nil {
		t.Fatal(err)
	}
	if err := CheckSyncDir(dangling); err == nil {
		t.Error("dangling symlink: want an error (fail closed)")
	}
	loop := filepath.Join(tmp, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	if err := CheckSyncDir(loop); err == nil {
		t.Error("symlink loop: want an error")
	}
}

func TestInnerMounts(t *testing.T) {
	ms := []mount{{"/", "ext4"}, {"/a/b", "ext4"}, {"/a/b/c", "fuse.rclone"}, {"/a/bc", "ext4"}, {"/a/b/c", "x"}, {"/a/b/d e", "tmpfs"}}
	got := innerMounts("/a/b", ms)
	if len(got) != 2 || got[0] != "/a/b/c" || got[1] != "/a/b/d e" {
		t.Errorf("got %v", got)
	}
	if got := innerMounts("/a/b/c", ms); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}

// A mount root is refused from the mount table alone, and MountPoints reads
// only the table; the path need not exist (so it is never touched).
func TestCheckSyncDirRefusesMountRootFromTable(t *testing.T) {
	tab := filepath.Join(t.TempDir(), "mountinfo")
	os.WriteFile(tab, []byte(sampleMountInfo), 0o644)
	old := mountInfoPath
	mountInfoPath = tab
	t.Cleanup(func() { mountInfoPath = old })
	for _, p := range []string{"/home/u/iCloud", "/home/u/iCloud/sub", "/home/u/My Drive"} {
		if err := CheckSyncDir(p); err == nil {
			t.Errorf("CheckSyncDir(%q) = nil, want a refusal", p)
		}
	}
	mp, err := MountPoints()
	if err != nil || !mp["/home/u/iCloud"] || !mp["/home/u/My Drive"] || mp["/home/u"] {
		t.Fatalf("MountPoints = %v, %v", mp, err)
	}
	mountInfoPath = filepath.Join(t.TempDir(), "missing")
	if err := CheckSyncDir(t.TempDir()); err == nil {
		t.Fatal("an unreadable mount table must fail closed")
	}
}
