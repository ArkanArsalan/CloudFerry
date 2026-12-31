package windows

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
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
	setNamed(t, key, "UserFolder", value, expand)
}

func setNamed(t *testing.T, key, name, value string, expand bool) {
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
	if err := set(name, value); err != nil {
		t.Fatal(err)
	}
}

// setNumber sets a value that names no folder.
func setNumber(t *testing.T, key, name string) {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.SET_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	if err := k.SetDWordValue(name, 1); err != nil {
		t.Fatal(err)
	}
}

const (
	mySID    = "S-1-5-21-1111-2222-3333-1001"
	otherSID = "S-1-5-21-1111-2222-3333-1002"
)

// testKeys reads the lists of cloud folders from the test key root.
func testKeys(root string) cloudKeys {
	return cloudKeys{machine: registry.CURRENT_USER, syncRoots: root + `\Sync`, accounts: root + `\Accounts`,
		engines: root + `\Engines`, sid: func() (string, error) { return mySID, nil }}
}

func noSyncRoot(string) (string, bool) { return "", false }

// listed is what cloudFolders finds, by folder.
func listed(t *testing.T, environ []string, keys cloudKeys) map[string]string {
	t.Helper()
	folders, err := cloudFolders(environ, keys)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range folders {
		out[f.path] = f.program
	}
	return out
}

func TestCloudFoldersOfOneDrive(t *testing.T) {
	t.Setenv("CF_TEST_ROOT", `D:\expanded`)
	root := testKey(t, "Accounts", `Accounts\Personal`, `Accounts\Business1`, `Accounts\Business2`, `Accounts\Business3`,
		`Accounts\Business4`, `Accounts\Business5`)
	setValue(t, root+`\Accounts\Personal`, `C:\Users\Ann\OneDrive`, false)
	setValue(t, root+`\Accounts\Business1`, `%CF_TEST_ROOT%\Work`, true)
	// Business2 has no folder: an account that is not set up.
	setValue(t, root+`\Accounts\Business3`, "", false)
	setValue(t, root+`\Accounts\Business4`, `%CF_TEST_ROOT%\Plain`, false) // variables in a REG_SZ
	setValue(t, root+`\Accounts\Business5`, `\\?\UNC\server\share\Team`, false)
	got := listed(t, []string{
		`OneDrive=C:\Users\Ann\OneDrive`,
		`ONEDRIVECOMMERCIAL=E:\OneDrive - Firm\`,
		`OneDriveConsumer=\\?\F:\Consumer`,
		`OneDriveEmpty=`,
		`OneDriveTenant=contoso`, // not one of OneDrive's folders
		`OneDriveLibraries=\\server\libraries`,
		`NotOneDrive=C:\no`,
		`=C:=C:\hidden`,
	}, testKeys(root))
	want := map[string]string{`C:\Users\Ann\OneDrive`: "OneDrive", `D:\expanded\Work`: "OneDrive", `E:\OneDrive - Firm`: "OneDrive",
		`D:\expanded\Plain`: "OneDrive", `\\server\share\Team`: "OneDrive", `F:\Consumer`: "OneDrive", `\\server\libraries`: "OneDrive"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

func TestCloudFoldersWithoutAnyList(t *testing.T) {
	root := testKey(t)
	keys := testKeys(root + `\none`)
	keys.sid = func() (string, error) { return "", errors.New("not asked without a list") }
	if got := listed(t, nil, keys); len(got) != 0 {
		t.Errorf("got %v", got)
	}
}

// Every list of Windows and of the programs that keep their own: only this
// user's entries count, and those that name no user.
func TestCloudFolders(t *testing.T) {
	home := config.LongPath(t.TempDir())
	appData, local := filepath.Join(home, "Roaming"), filepath.Join(home, "Local")
	for _, p := range []string{filepath.Join(home, "iCloudDrive"), filepath.Join(appData, "Dropbox"), filepath.Join(local, "Dropbox")} {
		mkdir(t, p)
	}
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	quoted := strings.ReplaceAll(home, `\`, `\\`)
	write(filepath.Join(appData, "Dropbox", "info.json"), `{"personal": {"path": "`+quoted+`\\Dropbox", "host": 12, "is_team": false, "subscription_type": "Basic"}}`)
	write(filepath.Join(local, "Dropbox", "info.json"), "\ufeff"+`{"business": {"path": "E:\\Firm Dropbox"}, "personal": {"host": 1}}`)

	sync := func(id string) string { return `Sync\` + id + `\UserSyncRoots` }
	box, shared, theirs, mixed, guid, bare := "Box!"+mySID+"!Account", "Shared!x", "Drive!"+otherSID+"!a",
		"Mixed!x", "{0F4B7E21-0000-0000-0000-000000000000}!"+mySID+"!b", "Bare!"+mySID+"!c"
	sub := []string{"Sync", "Accounts", "Engines", `Engines\OneDrive`, `Engines\OneDrive\abc`, `Engines\OneDrive\def`}
	for _, id := range []string{box, shared, theirs, mixed, guid} {
		sub = append(sub, `Sync\`+id, sync(id))
	}
	sub = append(sub, `Sync\`+bare) // no UserSyncRoots
	root := testKey(t, sub...)
	in := func(name string) string { return filepath.Join(home, name) }
	setNamed(t, root+`\`+sync(box), mySID, in("Box"), false)
	setNamed(t, root+`\`+sync(shared), "Root", in("Shared"), false)
	setNamed(t, root+`\`+sync(theirs), otherSID, in("Theirs"), false)
	setNamed(t, root+`\`+sync(mixed), otherSID, in("Not mine"), false)
	setNamed(t, root+`\`+sync(mixed), strings.ToLower(mySID), in("Mine"), false)
	setNamed(t, root+`\`+sync(guid), mySID, `%CF_TEST_ROOT%\Guid`, true)
	setNamed(t, root+`\Engines\OneDrive\abc`, "MountPoint", in(`Firm\Site - Documents`), false)
	t.Setenv("CF_TEST_ROOT", home)

	got := listed(t, []string{"USERPROFILE=" + home, "APPDATA=" + appData, "LocalAppData=" + local}, testKeys(root))
	want := map[string]string{
		in("Box"): "Box", in("Shared"): "Shared", in("Mine"): "Mixed", in("Guid"): "another cloud program",
		in(`Firm\Site - Documents`): "OneDrive", in("iCloudDrive"): "iCloud Drive", in("Dropbox"): "Dropbox",
		`E:\Firm Dropbox`: "Dropbox",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
}

// Every folder inside a cloud program's folder is refused, and the folder itself
// and every folder that holds one; only the home folder may hold one. The roots
// come from the variables, the accounts and Windows' list.
func TestCheckCloudFolders(t *testing.T) {
	home := config.LongPath(t.TempDir())
	one := filepath.Join(home, "OneDrive")
	work := filepath.Join(home, "Firm", "OneDrive - Firm")
	box := filepath.Join(home, "Company", "Box")
	for _, p := range []string{one, work, box, filepath.Join(home, "docs"), filepath.Join(home, "iCloudDrive")} {
		mkdir(t, p)
	}
	root := testKey(t, "Accounts", `Accounts\Business1`, "Sync", `Sync\Box!`+mySID+`!a`, `Sync\Box!`+mySID+`!a\UserSyncRoots`)
	setValue(t, root+`\Accounts\Business1`, work, false)
	setNamed(t, root+`\Sync\Box!`+mySID+`!a\UserSyncRoots`, mySID, box, false)
	environ := []string{"UserProfile=" + home, "OneDrive=" + one}
	keys := testKeys(root)
	for _, tt := range []struct{ path, want string }{
		{one, "is in a folder that OneDrive manages"},
		{strings.ToUpper(filepath.Join(one, "sub")), "is in a folder that OneDrive manages"},
		{filepath.Join(work, "not", "there"), "is in a folder that OneDrive manages"},
		{filepath.Join(home, "Firm"), "holds a folder that OneDrive manages"},
		{filepath.Join(box, "sub"), "is in a folder that Box manages"},
		{filepath.Join(home, "Company"), "holds a folder that Box manages"},
		{filepath.Join(home, "iCloudDrive", "sub"), "is in a folder that iCloud Drive manages"},
		{filepath.Dir(home), "holds a folder that"},
		{home, ""},
		{strings.ToLower(home), ""},
		{filepath.Join(home, "docs"), ""},
		{filepath.Join(home, "OneDrive2"), ""},
	} {
		err := checkManaged(tt.path, environ, keys, noSyncRoot)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s: got %v, want %q", tt.path, err, tt.want)
		}
	}
	// A home folder that is itself in OneDrive is refused.
	if err := checkManaged(one, []string{"USERPROFILE=" + one, "OneDrive=" + one}, keys, noSyncRoot); err == nil {
		t.Error("the OneDrive folder passed as a home folder")
	}
	// What the driver of Windows knows counts too, also for the home folder.
	asked := func(path string) (string, bool) { return "Seafile", path == home }
	if err := checkManaged(home, environ, keys, asked); err == nil || !strings.Contains(err.Error(), "is in a folder that Seafile manages") {
		t.Errorf("got %v", err)
	}
}

// A list that exists but cannot be read is a refusal, never an empty list.
func TestCheckCloudFoldersRefusesWhatItCannotRead(t *testing.T) {
	refused := func(t *testing.T, environ []string, keys cloudKeys) {
		t.Helper()
		err := checkManaged(t.TempDir(), environ, keys, noSyncRoot)
		if err == nil || !strings.Contains(err.Error(), "cannot tell which folders cloud programs manage") {
			t.Errorf("got %v", err)
		}
	}
	dropbox := func(t *testing.T, make func(path string) error) []string {
		t.Helper()
		appData := t.TempDir()
		mkdir(t, filepath.Join(appData, "Dropbox"))
		if err := make(filepath.Join(appData, "Dropbox", "info.json")); err != nil {
			t.Fatal(err)
		}
		return []string{"APPDATA=" + appData}
	}
	id := "Box!" + mySID + "!a"
	for name, set := range map[string]func(t *testing.T) ([]string, cloudKeys){
		"an account": func(t *testing.T) ([]string, cloudKeys) {
			root := testKey(t, "Accounts", `Accounts\Personal`)
			setNumber(t, root+`\Accounts\Personal`, "UserFolder")
			return nil, testKeys(root)
		},
		"a sync root": func(t *testing.T) ([]string, cloudKeys) {
			root := testKey(t, "Sync", `Sync\`+id, `Sync\`+id+`\UserSyncRoots`)
			setNumber(t, root+`\Sync\`+id+`\UserSyncRoots`, mySID)
			return nil, testKeys(root)
		},
		"an account that is no path": func(t *testing.T) ([]string, cloudKeys) {
			root := testKey(t, "Accounts", `Accounts\Personal`)
			setValue(t, root+`\Accounts\Personal`, "OneDrive", false)
			return nil, testKeys(root)
		},
		"a sync root on a volume without a letter": func(t *testing.T) ([]string, cloudKeys) {
			root := testKey(t, "Sync", `Sync\`+id, `Sync\`+id+`\UserSyncRoots`)
			setNamed(t, root+`\Sync\`+id+`\UserSyncRoots`, mySID, `\\?\Volume{11111111-2222-3333-4444-555555555555}\Box`, false)
			return nil, testKeys(root)
		},
		"a library on a device": func(t *testing.T) ([]string, cloudKeys) {
			root := testKey(t, "Engines", `Engines\OneDrive`, `Engines\OneDrive\abc`)
			setNamed(t, root+`\Engines\OneDrive\abc`, "MountPoint", `\\.\pipe\box`, false)
			return nil, testKeys(root)
		},
		"a Dropbox folder that is no path": func(t *testing.T) ([]string, cloudKeys) {
			return dropbox(t, func(p string) error { return os.WriteFile(p, []byte(`{"personal": {"path": "C:Dropbox"}}`), 0o600) }), testKeys(testKey(t))
		},
		"a variable of OneDrive that is no path": func(t *testing.T) ([]string, cloudKeys) {
			return []string{`OneDriveCommercial=\Users\Ann\OneDrive`}, testKeys(testKey(t))
		},
		"who the user is": func(t *testing.T) ([]string, cloudKeys) {
			keys := testKeys(testKey(t, "Sync", `Sync\`+id))
			keys.sid = func() (string, error) { return "", errors.New("no token") }
			return nil, keys
		},
		"a library": func(t *testing.T) ([]string, cloudKeys) {
			root := testKey(t, "Engines", `Engines\OneDrive`, `Engines\OneDrive\abc`)
			setNumber(t, root+`\Engines\OneDrive\abc`, "MountPoint")
			return nil, testKeys(root)
		},
		"Dropbox's list that is not JSON": func(t *testing.T) ([]string, cloudKeys) {
			return dropbox(t, func(p string) error { return os.WriteFile(p, []byte(`{"personal": {"pa`), 0o600) }), testKeys(testKey(t))
		},
		"Dropbox's list of another shape": func(t *testing.T) ([]string, cloudKeys) {
			return dropbox(t, func(p string) error { return os.WriteFile(p, []byte(`["C:\\Dropbox"]`), 0o600) }), testKeys(testKey(t))
		},
		"Dropbox's list that cannot be read": func(t *testing.T) ([]string, cloudKeys) {
			return dropbox(t, func(p string) error { return os.Mkdir(p, 0o700) }), testKeys(testKey(t))
		},
	} {
		t.Run(name, func(t *testing.T) {
			environ, keys := set(t)
			refused(t, environ, keys)
		})
	}
	// Another user's broken entry is not this user's business.
	other := "Box!" + otherSID + "!a"
	root := testKey(t, "Sync", `Sync\`+other, `Sync\`+other+`\UserSyncRoots`, `Sync\Shared`, `Sync\Shared\UserSyncRoots`)
	setNumber(t, root+`\Sync\`+other+`\UserSyncRoots`, otherSID)
	setNumber(t, root+`\Sync\Shared\UserSyncRoots`, otherSID)
	if err := checkManaged(t.TempDir(), nil, testKeys(root), noSyncRoot); err != nil {
		t.Errorf("another user's entries: %v", err)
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

// registerSyncRoot registers dir as a sync root of a program "CloudFerry Test"
// with the cloud files driver of Windows, as cloud programs do.
func registerSyncRoot(t *testing.T, dir string) {
	t.Helper()
	cldapi := windows.NewLazySystemDLL("cldapi.dll")
	name, err := windows.UTF16PtrFromString("CloudFerry Test")
	if err != nil {
		t.Fatal(err)
	}
	version, err := windows.UTF16PtrFromString("1.0")
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		t.Fatal(err)
	}
	// CF_SYNC_REGISTRATION and CF_SYNC_POLICIES (cfapi.h).
	registration := struct {
		size             uint32
		name, version    *uint16
		identity         uintptr
		identityLength   uint32
		fileIdentity     uintptr
		fileIdentitySize uint32
		id               windows.GUID
	}{name: name, version: version, id: windows.GUID{Data1: 0x6c1d5a1e, Data2: 0x1f7a, Data3: 0x4d55}}
	registration.size = uint32(unsafe.Sizeof(registration))
	policies := struct {
		size                         uint32
		hydration, hydrationModifier uint16
		population, populationMod    uint16
		inSync, hardLink, management uint32
	}{hydration: 3, population: 3} // always full: nothing is ever fetched
	policies.size = uint32(unsafe.Sizeof(policies))
	r, _, _ := cldapi.NewProc("CfRegisterSyncRoot").Call(uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&registration)),
		uintptr(unsafe.Pointer(&policies)), 0)
	if int32(r) < 0 {
		t.Fatalf("CfRegisterSyncRoot: %#x", uint32(r))
	}
	t.Cleanup(func() {
		if r, _, _ := cldapi.NewProc("CfUnregisterSyncRoot").Call(uintptr(unsafe.Pointer(path))); int32(r) < 0 {
			t.Errorf("CfUnregisterSyncRoot: %#x", uint32(r))
		}
	})
}

// The driver of Windows answers for a registered sync root and for what lies in
// it, so a folder that no list of the registry names is refused too.
func TestSyncRootOfARegisteredFolder(t *testing.T) {
	d := config.LongPath(t.TempDir())
	root := mkdir(t, filepath.Join(d, "Root"))
	inside := mkdir(t, filepath.Join(root, "sub"))
	beside := mkdir(t, filepath.Join(d, "beside"))
	registerSyncRoot(t, root)
	for _, p := range []string{root, inside} {
		if program, ok := syncRootOf(p); !ok || program != "CloudFerry Test" {
			t.Errorf("%s: %q %v", p, program, ok)
		}
		if err := CheckSyncDir(p); err == nil || !strings.Contains(err.Error(), "CloudFerry Test manages") {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{beside, d, filepath.Join(d, "not there")} {
		if program, ok := syncRootOf(p); ok {
			t.Errorf("%s: in a sync root of %q", p, program)
		}
	}
}

// The lists of this computer can be read, and reading them is cheap: a check of
// a folder runs at every run.
func TestCloudFoldersOfThisComputer(t *testing.T) {
	folders, err := cloudFolders(os.Environ(), systemKeys)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CI") != "" {
		ids, err := subKeys(registry.LOCAL_MACHINE, syncRootManager)
		t.Logf("sync roots Windows keeps here: %q (%v); cloud folders: %q", ids, err, folders)
	}
	d := t.TempDir()
	const n = 100
	start := time.Now()
	for range n {
		if err := checkCloudFolders(d, os.Environ()); err != nil {
			t.Fatal(err)
		}
	}
	each := time.Since(start) / n
	t.Logf("a check of a folder takes %v (%d cloud folders here)", each, len(folders))
	if each > time.Second {
		t.Errorf("a check of a folder takes %v", each)
	}
}
