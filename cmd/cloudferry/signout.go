package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
)

// Signing out of iCloud (D-053). It removes only the saved session of the
// pair's remote from CloudFerry's own rclone config and pauses the pair. The
// folder choices, the sync records, the listings, the trash, the history and
// every file stay. While signed out nothing syncs (fail closed, see
// homeGuard); signing in again with the same Apple ID resumes, with another
// one every switched-on folder needs a new check before it syncs again.

const signedOutReason = "Signed out of iCloud. Your files are still here." // see signedOutText

// appleIDHash is what is kept of an Apple ID: SHA-256 of the lower-cased
// address, so a later sign-in can be compared without storing the address.
func appleIDHash(id string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(id))))
	return hex.EncodeToString(sum[:])
}

// sessionKey reports whether a key of an iclouddrive remote holds the sign-in
// itself (the password, the trust token, cookies, other session values).
func sessionKey(k string) bool {
	k = strings.ToLower(k)
	for _, s := range []string{"password", "token", "cookie", "session", "secret"} {
		if strings.Contains(k, s) {
			return true
		}
	}
	return false
}

// removeSession deletes the session keys of section [name] in the rclone
// config at path, line-based. The section itself, its type and apple_id, every
// other key and every other section stay as they are. A Google Drive section
// also keeps client_secret: with client_id it is the user's own key, a setting
// (FR-46). It returns the account key of the section (Apple ID, drive id or
// Google root folder, "" if there is none).
func removeSession(path, name string) (account string, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil // never signed in
	}
	if err != nil {
		return "", err
	}
	section, err := readSection(path, name)
	if err != nil {
		return "", err
	}
	google := sectionValue(section, "type") == "drive"
	lines := strings.Split(string(b), "\n")
	out := make([]string, 0, len(lines))
	in := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") {
			in = t == "["+name+"]"
		} else if in {
			k, v, _ := strings.Cut(t, "=")
			k = strings.TrimSpace(k)
			if k == "apple_id" || k == "drive_id" || (google && k == "root_folder_id") {
				account = strings.TrimSpace(v)
			}
			if sessionKey(k) && !(google && k == "client_secret") {
				continue
			}
		}
		out = append(out, l)
	}
	return account, writeFileAtomic(path, []byte(strings.Join(out, "\n")))
}

// signOutConfig removes the session from the own config like editConfig edits
// it: an encrypted config is decrypted for the edit and encrypted again right
// after, even if the edit failed.
//
// If the key of the encrypted config is gone from a working keyring, the
// config is set aside (never deleted) and the note says so (D-064).
func (o loginOpts) signOutConfig(ctx context.Context) (appleID, note string, err error) {
	setAside, err := o.openConfigForEdit(ctx)
	if err != nil {
		return "", "", err
	}
	if setAside {
		return "", signedOutSetAsideNote, nil
	}
	id, err := removeSession(o.Config, o.Remote)
	if o.Crypt != nil {
		_, _ = o.Crypt.Ensure(ctx)
	}
	if err != nil {
		return "", "", fmt.Errorf("cannot remove the sign-in from the rclone config: %w", err)
	}
	return id, "", nil
}

// isSignedOut is true from the moment a sign-out starts (or a sign-in that
// may change the account) until a sign-in finishes; the folder switches and checks refuse meanwhile.
func (d *pairDaemon) isSignedOut() bool {
	if d.signingOut.Load() {
		return true
	}
	if d.sw == nil {
		return false
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	return d.sw.st.SignedOut || d.sw.st.Unchecked
}

func signedOutErr(name string) error {
	return conflictErr("pair %q is signed out; sign in first", name)
}

// jobKeys are the folders with a check or a first sync queued or running.
func (d *pairDaemon) jobKeys() []string {
	var keys []string
	d.checks.mu.Lock()
	for _, j := range d.checks.jobs {
		keys = append(keys, j.key)
	}
	d.checks.mu.Unlock()
	d.links.mu.Lock()
	for _, j := range d.links.jobs {
		keys = append(keys, j.key)
	}
	d.links.mu.Unlock()
	return keys
}

// stopJobs cancels every queued check and first sync of the pair and waits
// until none is running.
func (b *daemonBackend) stopJobs(ctx context.Context, d *pairDaemon) error {
	for _, k := range d.jobKeys() {
		_, _ = b.cancelLink(d.pair.Name, k)
	}
	for d.activeLabel() != "" {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: waited too long for a running check or first sync to stop", api.ErrUnavailable)
		case <-time.After(50 * time.Millisecond):
		}
	}
	return nil
}

// SignOut pauses the pair, waits until nothing runs for it, removes the saved
// sign-in and records "signed out". If removing fails the pair stays paused
// and is not marked signed out.
func (b *daemonBackend) SignOut(ctx context.Context, name string) (_ api.Pair, err error) {
	defer b.signInResult(name, &err)
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	if b.onb == nil {
		return api.Pair{}, fmt.Errorf("%w: this daemon cannot sign out", api.ErrUnavailable)
	}
	p := d.pairSnap()
	if !canSignIn(p) {
		return api.Pair{}, conflictErr("%s", advancedLoginRefusal(p))
	}
	b.cancelBrowser(name)
	if err := b.browserBusy(); err != nil {
		return api.Pair{}, err
	}
	d.sw.mu.Lock()
	out := d.sw.st.SignedOut
	d.sw.mu.Unlock()
	if out {
		return b.pair(d), nil
	}
	d.signingOut.Store(true) // no new check or first sync can start from here on
	defer d.signingOut.Store(false)
	d.jobs.cancelAll()
	if err := d.setPaused(true); err != nil {
		return api.Pair{}, err
	}
	d.s.Pause()
	if err := b.stopJobs(ctx, d); err != nil {
		return api.Pair{}, err
	}
	var serr error
	if err := d.s.RunIdle(ctx, func() error { serr = b.removeSignedInSession(ctx, d); return nil }); err != nil {
		return api.Pair{}, fmt.Errorf("%w: waited too long for a running sync: %v", api.ErrUnavailable, err)
	}
	if serr != nil {
		return api.Pair{}, serr
	}
	b.onb.log.Info("signed out of "+cloudName(p.Provider), "pair", name)
	b.publishState(d)
	return b.pair(d), nil
}

// removeSignedInSession runs while the pair is idle.
func (b *daemonBackend) removeSignedInSession(ctx context.Context, d *pairDaemon) error {
	_, o, err := b.loginTarget(d.pair.Name)
	if err != nil {
		return err
	}
	b.onb.loginMu.Lock()
	defer b.onb.loginMu.Unlock()
	id, note, err := o.signOutConfig(ctx)
	if err != nil {
		return err
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	d.sw.signOutNote = note
	d.sw.st.SignedOut, d.sw.st.Paused, d.sw.st.Unchecked = true, true, false
	d.sw.st.LoginID = ""
	d.sw.st.SignedOutID = accountID(d.pairSnap().Provider, id)
	if err := d.sw.write(d.s.Status()); err != nil {
		return fmt.Errorf("signed out, but this could not be saved (a restart may show the old state): %w", err)
	}
	return nil
}
