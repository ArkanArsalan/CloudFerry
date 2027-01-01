package units

// Windows takes top folder names that differ only in capital letters for one
// folder (FR-46, D-080 b). Such a folder stops, before any run, until the
// spellings agree: the run of a folder cannot see what is beside it.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// caseClashes says why the top folders of a name must not sync and what to do
// about it, by folded name: cloud is as the cloud lists them, local as this
// computer has them, synced as the folders that are switched on are spelled.
func caseClashes(cloud, local []string, synced ...string) map[string]string {
	type spelled struct{ cloud, local []string }
	names := map[string]*spelled{}
	at := func(disk string) *spelled {
		key := engine.FoldName(disk)
		if names[key] == nil {
			names[key] = &spelled{}
		}
		return names[key]
	}
	for _, n := range cloud {
		if s := at(engine.DiskName(n)); !slices.Contains(s.cloud, n) {
			s.cloud = append(s.cloud, n)
		}
	}
	for _, n := range local {
		if s := at(n); !slices.Contains(s.local, n) {
			s.local = append(s.local, n)
		}
	}
	out := map[string]string{}
	for key, s := range names {
		slices.Sort(s.cloud)
		slices.Sort(s.local)
		switch {
		case len(s.cloud) > 1:
			out[key] = fmt.Sprintf("%s, are in the cloud: %q and %q. Windows cannot keep both. Rename one in the cloud;", engine.SameName, s.cloud[0], s.cloud[1])
		case len(s.local) > 1:
			out[key] = fmt.Sprintf("%s, are in the same folder on this computer: %q and %q. Rename one;", engine.SameName, s.local[0], s.local[1])
		case len(s.cloud) == 1 && len(s.local) == 1 && engine.DiskName(s.cloud[0]) != s.local[0]:
			what := "Give both the same spelling;"
			// A synced folder is known by one spelling, and a cloud that keeps
			// capitals apart finds it by that one alone.
			if i := slices.IndexFunc(synced, func(n string) bool { return engine.FoldName(engine.DiskName(n)) == key }); i >= 0 {
				what = fmt.Sprintf("Spell it %q in both places;", synced[i])
			}
			out[key] = fmt.Sprintf("%s: the folder %q on this computer is %q in the cloud. %s", engine.SameName, s.local[0], s.cloud[0], what)
		}
	}
	return out
}

// syncedFolders is the names of the folders that are switched on.
func syncedFolders(st State) []string {
	var out []string
	for _, u := range st.Units {
		if u.On {
			out = append(out, u.Folder)
		}
	}
	return out
}

// localTops is the top folders of the pair on this computer. For a home folder
// unit that is its folder in the home folder, not one of that name in the pair's.
func localTops(local string, st State) ([]string, error) {
	out, err := dirNames(local, "")
	if err != nil {
		return nil, err
	}
	for _, u := range st.Units {
		if u.Home != "" {
			out = slices.DeleteFunc(out, func(n string) bool { return engine.FoldName(n) == engine.FoldName(u.Folder) })
			home, err := dirNames(filepath.Dir(u.Home), u.Folder)
			if err != nil {
				return nil, err
			}
			out = append(out, home...)
		}
	}
	return out, nil
}

// dirNames lists the folders in dir, only those spelled like name when it is
// set. A dir that is not there has none: its units stop on their own checks. One
// that cannot be read is an error: a second spelling in it would pass unseen.
func dirNames(dir, name string) ([]string, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("units: reading the folders on this computer: %w", err)
	}
	var out []string
	for _, e := range ents {
		if e.Type().IsDir() && (name == "" || engine.FoldName(e.Name()) == engine.FoldName(name)) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// listedOnce is a lister that already has the top folders of dest, so that one
// run lists them once.
type listedOnce struct {
	DirLister
	dest  string
	names []string
}

func (l listedOnce) ListDirs(ctx context.Context, dest string) ([]string, error) {
	if dest == l.dest {
		return slices.Clone(l.names), nil // a caller may change what it gets
	}
	return l.DirLister.ListDirs(ctx, dest)
}

func (l listedOnce) TwinName(dest, name string) string {
	if f, ok := l.DirLister.(twinFinder); ok {
		return f.TwinName(dest, name)
	}
	return ""
}

func (l listedOnce) TwinPath(ctx context.Context, dest string) (string, error) {
	if f, ok := l.DirLister.(twinFinder); ok {
		return f.TwinPath(ctx, dest)
	}
	return "", nil
}

// listFailed is the result of a run whose listing of the top folders failed:
// the run does not take the cloud for empty.
func listFailed(err error) engine.Result {
	res := engine.Result{Outcome: engine.Retryable, ExitCode: -1, Message: "cannot list the folders in the cloud: " + err.Error()}
	var auth *engine.AuthError
	var run interface{ RunOutcome() engine.Outcome }
	switch {
	case errors.As(err, &auth):
		res.Outcome = auth.Outcome
	case errors.As(err, &run):
		res.Outcome = run.RunOutcome()
	}
	return res
}
