package windows

import (
	"fmt"

	"golang.org/x/sys/windows"
)

// knownFolders are the user's usual folders, by their English names.
var knownFolders = map[string]*windows.KNOWNFOLDERID{
	"Desktop": windows.FOLDERID_Desktop, "Documents": windows.FOLDERID_Documents,
	"Pictures": windows.FOLDERID_Pictures, "Music": windows.FOLDERID_Music,
	"Videos": windows.FOLDERID_Videos, "Downloads": windows.FOLDERID_Downloads,
}

// KnownFolderLookup is what HomeRefuse and Shortcuts ask. The daemon's tests
// replace it: Windows answers a process once, with the folders of the real user,
// also after a test has given it another home folder.
var KnownFolderLookup = KnownFolders

// KnownFolders returns where Windows keeps the user's usual folders, by their
// English names. Windows lets the user move them, so they are not always
// directly in the home folder. A folder that cannot be asked for is an error.
func KnownFolders() (map[string]string, error) {
	out := map[string]string{}
	for name, id := range knownFolders {
		// Without the check that the folder exists: the place is what counts.
		p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY)
		if err != nil {
			return nil, fmt.Errorf("ask Windows where %s is: %w", name, err)
		}
		out[name] = p
	}
	return out, nil
}
