package provider

import (
	"path"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRegistry(t *testing.T) {
	if got := Names(); !reflect.DeepEqual(got, []string{"gdrive", "icloud", "onedrive", "rclone"}) {
		t.Fatalf("Names = %v", got)
	}
	ic, ok := Get("icloud")
	if !ok || ic.Name() != "icloud" || ic.Dest("icloud", "CF") != "icloud:CF" || ic.WebURL("CF") == "" || ic.AuthHelp() == "" {
		t.Fatalf("icloud provider wrong: %v %v", ic, ok)
	}
	g, ok := Get("rclone")
	if !ok || g.WebURL("x") != "" || g.Dest("r", "") != "r:" {
		t.Fatalf("rclone provider wrong")
	}
	if _, ok := Get("nope"); ok {
		t.Fatal("unknown provider found")
	}
}

func TestSignInProperties(t *testing.T) {
	ic, _ := Get("icloud")
	od, _ := Get("onedrive")
	if ic.AuthFlow() != AuthAppleID || ic.BackendType() != "iclouddrive" || ic.AccountKey() != "apple_id" ||
		ic.SessionMaxAge() != 30*24*time.Hour || ic.Label() != "iCloud Drive" || len(ic.ExtraIgnores()) != 0 {
		t.Fatal("icloud properties wrong")
	}
	if od.AuthFlow() != AuthBrowser || od.BackendType() != "onedrive" || od.AccountKey() != "drive_id" ||
		od.SessionMaxAge() != 0 || od.Label() != "OneDrive" || od.WebURL("x") != "https://onedrive.live.com/" {
		t.Fatal("onedrive properties wrong")
	}
	// OneDrive refuses these in any capitals.
	for _, n := range []string{".lock", "CON", "con", "Com0", "lpt9", "Desktop.INI", "~$x.docx", "a_VTI_b"} {
		if !slices.ContainsFunc(od.ExtraIgnores(), func(p string) bool { ok, _ := path.Match(p, n); return ok }) {
			t.Errorf("onedrive does not ignore %s", n)
		}
	}
}

func TestGdriveProvider(t *testing.T) {
	g, ok := Get("gdrive")
	if !ok {
		t.Fatal("gdrive is not registered")
	}
	if g.Name() != "gdrive" || g.Label() != "Google Drive" || g.AuthFlow() != AuthBrowser || g.BackendType() != "drive" ||
		g.WebURL("x") != "https://drive.google.com/" || g.SessionMaxAge() != 0 || g.AccountKey() != "root_folder_id" ||
		len(g.ExtraIgnores()) != 0 || g.Bin() != "Google Drive bin" || g.Dest("r", "CF") != "r:CF" {
		t.Fatal("gdrive properties wrong")
	}
	if !slices.Equal(g.DeleteArgs(), []string{"--drive-use-trash=true"}) {
		t.Errorf("DeleteArgs = %v", g.DeleteArgs())
	}
	if h := g.AuthHelp(); !strings.Contains(h, "Google Drive") || !strings.Contains(h, "rclone config reconnect") {
		t.Errorf("AuthHelp = %q", h)
	}
}
