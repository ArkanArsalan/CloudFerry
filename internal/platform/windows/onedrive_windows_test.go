package windows

import (
	"crypto/rand"
	"encoding/hex"
	"reflect"
	"testing"

	"golang.org/x/sys/windows/registry"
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
