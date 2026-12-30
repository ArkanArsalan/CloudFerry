package windows

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows/registry"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
)

// OneDrive is named here although provider names belong in internal/provider:
// this is not one of CloudFerry's clouds but a program of Windows whose folders
// must never be synced, whatever cloud a pair uses.

// oneDriveAccounts holds one key per signed-in account, under HKEY_CURRENT_USER.
const oneDriveAccounts = `Software\Microsoft\OneDrive\Accounts`

// checkCloudFolders refuses a folder that OneDrive manages: one inside a
// OneDrive folder, that folder itself, or a folder that holds one. The home
// folder itself may hold one: in home mode its folders are judged one by one
// (and no ordinary pair may be the home folder). Folders that cannot be read are
// a refusal.
func checkCloudFolders(path string, environ []string) error {
	return checkManaged(path, environ, oneDriveAccounts)
}

func checkManaged(path string, environ []string, accountsKey string) error {
	roots, err := oneDriveRoots(environ, accountsKey)
	if err != nil {
		return fmt.Errorf("CloudFerry cannot tell which folders OneDrive manages, so it does not sync %s (%v)", path, err)
	}
	home := ""
	for _, e := range environ {
		if name, value, ok := strings.Cut(e, "="); ok && strings.EqualFold(name, "USERPROFILE") {
			home = value
		}
	}
	for _, root := range roots {
		switch {
		case config.LocalWithin(path, root):
			return fmt.Errorf("%s is in a folder that OneDrive manages (%s), so CloudFerry does not sync it", path, root)
		case config.LocalWithin(root, path) && !config.SamePath(config.LongPath(path), config.LongPath(home)):
			return fmt.Errorf("%s holds a folder that OneDrive manages (%s), so CloudFerry does not sync it", path, root)
		}
	}
	return nil
}

// OneDriveRoots lists the folders that OneDrive manages, sorted: those named by
// the OneDrive* variables of environ (as os.Environ returns it) and by the
// accounts in the registry. An account list that cannot be read is an error.
func OneDriveRoots(environ []string) ([]string, error) {
	return oneDriveRoots(environ, oneDriveAccounts)
}

func oneDriveRoots(environ []string, accountsKey string) ([]string, error) {
	var roots []string
	add := func(p string) {
		if filepath.IsAbs(p) {
			roots = append(roots, filepath.Clean(p))
		}
	}
	for _, e := range environ {
		if name, value, ok := strings.Cut(e, "="); ok && strings.HasPrefix(strings.ToUpper(name), "ONEDRIVE") {
			add(value)
		}
	}
	folders, err := accountFolders(accountsKey)
	if err != nil {
		return nil, fmt.Errorf("read the OneDrive accounts: %w", err)
	}
	for _, p := range folders {
		add(p)
	}
	slices.Sort(roots)
	return slices.Compact(roots), nil
}

// accountFolders reads UserFolder of every subkey of key. A missing key or value
// means there is no such folder.
func accountFolders(key string) ([]string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.ENUMERATE_SUB_KEYS)
	if errors.Is(err, registry.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer k.Close()
	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, name := range names {
		p, err := userFolder(key + `\` + name)
		if errors.Is(err, registry.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("account %s: %w", name, err)
		}
		out = append(out, p)
	}
	return out, nil
}

func userFolder(key string) (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer k.Close()
	p, kind, err := k.GetStringValue("UserFolder")
	if err != nil || kind != registry.EXPAND_SZ {
		return p, err
	}
	return registry.ExpandString(p)
}
