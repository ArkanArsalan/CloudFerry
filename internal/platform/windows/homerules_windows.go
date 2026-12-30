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
func HomeRefuse(name, abs string) string { return homeRefuse(name, abs, os.Environ(), KnownFolders) }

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

// HiddenLinks returns those of names that lie directly in dir as a hidden
// system junction or link, as Windows makes them for old programs.
func HiddenLinks(dir string, names []string) ([]string, error) {
	var out []string
	for _, n := range names {
		p := filepath.Join(dir, n)
		_, attrs, err := fileAttributes(p)
		if errors.Is(err, fs.ErrNotExist) || err == nil && attrs&hiddenOrSystem != hiddenOrSystem {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("cannot check %s: %w", p, err)
		}
		surrogate, isDir, err := standsForAnother(p)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("cannot check %s: %w", p, err)
		}
		if surrogate && isDir {
			out = append(out, n)
		}
	}
	return out, nil
}
