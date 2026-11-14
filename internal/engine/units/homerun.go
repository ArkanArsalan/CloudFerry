package units

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// homeRunsDir, inside the pair's trash root, holds one small marker file per
// trash run that a home folder unit (or a conflict resolve in a home folder)
// filled: <trash>/.home-runs/<run id> = "<folder>\n<resolved home path>\n".
// Its name is not a run id, so internal/trash ignores it. Runs without a
// marker (all older ones) restore under the pair's local folder as before.
const homeRunsDir = ".home-runs"

func validRunID(id string) bool {
	return id != "" && id == filepath.Base(id) && !strings.HasPrefix(id, ".")
}

// MarkHomeRun records that trash run runID holds files of the home folder
// `folder` whose resolved path is home.
func MarkHomeRun(pairTrash, runID, folder, home string) error {
	if !validRunID(runID) || folder == "" || !filepath.IsAbs(home) {
		return errors.New("units: bad home run marker")
	}
	dir := filepath.Join(pairTrash, homeRunsDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, runID), []byte(folder+"\n"+home+"\n"), 0o600)
}

// HomeRun returns the home folder a trash run belongs to; ok is false for a
// run without a marker.
func HomeRun(pairTrash, runID string) (folder, home string, ok bool) {
	if !validRunID(runID) {
		return "", "", false
	}
	b, err := os.ReadFile(filepath.Join(pairTrash, homeRunsDir, runID))
	if err != nil {
		return "", "", false
	}
	f, h, _ := strings.Cut(strings.TrimRight(string(b), "\n"), "\n")
	if f == "" || !filepath.IsAbs(h) {
		return "", "", false
	}
	return f, h, true
}

// PruneHomeRuns removes the markers of runs that no longer exist (purged,
// emptied or restored).
func PruneHomeRuns(pairTrash string) {
	ents, err := os.ReadDir(filepath.Join(pairTrash, homeRunsDir))
	if err != nil {
		return
	}
	for _, e := range ents {
		if _, err := os.Lstat(filepath.Join(pairTrash, e.Name())); errors.Is(err, fs.ErrNotExist) {
			_ = os.Remove(filepath.Join(pairTrash, homeRunsDir, e.Name()))
		}
	}
}
