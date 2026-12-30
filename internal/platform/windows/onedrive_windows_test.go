package windows

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
)

// testKey creates a key under HKCU\Software\CloudFerry-test-<random> and
// removes the whole tree again.
func testKey(t *testing.T, sub ...string) (root string) {
	t.Helper()
	b := make([]byte, 8)
	rand.Read(b)
	root = `Software\CloudFerry-test-` + hex.EncodeToString(b)
	keys := []string{root}
	for _, s := range sub {
		keys = append(keys, root+`\`+s)
	}
	for _, p := range keys {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, p, registry.SET_VALUE)
		if err != nil {
			t.Fatal(err)
		}
		k.Close()
	}
	t.Cleanup(func() {
		for i := len(keys) - 1; i >= 0; i-- {
			if err := registry.DeleteKey(registry.CURRENT_USER, keys[i]); err != nil {
				t.Error(err)
			}
		}
	})
	return root
}

func setValue(t *testing.T, key, value string, expand bool) {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	set := k.SetStringValue
	if expand {
		set = k.SetExpandStringValue
	}
	if err := set("UserFolder", value); err != nil {
		t.Fatal(err)
	}
}

func TestOneDriveRoots(t *testing.T) {
	t.Setenv("CF_TEST_ROOT", `D:\expanded`)
	root := testKey(t, "Personal", "Business1", "Business2")
	setValue(t, root+`\Personal`, `C:\Users\Ann\OneDrive`, false)
	setValue(t, root+`\Business1`, `%CF_TEST_ROOT%\Work`, true)
	// Business2 has no folder: an account that is not set up.
	got, err := oneDriveRoots([]string{
		`OneDrive=C:\Users\Ann\OneDrive`,
		`ONEDRIVECOMMERCIAL=E:\OneDrive - Firm\`,
		`OneDriveConsumer=relative`,
		`OneDriveEmpty=`,
		`NotOneDrive=C:\no`,
		`=C:=C:\hidden`,
	}, root)
	want := []string{`C:\Users\Ann\OneDrive`, `D:\expanded\Work`, `E:\OneDrive - Firm`}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v\nwant %v", got, err, want)
	}
}

func TestOneDriveRootsWithoutAccounts(t *testing.T) {
	root := testKey(t)
	got, err := oneDriveRoots(nil, root+`\Accounts`)
	if err != nil || len(got) != 0 {
		t.Errorf("got %v, %v", got, err)
	}
}

// A value that cannot be read must not look like "no OneDrive folder".
func TestOneDriveRootsFailsOnAnUnreadableValue(t *testing.T) {
	root := testKey(t, "Personal")
	k, err := registry.OpenKey(registry.CURRENT_USER, root+`\Personal`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetDWordValue("UserFolder", 1); err != nil {
		t.Fatal(err)
	}
	if got, err := oneDriveRoots(nil, root); err == nil {
		t.Errorf("got %v and no error", got)
	}
}

// Every folder inside a OneDrive folder is refused, and the folder itself and
// every folder that holds one; only the home folder may hold one. The roots come
// from the variables and from the accounts.
func TestCheckCloudFolders(t *testing.T) {
	home := config.LongPath(t.TempDir())
	one := filepath.Join(home, "OneDrive")
	work := filepath.Join(home, "Firm", "OneDrive - Firm")
	for _, p := range []string{one, work, filepath.Join(home, "docs")} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	root := testKey(t, "Business1")
	setValue(t, root+`\Business1`, work, false)
	environ := []string{"UserProfile=" + home, "OneDrive=" + one}
	for _, tt := range []struct{ path, want string }{
		{one, "in a folder that OneDrive manages"},
		{strings.ToUpper(filepath.Join(one, "sub")), "in a folder that OneDrive manages"},
		{filepath.Join(work, "not", "there"), "in a folder that OneDrive manages"},
		{filepath.Join(home, "Firm"), "holds a folder that OneDrive manages"},
		{filepath.Dir(home), "holds a folder that OneDrive manages"},
		{home, ""},
		{strings.ToLower(home), ""},
		{filepath.Join(home, "docs"), ""},
		{filepath.Join(home, "OneDrive2"), ""},
	} {
		err := checkManaged(tt.path, environ, root)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.path, err, tt.want)
		}
	}
	// A home folder that is itself in OneDrive is refused.
	if err := checkManaged(one, []string{"USERPROFILE=" + one, "OneDrive=" + one}, root); err == nil {
		t.Error("the OneDrive folder passed as a home folder")
	}
}

// Accounts that cannot be read are a refusal, never an empty list.
func TestCheckCloudFoldersRefusesWhatItCannotRead(t *testing.T) {
	root := testKey(t, "Personal")
	k, err := registry.OpenKey(registry.CURRENT_USER, root+`\Personal`, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetDWordValue("UserFolder", 7); err != nil {
		t.Fatal(err)
	}
	if err := checkManaged(t.TempDir(), nil, root); err == nil || !strings.Contains(err.Error(), "cannot tell which folders") {
		t.Errorf("got %v", err)
	}
}

// CheckSyncDir reads the variables of this process.
func TestCheckSyncDirRefusesAOneDriveFolder(t *testing.T) {
	d := config.LongPath(t.TempDir())
	t.Setenv("OneDriveConsumer", filepath.Join(d, "cloud"))
	for _, p := range []string{filepath.Join(d, "cloud"), filepath.Join(d, "cloud", "docs"), d} {
		if err := CheckSyncDir(p); err == nil || !strings.Contains(err.Error(), "OneDrive") {
			t.Errorf("%s: %v", p, err)
		}
	}
	if err := CheckSyncDir(filepath.Join(d, "docs")); err != nil {
		t.Errorf("a folder beside it: %v", err)
	}
}
