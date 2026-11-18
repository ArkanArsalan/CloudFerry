package units

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// listingName is rclone bisync's file name part for a path: the characters
// "/ \ : ? *" and space become "_". Only names made of characters whose
// handling was checked against rclone 1.75 are accepted; anything else
// (braces, quotes, ...) reports ok=false so the caller re-checks instead of
// guessing a listing name.
func listingName(p string) (string, bool) {
	var b strings.Builder
	for _, r := range p {
		switch {
		case r == '/' || r == ' ':
			b.WriteByte('_')
		case unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_-.,()&+'", r):
			b.WriteRune(r)
		default:
			return "", false
		}
	}
	return b.String(), true
}

// listingEnds are the endings of the files bisync keeps per unit in its work
// dir: <path1>..<path2><ending>.
var listingEnds = func() []string {
	var out []string
	for _, p := range []string{".path1", ".path2"} {
		for _, s := range []string{".lst", ".lst-old", ".lst-new", ".lst-err"} {
			out = append(out, p+s)
		}
	}
	return append(out, ".lck")
}()

type listingMove struct{ from, to string }

// planListingMoves lists the renames that turn the listings of one work dir
// from the cloud path oldP to newP (both relative to the remote, "" parts
// already joined with the folder). A missing dir has none. An unknown file,
// or a lock file, is an error.
func planListingMoves(dir, oldP, newP string) ([]listingMove, error) {
	ents, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	oldN, ok1 := listingName(oldP)
	newN, ok2 := listingName(newP)
	if !ok1 || !ok2 {
		return nil, errors.New("a folder name has characters whose sync records cannot be renamed safely")
	}
	var mv []listingMove
	for _, e := range ents {
		if !e.Type().IsRegular() || !strings.Contains(e.Name(), "..") {
			continue
		}
		name := e.Name()
		stem := ""
		for _, end := range listingEnds {
			if strings.HasSuffix(name, end) {
				stem = strings.TrimSuffix(name, end)
				if end == ".lck" {
					return nil, fmt.Errorf("%s is locked by a sync", name)
				}
				mv = append(mv, listingMove{from: filepath.Join(dir, name), to: end})
				break
			}
		}
		if stem == "" {
			continue
		}
		if !strings.HasSuffix(stem, "_"+oldN) {
			return nil, fmt.Errorf("the sync record %s does not belong to %s", name, oldP)
		}
		last := &mv[len(mv)-1]
		last.to = filepath.Join(dir, strings.TrimSuffix(stem, oldN)+newN+last.to)
	}
	return mv, nil
}

// MoveListings renames the bisync listings of every unit of the pair (and of
// the pair work dir itself in whole mode) from cloud path oldPath to newPath,
// so that the next sync finds its prior listings and compares nothing again.
// It plans all renames first; any problem (unknown file, lock file, a target
// that exists) returns an error with nothing moved. A rename that fails
// half-way is undone. Nothing is deleted.
func MoveListings(pairWorkDir, oldPath, newPath string) error {
	st, err := Store{pairWorkDir}.Load()
	if err != nil {
		return err
	}
	var plan []listingMove
	add := func(dir, o, n string) error {
		mv, err := planListingMoves(dir, o, n)
		plan = append(plan, mv...)
		return err
	}
	if st.Mode != ModeUnits {
		if err := add(pairWorkDir, oldPath, newPath); err != nil {
			return err
		}
	} else {
		if err := add(unitWorkDir(pairWorkDir, RootID), oldPath, newPath); err != nil {
			return err
		}
		for _, u := range st.Units {
			if err := add(unitWorkDir(pairWorkDir, u.ID), oldPath+"/"+u.Folder, newPath+"/"+u.Folder); err != nil {
				return err
			}
		}
	}
	for _, m := range plan {
		if _, err := os.Lstat(m.to); err == nil {
			return fmt.Errorf("%s exists already", m.to)
		}
	}
	for i, m := range plan {
		if err := os.Rename(m.from, m.to); err != nil {
			for _, d := range plan[:i] {
				_ = os.Rename(d.to, d.from)
			}
			return err
		}
	}
	return nil
}

// ResetForNewCloudFolder is used after the pair's cloud folder changed and
// its sync records cannot be carried over: every switched-on folder (and the
// files directly in the home folder) is marked off and its sync records are
// moved aside (kept, never deleted), and the "new in the cloud" memory is
// cleared. It returns what was on, so the caller can check those again. No
// file on either side is touched.
func ResetForNewCloudFolder(pairWorkDir string) (folders []string, rootWasOn bool, err error) {
	store := Store{pairWorkDir}
	st, err := store.Load()
	if err != nil {
		return nil, false, err
	}
	if st.Mode != ModeUnits || !st.HomeMode {
		return nil, false, errors.New("only a home mode pair can change its cloud folder")
	}
	var ids []string
	if st.Root.On {
		rootWasOn = true
		ids = append(ids, RootID)
	}
	st.Root = Unit{ID: RootID}
	for i, u := range st.Units {
		if u.On {
			folders = append(folders, u.Folder)
		}
		if u.On || u.Linked {
			ids = append(ids, u.ID)
		}
		st.Units[i].On, st.Units[i].Linked, st.Units[i].LastOutcome, st.Units[i].LastMessage, st.Units[i].Home = false, false, "", "", ""
	}
	st.Baselined, st.Seen, st.Held = false, nil, nil
	if err := store.Save(st); err != nil {
		return nil, false, err
	}
	ts := stamp()
	for _, id := range ids {
		if _, err := moveAside(unitWorkDir(pairWorkDir, id), "old", ts); err != nil {
			return folders, rootWasOn, fmt.Errorf("the old sync records of %s could not be moved aside: %w", id, err)
		}
	}
	return folders, rootWasOn, nil
}
