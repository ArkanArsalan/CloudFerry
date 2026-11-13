package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/bezon/cloudferry/internal/engine"
	"github.com/bezon/cloudferry/internal/syncer"
)

// pairState is <state>/pairs/<pair>.json (D-031): written by link, by the
// daemon and by a one-shot sync; read by status.
type pairState struct {
	Linked   bool      `json:"linked"`
	LinkedAt time.Time `json:"linked_at"`
	// Paused survives restarts: the daemon starts such a pair paused.
	Paused    bool           `json:"paused,omitempty"`
	Status    *syncer.Status `json:"status,omitempty"`
	UpdatedAt time.Time      `json:"updated_at"`
	// Watcher findings recorded by the daemon.
	WatchSkipped    []string `json:"watch_skipped,omitempty"`
	WatchUnreadable []string `json:"watch_unreadable,omitempty"`
	WatchError      string   `json:"watch_error,omitempty"`
}

// readState returns the zero state (not linked) if the file does not exist.
func readState(path string) (pairState, error) {
	var st pairState
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return pairState{}, fmt.Errorf("the state file %s is damaged (%v); it is safe to delete it, but the pair then counts as not linked", path, err)
	}
	return st, nil
}

// writeState writes the file atomically (temp + rename), mode 0600.
func writeState(path string, st pairState) error {
	st.UpdatedAt = time.Now()
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// guardBlocked reports whether the state says the pair is blocked by the
// delete guard: the only situation in which a forced sync may be confirmed.
func guardBlocked(st pairState) bool {
	return st.Status != nil && st.Status.State == syncer.StateBlocked &&
		st.Status.Outcome == engine.DeleteGuard.String()
}
