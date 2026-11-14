package linux

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestStatfsMagicMapping(t *testing.T) {
	for magic, name := range map[uint32]string{
		0x65735546: "fuse", 0x6969: "nfs", 0xFF534D42: "cifs", 0xFE534D42: "smb2",
		0x517B: "smb", 0x01021997: "9p", 0x00C36400: "ceph", 0x5346414F: "afs",
	} {
		if got := statfsName(magic); got != name {
			t.Errorf("magic 0x%x = %q, want %q", magic, got, name)
		}
	}
	if statfsName(0xEF53) != "" { // ext4
		t.Error("ext4 must not be flagged")
	}
}

func TestStatfsTempDirPasses(t *testing.T) {
	if err := checkStatfs(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := CheckSyncDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

func TestStatfsRejectsFuse(t *testing.T) {
	p := fmt.Sprintf("/run/user/%d/doc", os.Getuid())
	if _, err := os.Stat(p); err != nil {
		t.Skip("document portal not available")
	}
	err := checkStatfs(p)
	if err == nil || !strings.Contains(err.Error(), "fuse") {
		t.Skipf("portal not a FUSE mount here: %v", err)
	}
	if CheckSyncDir(p) == nil {
		t.Fatal("CheckSyncDir must reject the FUSE path")
	}
}
