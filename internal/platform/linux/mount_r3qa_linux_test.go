package linux

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestR3QAParse(t *testing.T) {
	cases := []struct {
		name, in string
		want     []mount
		err      bool
	}{
		{"several optional", "36 35 98:0 /mnt1 /mnt2 rw,noatime master:1 shared:2 propagate_from:3 - ext3 /dev/root rw,errors=continue\n", []mount{{"/mnt2", "ext3"}}, false},
		{"zero optional", "36 35 98:0 / /mnt2 rw - ext4 /dev/x rw\n", []mount{{"/mnt2", "ext4"}}, false},
		{"escaped space", `1 2 0:1 / /mnt/a\040b rw - ext4 x rw` + "\n", []mount{{"/mnt/a b", "ext4"}}, false},
		{"escaped tab", `1 2 0:1 / /mnt/a\011b rw - ext4 x rw` + "\n", []mount{{"/mnt/a\tb", "ext4"}}, false},
		{"escaped nl", `1 2 0:1 / /mnt/a\012b rw - ext4 x rw` + "\n", []mount{{"/mnt/a\nb", "ext4"}}, false},
		{"escaped bs", `1 2 0:1 / /mnt/a\134b rw - ext4 x rw` + "\n", []mount{{`/mnt/a\b`, "ext4"}}, false},
		{"escape last space", `1 2 0:1 / /mnt/a\040 rw - ext4 x rw` + "\n", []mount{{"/mnt/a ", "ext4"}}, false},
		{"escape last bs", `1 2 0:1 / /mnt/a\134 rw - ext4 x rw` + "\n", []mount{{`/mnt/a\`, "ext4"}}, false},
		{"escape only", `1 2 0:1 / \040 rw - ext4 x rw` + "\n", []mount{{" ", "ext4"}}, false},
		{"non-listed escape", `1 2 0:1 / /mnt/a\101b rw - ext4 x rw` + "\n", []mount{{`/mnt/a\101b`, "ext4"}}, false},
		{"truncated escape", `1 2 0:1 / /mnt/a\04 rw - ext4 x rw` + "\n", []mount{{`/mnt/a\04`, "ext4"}}, false},
		{"empty", "", nil, false},
		{"no sep", "1 2 0:1 / /mnt rw ext4 x rw\n", nil, true},
		{"crlf", "1 2 0:1 / /mnt rw - ext4 x rw\r\n", []mount{{"/mnt", "ext4"}}, false},
		{"no trailing nl", "1 2 0:1 / /mnt rw - tmpfs x rw", []mount{{"/mnt", "tmpfs"}}, false},
		{"blank lines", "\n\n1 2 0:1 / /mnt rw - tmpfs x rw\n\n", []mount{{"/mnt", "tmpfs"}}, false},
		{"fs missing", "1 2 0:1 / /mnt rw -\n", nil, true},
		{"long line", "1 2 0:1 / /mnt rw " + strings.Repeat("a:1 ", 300000) + "- tmpfs x rw\n", nil, true},
		{"mid-size line", "1 2 0:1 / /mnt rw " + strings.Repeat("a:1 ", 10000) + "- tmpfs x rw\n", []mount{{"/mnt", "tmpfs"}}, false},
	}
	for _, c := range cases {
		got, err := parseMountInfo(strings.NewReader(c.in))
		if (err != nil) != c.err {
			t.Errorf("%s: err=%v want err=%v", c.name, err, c.err)
			continue
		}
		if c.err {
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v", c.name, got)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%s: got %q want %q", c.name, got[i], c.want[i])
			}
		}
	}
}

func TestR3QACheck(t *testing.T) {
	m := func(pairs ...string) []mount {
		var o []mount
		for i := 0; i < len(pairs); i += 2 {
			o = append(o, mount{pairs[i], pairs[i+1]})
		}
		return o
	}
	cases := []struct {
		name   string
		path   string
		mounts []mount
		reject bool
	}{
		{"equal mount ext4", "/mnt/x", m("/", "ext4", "/mnt/x", "ext4"), true},
		{"equal mount tmpfs", "/mnt/x", m("/mnt/x", "tmpfs"), true},
		{"inside fuse.rclone", "/home/u/iCloud/Docs", m("/", "ext4", "/home/u/iCloud", "fuse.rclone"), true},
		{"sibling prefix", "/home/u/iCloud2/x", m("/", "ext4", "/home/u/iCloud", "fuse.rclone"), false},
		{"sibling prefix eq", "/home/u/iCloud2", m("/", "ext4", "/home/u/iCloud", "fuse.rclone"), false},
		{"ext4 inside fuse", "/f/e/dir", m("/", "ext4", "/f", "fuse.x", "/f/e", "ext4"), false},
		{"fuse inside ext4", "/a/f/dir", m("/", "ext4", "/a/f", "fuse.x"), true},
		{"root only ext4", "/home/u/x", m("/", "ext4"), false},
		{"root only fuse", "/home/u/x", m("/", "fuse.x"), true},
		{"stack fuse then ext4", "/m/d", m("/m", "fuse.x", "/m", "ext4"), false},
		{"stack ext4 then fuse", "/m/d", m("/m", "ext4", "/m", "fuse.x"), true},
		{"trailing slash path", "/m/d/", m("/m", "fuse.x"), true},
		{"trailing slash mount", "/m/d", m("/m/", "fuse.x"), true},
		{"path root", "/", m("/", "ext4"), true},
		{"empty mounts", "/x", nil, false},
		{"fuseblk", "/m/d", m("/m", "fuseblk"), false},
		{"fuse.sshfs", "/m/d", m("/m", "fuse.sshfs"), true},
		{"fuse.gvfsd-fuse", "/m/d", m("/m", "fuse.gvfsd-fuse"), true},
		{"fuse", "/m/d", m("/m", "fuse"), true},
		{"nfs", "/m/d", m("/m", "nfs"), true},
		{"nfs4", "/m/d", m("/m", "nfs4"), true},
		{"cifs", "/m/d", m("/m", "cifs"), true},
		{"smb3", "/m/d", m("/m", "smb3"), true},
		{"9p", "/m/d", m("/m", "9p"), true},
		{"davfs", "/m/d", m("/m", "davfs"), true},
		{"overlay", "/m/d", m("/m", "overlay"), false},
		{"tmpfs", "/m/d", m("/m", "tmpfs"), false},
		{"btrfs", "/m/d", m("/m", "btrfs"), false},
		{"autofs", "/m/d", m("/m", "autofs"), false},
		{"mount point with space", "/m/a b/d", m("/m/a b", "fuse.x"), true},
		{"dotdot path", "/m/../m2", m("/m", "fuse.x"), false},
	}
	for _, c := range cases {
		err := checkAgainstMounts(c.path, c.mounts)
		if (err != nil) != c.reject {
			t.Errorf("%s: err=%v reject=%v", c.name, err, c.reject)
		}
	}
}

func TestR3QALive(t *testing.T) {
	if _, err := os.Stat("/proc/self/mountinfo"); err != nil {
		t.Skip()
	}
	td := t.TempDir()
	os.Symlink("/proc", filepath.Join(td, "toproc"))
	os.Symlink(filepath.Join(td, "nonexist"), filepath.Join(td, "dangling"))
	os.Symlink(filepath.Join(td, "l2"), filepath.Join(td, "l1"))
	os.Symlink(filepath.Join(td, "l1"), filepath.Join(td, "l2"))
	os.WriteFile(filepath.Join(td, "file"), []byte("x"), 0o600)
	os.Mkdir(filepath.Join(td, "d"), 0o700)
	for _, p := range []string{"/", "/proc", "/proc/self", "/sys", "/dev/shm", "/dev", "/tmp", "/home",
		td, filepath.Join(td, "d"), filepath.Join(td, "new", "a", "b"), filepath.Join(td, "toproc"),
		filepath.Join(td, "toproc", "self"), filepath.Join(td, "dangling"), filepath.Join(td, "dangling", "x"),
		filepath.Join(td, "l1"), filepath.Join(td, "l1", "x"), filepath.Join(td, "file"), filepath.Join(td, "file", "sub"),
		"relative/dir", "", "."} {
		err := CheckSyncDir(p)
		t.Logf("%-50q -> %v", p, err)
	}
}
