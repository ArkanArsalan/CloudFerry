package windows

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
)

// The folders of other cloud programs are never synced (docs/specs/13-windows.md,
// "Sync folders"). The programs are named here although provider names belong in
// internal/provider: these are not CloudFerry's clouds but programs of the
// computer, whatever cloud a pair uses.

const (
	// Windows' list of the sync roots that cloud programs register with it,
	// under HKEY_LOCAL_MACHINE: in <provider>!<user SID>!<account> the key
	// UserSyncRoots holds the folder under the user's SID.
	syncRootManager = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\SyncRootManager`
	// Under HKEY_CURRENT_USER: the libraries of SharePoint and Teams that
	// OneDrive syncs, <provider>\<id>, the value MountPoint.
	syncEngines = `Software\SyncEngines\Providers`
	// Under HKEY_CURRENT_USER: one key per signed-in OneDrive account.
	oneDriveAccounts = `Software\Microsoft\OneDrive\Accounts`

	unnamedProgram = "another cloud program"
)

// cloudKeys are the registry keys that list folders of cloud programs, and whose
// entries count.
type cloudKeys struct {
	machine                      registry.Key // holds syncRoots; HKEY_LOCAL_MACHINE but in tests
	syncRoots, accounts, engines string       // the last two under HKEY_CURRENT_USER
	sid                          func() (string, error)
}

var systemKeys = cloudKeys{registry.LOCAL_MACHINE, syncRootManager, oneDriveAccounts, syncEngines, currentSID}

// cloudFolder is a folder that a cloud program manages.
type cloudFolder struct{ program, path string }

// checkCloudFolders refuses a folder that a cloud program manages: one inside
// such a folder, that folder itself, or a folder that holds one. The home folder
// itself may hold one: in home mode its folders are judged one by one (and no
// ordinary pair may be the home folder). A list that cannot be read is a
// refusal.
func checkCloudFolders(path string, environ []string) error {
	return checkManaged(path, environ, systemKeys, syncRootOf)
}

func checkManaged(path string, environ []string, keys cloudKeys, rootOf func(path string) (string, bool)) error {
	folders, err := cloudFolders(environ, keys)
	if err != nil {
		return fmt.Errorf("CloudFerry cannot tell which folders cloud programs manage, so it does not sync %s (%v)", path, err)
	}
	home := envValue(environ, "USERPROFILE")
	for _, f := range folders {
		switch {
		case config.LocalWithin(path, f.path):
			return fmt.Errorf("%s is in a folder that %s manages (%s), so CloudFerry does not sync it", path, f.program, f.path)
		case config.LocalWithin(f.path, path) && !config.SamePath(config.LongPath(path), config.LongPath(home)):
			return fmt.Errorf("%s holds a folder that %s manages (%s), so CloudFerry does not sync it", path, f.program, f.path)
		}
	}
	if program, ok := rootOf(path); ok {
		return fmt.Errorf("%s is in a folder that %s manages, so CloudFerry does not sync it", path, program)
	}
	return nil
}

// The variables that OneDrive sets to its folders. Another name that starts
// with "OneDrive" may be anyone's: only a path in it counts.
var oneDriveVars = map[string]bool{"ONEDRIVE": true, "ONEDRIVECONSUMER": true, "ONEDRIVECOMMERCIAL": true}

// cloudFolders lists the folders of cloud programs that the registry, the
// variables of environ and the programs' own files name, sorted by path. A list
// that exists but cannot be read is an error, and so is an entry that is not
// empty and not a path: its folder cannot be told.
func cloudFolders(environ []string, keys cloudKeys) ([]cloudFolder, error) {
	found := map[string]cloudFolder{}
	var odd error
	add := func(program, value string) {
		if strings.TrimSpace(value) == "" {
			return
		}
		path, ok := drivePath(value)
		if !ok {
			odd = fmt.Errorf("%s names the folder %q, which is not on a drive or a network", program, value)
			return
		}
		if old, ok := found[config.PathKey(path)]; ok && old.program != unnamedProgram {
			return
		}
		found[config.PathKey(path)] = cloudFolder{program, path}
	}
	for _, e := range environ {
		name, value, ok := strings.Cut(e, "=")
		if !ok || !strings.HasPrefix(strings.ToUpper(name), "ONEDRIVE") {
			continue
		}
		if _, isPath := drivePath(value); isPath || oneDriveVars[strings.ToUpper(name)] {
			add("OneDrive", value)
		}
	}
	if err := addOneDriveAccounts(keys.accounts, add); err != nil {
		return nil, fmt.Errorf("read the OneDrive accounts: %w", err)
	}
	if err := addSyncRoots(keys, add); err != nil {
		return nil, fmt.Errorf("read the sync roots that Windows keeps: %w", err)
	}
	if err := addSyncEngines(keys.engines, add); err != nil {
		return nil, fmt.Errorf("read the synced libraries: %w", err)
	}
	if err := addICloudDrive(envValue(environ, "USERPROFILE"), add); err != nil {
		return nil, err
	}
	if err := addDropbox(environ, add); err != nil {
		return nil, fmt.Errorf("read Dropbox's list of folders: %w", err)
	}
	if odd != nil {
		return nil, odd
	}
	return slices.SortedFunc(maps.Values(found), func(a, b cloudFolder) int {
		return strings.Compare(config.PathKey(a.path), config.PathKey(b.path))
	}), nil
}

// drivePath is value as the path of a folder on a drive or on a network,
// without the \\?\ that some programs write before it.
func drivePath(value string) (string, bool) {
	p := filepath.FromSlash(value)
	if rest, ok := strings.CutPrefix(p, `\\?\`); ok {
		p = rest
		if len(p) > 4 && strings.EqualFold(p[:4], `UNC\`) {
			p = `\\` + p[4:]
		}
	}
	vol := filepath.VolumeName(p)
	network := len(vol) > 2 && strings.HasPrefix(vol, `\\`) && vol[2] != '.' && vol[2] != '?'
	drive := len(vol) == 2 && vol[1] == ':' && filepath.IsAbs(p)
	if !network && !drive {
		return "", false
	}
	return filepath.Clean(p), true
}

// addOneDriveAccounts adds the folder of every account below key. A missing key
// or value means there is no such folder.
func addOneDriveAccounts(key string, add func(program, path string)) error {
	names, err := subKeys(registry.CURRENT_USER, key)
	if err != nil {
		return err
	}
	for _, name := range names {
		p, err := keyValue(registry.CURRENT_USER, key+`\`+name, "UserFolder")
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("account %s: %w", name, err)
		}
		add("OneDrive", p)
	}
	return nil
}

// addSyncRoots adds the folders that cloud programs registered with Windows for
// this user; an entry that names no user counts too.
func addSyncRoots(keys cloudKeys, add func(program, path string)) error {
	ids, err := subKeys(keys.machine, keys.syncRoots)
	if err != nil || len(ids) == 0 {
		return err
	}
	sid, err := keys.sid()
	if err != nil {
		return fmt.Errorf("ask Windows who you are: %w", err)
	}
	for _, id := range ids {
		parts := strings.Split(id, "!")
		if len(parts) > 1 && isOtherUser(parts[1], sid) {
			continue
		}
		err := addUserSyncRoots(keys.machine, keys.syncRoots+`\`+id+`\UserSyncRoots`, sid, programName(parts[0]), add)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
	}
	return nil
}

func addUserSyncRoots(root registry.Key, key, sid, program string, add func(program, path string)) error {
	k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return err
	}
	for _, name := range names {
		if isOtherUser(name, sid) {
			continue
		}
		p, err := stringValue(k, name)
		if err != nil {
			return err
		}
		add(program, p)
	}
	return nil
}

// isOtherUser reports whether name is the SID of another user than sid.
func isOtherUser(name, sid string) bool {
	return strings.HasPrefix(strings.ToUpper(name), "S-1-") && !strings.EqualFold(name, sid)
}

// programName is a provider's name, unless there is none but an identifier.
func programName(provider string) string {
	if provider == "" || strings.HasPrefix(provider, "{") {
		return unnamedProgram
	}
	return provider
}

// addSyncEngines adds the mount points of the sync engines below key.
func addSyncEngines(key string, add func(program, path string)) error {
	providers, err := subKeys(registry.CURRENT_USER, key)
	if err != nil {
		return err
	}
	for _, provider := range providers {
		ids, err := subKeys(registry.CURRENT_USER, key+`\`+provider)
		if err != nil {
			return err
		}
		for _, id := range ids {
			p, err := keyValue(registry.CURRENT_USER, key+`\`+provider+`\`+id, "MountPoint")
			if errors.Is(err, registry.ErrNotExist) {
				continue
			}
			if err != nil {
				return fmt.Errorf("%s %s: %w", provider, id, err)
			}
			add(programName(provider), p)
		}
	}
	return nil
}

// addICloudDrive adds iCloud Drive's folder in the profile, which may be in no
// list of the registry.
func addICloudDrive(home string, add func(program, path string)) error {
	if !filepath.IsAbs(home) {
		return nil
	}
	p := filepath.Join(home, "iCloudDrive")
	_, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	add("iCloud Drive", p)
	return nil
}

// addDropbox adds the folders that Dropbox's own info.json names.
func addDropbox(environ []string, add func(program, path string)) error {
	for _, v := range []string{"APPDATA", "LOCALAPPDATA"} {
		dir := envValue(environ, v)
		if !filepath.IsAbs(dir) {
			continue
		}
		file := filepath.Join(dir, "Dropbox", "info.json")
		b, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var accounts map[string]struct {
			Path string `json:"path"`
		}
		if err := json.Unmarshal(bytes.TrimPrefix(b, []byte("\ufeff")), &accounts); err != nil {
			return fmt.Errorf("%s cannot be understood: %w", file, err)
		}
		for _, a := range accounts {
			add("Dropbox", a.Path)
		}
	}
	return nil
}

// subKeys names the keys below key; a missing key has none.
func subKeys(root registry.Key, key string) ([]string, error) {
	k, err := registry.OpenKey(root, key, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer k.Close()
	return k.ReadSubKeyNames(-1)
}

func keyValue(root registry.Key, key, name string) (string, error) {
	k, err := registry.OpenKey(root, key, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	return stringValue(k, name)
}

// stringValue reads a value that names a folder, with the variables in it
// written out, whatever the type of the value: not every program sets
// REG_EXPAND_SZ for them.
func stringValue(k registry.Key, name string) (string, error) {
	p, _, err := k.GetStringValue(name)
	if err != nil {
		return "", err
	}
	return registry.ExpandString(p)
}

// envValue is the value of the variable name in environ (as os.Environ returns
// it); Windows does not tell names apart by their capitals.
func envValue(environ []string, name string) string {
	for _, e := range environ {
		if n, v, ok := strings.Cut(e, "="); ok && strings.EqualFold(n, name) {
			return v
		}
	}
	return ""
}

// currentSID is the SID of the user this process runs as.
func currentSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

var cfGetSyncRootInfoByPath = windows.NewLazySystemDLL("cldapi.dll").NewProc("CfGetSyncRootInfoByPath")

// syncRootOf asks the cloud files driver of Windows whether path lies in a sync
// root, and whose. It is only a second source after the registry: a system
// without the call, or a path in no sync root, gives no answer.
func syncRootOf(path string) (program string, ok bool) {
	if cfGetSyncRootInfoByPath.Find() != nil {
		return "", false
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", false
	}
	var info struct { // CF_SYNC_ROOT_PROVIDER_INFO (cfapi.h)
		status        uint32
		name, version [256]uint16
	}
	const providerInfo = 2 // CF_SYNC_ROOT_INFO_PROVIDER
	var n uint32
	r, _, _ := cfGetSyncRootInfoByPath.Call(uintptr(unsafe.Pointer(p)), providerInfo,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info), uintptr(unsafe.Pointer(&n)))
	if int32(r) < 0 { // an HRESULT
		return "", false
	}
	return programName(windows.UTF16ToString(info.name[:])), true
}
