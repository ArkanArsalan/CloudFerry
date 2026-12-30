package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

// pairState is <state>/pairs/<pair>.json (D-031): written by link, by the
// daemon and by a one-shot sync; read by status.
type pairState struct {
	Linked   bool      `json:"linked"`
	LinkedAt time.Time `json:"linked_at"`
	// Paused survives restarts: the daemon starts such a pair paused.
	Paused bool `json:"paused,omitempty"`
	// SignedOut (D-053): the user signed out of iCloud. Nothing syncs until
	// they sign in again; SignedOutID is the SHA-256 of the lower-cased Apple
	// ID that was signed in (never the address itself). LoginID is the same
	// hash of the Apple ID of a sign-in in progress.
	SignedOut   bool   `json:"signed_out,omitempty"`
	SignedOutID string `json:"signed_out_id,omitempty"`
	LoginID     string `json:"login_id,omitempty"`
	// AccountID is the hash of the account the sync records belong to (FR-44).
	// Unchecked: a sign-in may have changed the account and did not finish;
	// nothing syncs until one does.
	AccountID string `json:"account_id,omitempty"`
	Unchecked bool   `json:"account_unchecked,omitempty"`
	// OwnKey: the user's own Google key is in the rclone config (FR-46), as of
	// its generation OwnKeyGen (see configGeneration).
	OwnKey    bool   `json:"own_key,omitempty"`
	OwnKeyGen string `json:"own_key_gen,omitempty"`
	// AuthOKAt is when the cloud sign-in was last confirmed: the last
	// successful sync, link or login (FR-22). Zero in files from before v0.3.
	AuthOKAt  time.Time      `json:"auth_ok_at,omitempty"`
	Status    *syncer.Status `json:"status,omitempty"`
	UpdatedAt time.Time      `json:"updated_at"`
	// Watcher findings recorded by the daemon.
	WatchSkipped    []string `json:"watch_skipped,omitempty"`
	WatchUnreadable []string `json:"watch_unreadable,omitempty"`
	WatchError      string   `json:"watch_error,omitempty"`
	// CloudMove is the rename of the iCloud folder that is under way (D-054).
	// While it is set nothing may sync; a restart finishes or rolls it back.
	CloudMove *cloudMove `json:"cloud_move,omitempty"`
}

// authOK is the last time the sign-in is known to have worked; for a state
// file without auth_ok_at it falls back to the link time.
func (s pairState) authOK() time.Time {
	if !s.AuthOKAt.IsZero() {
		return s.AuthOKAt
	}
	return s.LinkedAt
}

// authAgeDays is the whole days since the sign-in was last confirmed, or nil
// if that is unknown.
func authAgeDays(ok, now time.Time) *int {
	if ok.IsZero() {
		return nil
	}
	d := int(now.Sub(ok).Hours() / 24)
	if d < 0 {
		d = 0
	}
	return &d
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
		pair := strings.TrimSuffix(filepath.Base(path), ".json")
		work := filepath.Join(filepath.Dir(filepath.Dir(path)), "engine", pair)
		return pairState{}, fmt.Errorf("the state file %s is damaged (%v). To start over, move that file and the folder %s aside (rename them, do not delete), then run \"cloudferry link %s\": the link compares both sides again and keeps both versions of any file that differs", path, err, work, pair)
	}
	return st, nil
}

// writeState writes the file atomically (temp + rename), mode 0600.
func writeState(path string, st pairState) error {
	st.UpdatedAt = time.Now()
	if st.Status != nil && st.Status.LastSync.After(st.AuthOKAt) {
		st.AuthOKAt = st.Status.LastSync // a successful sync proves the sign-in works
	}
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
	return fsutil.Replace(tmp.Name(), path)
}

// guardBlocked reports whether the state says the pair is blocked by the
// delete guard: the only situation in which a forced sync may be confirmed.
func guardBlocked(st pairState) bool {
	return st.Status != nil && st.Status.GuardStopped()
}
