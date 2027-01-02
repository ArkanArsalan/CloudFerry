package windows

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"

	"github.com/ArkanArsalan/CloudFerry/internal/config"
)

// The entries of the home folder that are never synced
// (docs/specs/13-windows.md, "Sync folders").

const hiddenOrSystem = windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM

// HomeRefuse says why the folder name of the home folder, which is or would be
// at abs, is never synced, "" if it may be. It need not exist: a folder that is
// only in the cloud is judged by its name and place. What cannot be checked is
// refused.
func HomeRefuse(name, abs string) string {
	return homeRefuse(name, abs, os.Environ(), KnownFolderLookup)
}

func homeRefuse(name, abs string, environ []string, known func() (map[string]string, error)) string {
	// Windows opens such a name as another one: "AppData." is AppData.
	if strings.ContainsRune(name, ':') || name != strings.TrimRight(name, " .") {
		return "Windows reads this name as the name of another folder, so CloudFerry does not sync it; rename the folder to sync it"
	}
	if strings.ContainsAny(name, `<>"/\|?*`) {
		return "Windows does not allow this name for a folder, so CloudFerry does not sync it; rename the folder to sync it"
	}
	if strings.EqualFold(name, "AppData") {
		return "AppData holds the settings and private files of your programs, so CloudFerry does not sync it"
	}
	if why := refuseEntry(abs); why != "" {
		return why
	}
	if why := refuseMoved(name, abs, known); why != "" {
		return why
	}
	if err := checkCloudFolders(abs, environ); err != nil {
		return err.Error()
	}
	return ""
}

// refuseEntry judges what is at abs now.
func refuseEntry(abs string) string {
	cannot := func(err error) string {
		return fmt.Sprintf("CloudFerry cannot check this folder, so it does not sync it (%v)", err)
	}
	_, attrs, err := fileAttributes(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	if err != nil {
		return cannot(err)
	}
	if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		surrogate, _, err := standsForAnother(abs)
		if err != nil {
			return cannot(err)
		}
		if surrogate {
			return "This is only a shortcut to a folder in another place, so CloudFerry does not sync it"
		}
	}
	if attrs&hiddenOrSystem != 0 {
		return "Windows marks this folder as hidden or as part of the system, so CloudFerry does not sync it"
	}
	return ""
}

// refuseMoved refuses Desktop, Documents and the other usual folders when
// Windows keeps the real one somewhere else.
func refuseMoved(name, abs string, known func() (map[string]string, error)) string {
	for usual := range knownFolders {
		if !strings.EqualFold(name, usual) {
			continue
		}
		folders, err := known()
		if err != nil {
			return fmt.Sprintf("CloudFerry cannot ask Windows where your %s folder is, so it does not sync this one (%v)", usual, err)
		}
		if kept := folders[usual]; !config.SamePath(config.LongPath(kept), config.LongPath(abs)) {
			return fmt.Sprintf("Windows keeps your %s folder in another place (%s), so CloudFerry does not sync this one", usual, kept)
		}
		return ""
	}
	return ""
}

// The folders of the user that the shortcuts Windows keeps in Documents for old
// programs lead to.
var shortcutTargets = []string{"Music", "Pictures", "Videos"}

// readLink reads where a junction leads without following it; a variable so a
// test can make it fail.
var readLink = os.Readlink

// Shortcuts names the hidden shortcuts that Windows keeps for old programs
// directly in dir (Documents\My Music): hidden system junctions to the user's
// own Music, Pictures or Videos folder. Windows translates their names, so only
// where they lead tells them apart. One whose target cannot be read is none.
func Shortcuts(dir string) ([]string, error) { return shortcuts(dir, os.Environ(), KnownFolderLookup) }

func shortcuts(dir string, environ []string, known func() (map[string]string, error)) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("cannot check %s: %w", dir, err)
	}
	own := ownFolders(environ, known)
	var out []string
	for _, e := range ents {
		if e.Type()&os.ModeIrregular == 0 { // how Go reports a junction
			continue
		}
		p := filepath.Join(dir, e.Name())
		ok, err := hiddenJunction(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("cannot check %s: %w", p, err)
		}
		if !ok {
			continue
		}
		if target, err := readLink(p); err == nil && own[config.PathKey(config.LongPath(target))] {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// ownFolders are the places of the user's shortcutTargets, as config.PathKey of
// their long names: directly in the profile, where a shortcut still leads after
// the user moved a folder, and where Windows keeps them now.
func ownFolders(environ []string, known func() (map[string]string, error)) map[string]bool {
	out := map[string]bool{}
	add := func(p string) {
		if filepath.IsAbs(p) {
			out[config.PathKey(config.LongPath(p))] = true
		}
	}
	folders, err := known() // without an answer only the usual places count
	home := envValue(environ, "USERPROFILE")
	for _, name := range shortcutTargets {
		if home != "" {
			add(filepath.Join(home, name))
		}
		if err == nil {
			add(folders[name])
		}
	}
	return out
}

// hiddenJunction reports whether the entry at p is a hidden system junction to a
// folder. A symbolic link is not one.
func hiddenJunction(p string) (bool, error) {
	name, attrs, err := fileAttributes(p)
	if err != nil {
		return false, err
	}
	const want = windows.FILE_ATTRIBUTE_DIRECTORY | windows.FILE_ATTRIBUTE_REPARSE_POINT | hiddenOrSystem
	if attrs&want != want {
		return false, nil
	}
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return false, err
	}
	windows.FindClose(h)
	return data.Reserved0 == windows.IO_REPARSE_TAG_MOUNT_POINT, nil
}
