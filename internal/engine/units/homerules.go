package units

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// What of the home folder is never synced (docs/specs/13-windows.md, "Sync
// folders"). The rules belong to the system and are empty on Linux.

// HomeRefuse, if set, says why a folder of the home folder is never synced, ""
// if it may be. abs is where the folder is or would be: it need not exist (a
// folder that is only in the cloud). It is not asked about a mount point.
var HomeRefuse func(name, abs string) string

func refusal(name, abs string) string {
	if HomeRefuse == nil {
		return ""
	}
	return HomeRefuse(name, abs)
}

// hidden reports whether the system marks the entry as hidden or as its own.
func hidden(e fs.DirEntry) bool {
	fi, err := e.Info()
	return err == nil && hiddenOrSystem(fi)
}

// checkRootFiles stops the sync of the files directly in home while one of them
// is a hidden or system file that no rule of filters leaves out: rclone's
// filters cannot tell such a file from any other and would sync it.
func checkRootFiles(home string, filters []byte) error {
	ents, err := os.ReadDir(home)
	if err != nil {
		return err
	}
	ignored := ignoreMatcher(filters)
	for _, e := range ents {
		if !e.Type().IsRegular() || ignored(e.Name()) {
			continue
		}
		fi, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if hiddenOrSystem(fi) {
			return fmt.Errorf("%s is a hidden or system file, which CloudFerry never syncs, so the files in your home folder are not synced: move it away or make it a normal file", filepath.Join(home, e.Name()))
		}
	}
	return nil
}

// leftOutNote is the note of a switched-on folder whose link leaves shortcuts
// of Windows out: it names them.
func leftOutNote(pairFilters, unitID string) string {
	b, err := os.ReadFile(unitFiltersPath(pairFilters, unitID))
	if err != nil {
		return ""
	}
	names := engine.ShortcutRuleNames(b)
	if len(names) == 0 {
		return ""
	}
	if len(names) == 1 {
		return names[0] + " in this folder is not synced: Windows uses this name for its own shortcut."
	}
	last := len(names) - 1
	return strings.Join(names[:last], ", ") + " and " + names[last] + " in this folder are not synced: Windows uses these names for its own shortcuts."
}

// rewriteFilters writes the filters file of a link that exists: what its first
// link added to the file stays.
func rewriteFilters(p string, content []byte) error {
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return writeIfChanged(p, engine.KeepShortcutRules(content, old))
}
