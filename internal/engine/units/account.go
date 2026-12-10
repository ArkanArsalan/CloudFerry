package units

import (
	"errors"
	"fmt"
	"io/fs"
)

// ResetForNewAccount makes a pair in units mode forget the cloud it was synced
// with, after the user signed in with a different Apple ID. Every switched-on
// unit is switched off and its sync records (the engine's listings) are moved
// aside, never deleted, so switching it on again is a fresh first link that
// compares both sides and keeps both versions of any file that differs. The
// user's own folders and the trash are not touched. It returns the folders
// that were on ("" is the root unit), so the caller can queue a new check for
// each. The cloud folder baseline (Seen, Held) is dropped: the next run looks
// at the new account without creating folders by itself.
//
// The caller must hold the pair idle (Syncer.RunIdle). A pair in whole mode
// has nothing to reset here and is refused. If moving a unit's records aside
// fails half-way, the units already reset stay recorded as off.
func ResetForNewAccount(workDir string) (was []string, err error) {
	store := Store{Dir: workDir}
	st, err := store.Load()
	if err != nil {
		return nil, err
	}
	if st.Mode != ModeUnits {
		return nil, fmt.Errorf("units: the pair syncs as a whole, there are no folders to reset")
	}
	ts := stamp()
	reset := func(u *Unit) error {
		if !u.On && !u.Linked {
			return nil
		}
		if _, err := moveAside(unitWorkDir(workDir, u.ID), "account", ts); err != nil {
			return err
		}
		was = append(was, u.Folder)
		u.On, u.Linked, u.LastOutcome, u.LastMessage = false, false, "", ""
		return nil
	}
	err = reset(&st.Root)
	for i := 0; err == nil && i < len(st.Units); i++ {
		err = reset(&st.Units[i])
	}
	if err == nil {
		st.Baselined, st.Seen, st.Held = false, nil, nil
	}
	if serr := store.Save(st); err == nil {
		err = serr
	}
	return was, err
}

// ResetWholeForNewAccount moves the sync records of a whole-mode pair aside,
// never deleting them, so that it is linked again through the normal preview.
// The caller must hold the pair idle.
func ResetWholeForNewAccount(workDir string) error {
	_, err := moveWholeAside(workDir, stamp())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
