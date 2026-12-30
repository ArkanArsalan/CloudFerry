package main

// The account check of every successful sign-in (FR-44). The sync records
// belong to one cloud account: before a pair syncs with another (or an
// unknown) one they are moved aside, never deleted.
//
// While a sign-in may have changed the account, pairState.Unchecked holds the
// pair: nothing syncs, also after a crash, until a sign-in finishes.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
)

// unknownAccount is stored when the records belong to an account nobody can
// name; it never equals a hash.
const unknownAccount = "?"

const wholeOtherAccount = "this folder pair syncs as a whole and was signed in with another account; sign in with that account again"

// accountID is what is kept of an account key (Apple ID, drive id): a hash,
// "" if the key is unknown.
func accountID(providerName, key string) string {
	switch {
	case key == "":
		return ""
	case providerName == "icloud":
		return appleIDHash(key)
	}
	sum := sha256.Sum256([]byte(providerName + ":" + key))
	return hex.EncodeToString(sum[:])
}

// previousAccount is the account the records belong to, "" if the state does
// not say.
func (s pairState) previousAccount() string {
	if s.AccountID != "" {
		return s.AccountID
	}
	return s.SignedOutID
}

// configAccount reads the account of the remote from the own config. An
// encrypted config is decrypted for it and encrypted again.
func (o loginOpts) configAccount(ctx context.Context, providerName string) (id string, err error) {
	pr, ok := provider.Get(providerName)
	if !ok || pr.AccountKey() == "" {
		return "", nil
	}
	err = o.withPlainConfig(ctx, func() error {
		section, err := readSection(o.Config, o.Remote)
		id = accountID(providerName, sectionValue(section, pr.AccountKey()))
		return err
	})
	return id, err
}

// hasRecords says whether there is anything another account must not sync
// with. It fails closed: an unreadable folder state counts as records.
func hasRecords(workDir string, linked bool) bool {
	if workDir == "" {
		return linked
	}
	st, err := (units.Store{Dir: workDir}).Load()
	if err != nil {
		return true
	}
	if st.Mode != units.ModeUnits {
		lsts, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(workDir), "*.lst"))
		return linked || len(lsts) > 0
	}
	on := st.Baselined || st.Root.On || st.Root.Linked
	for _, u := range st.Units {
		on = on || u.On || u.Linked
	}
	return on
}

// isWhole reports a pair that syncs as one unit.
func isWhole(workDir string) bool {
	if workDir == "" {
		return true
	}
	st, err := (units.Store{Dir: workDir}).Load()
	return err == nil && st.Mode != units.ModeUnits
}

// refuseAccount reports a sign-in that must not happen: a pair that syncs as a
// whole cannot take an account that is known to be another one.
func refuseAccount(workDir, prev, now string) bool {
	return prev != "" && prev != unknownAccount && now != "" && prev != now && isWhole(workDir)
}

// resetRecords prepares the records for another or unknown account. A folder
// pair switches its folders off and returns those that were on. A whole pair
// loses its listings and must be linked again through the preview (relink).
// The caller holds the pair idle.
func resetRecords(workDir string) (was []string, relink bool, err error) {
	switch {
	case workDir == "":
		return nil, true, nil
	case !isWhole(workDir):
		was, err = units.ResetForNewAccount(workDir)
		return was, false, err
	}
	if _, err := os.Stat(workDir); os.IsNotExist(err) {
		return nil, true, nil
	}
	return nil, true, units.ResetWholeForNewAccount(workDir)
}

// hold marks the pair before a sign-in that may change the account. An unknown
// previous account is stored as such: a retry must not take the account an
// abandoned sign-in left in the config for the owner of the records.
func (s *pairState) hold(prev string) {
	if prev == "" {
		prev = unknownAccount
	}
	s.AccountID = prev
	s.Unchecked = true
}

// releaseTarget says what lets the pair sync again after a failed browser
// sign-in, which puts the config back: want is the account the config must
// name, keep the AccountID to store then. before is the state ahead of the
// hold and cur the config's account at that time. With unknown records only a
// hold of this very attempt may be undone.
func releaseTarget(held, before pairState, cur string) (want, keep string) {
	if held.AccountID == unknownAccount && !before.Unchecked {
		return cur, before.AccountID
	}
	return held.AccountID, held.AccountID
}

// signedInAs records a checked sign-in.
func (s *pairState) signedInAs(now string) {
	if s.SignedOut {
		s.SignedOut, s.Paused = false, false // sign-out had paused it; a pause of the user stays otherwise
	}
	s.Unchecked, s.SignedOutID, s.LoginID, s.AccountID = false, "", "", now
	s.AuthOKAt = time.Now()
}
