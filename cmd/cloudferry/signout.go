package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
)

// Signing out of iCloud (D-053). It removes only the saved session of the
// pair's remote from CloudFerry's own rclone config and pauses the pair. The
// folder choices, the sync records, the listings, the trash, the history and
// every file stay. While signed out nothing syncs (fail closed, see
// homeGuard); signing in again with the same Apple ID resumes, with another
// one every switched-on folder needs a new check before it syncs again.

const signedOutReason = "Signed out of iCloud. Your files are still here."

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
// other key and every other section stay as they are. It returns the Apple ID
// of the section ("" if there is none).
func removeSession(path, name string) (appleID string, err error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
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
			if k == "apple_id" {
				appleID = strings.TrimSpace(v)
			}
			if sessionKey(k) {
				continue
			}
		}
		out = append(out, l)
	}
	return appleID, writeFileAtomic(path, []byte(strings.Join(out, "\n")))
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

// isSignedOut is true from the moment a sign-out starts until a sign-in
// finishes; the folder switches and checks refuse meanwhile.
func (d *pairDaemon) isSignedOut() bool {
	if d.signingOut.Load() {
		return true
	}
	if d.sw == nil {
		return false
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	return d.sw.st.SignedOut
}

func signedOutErr(name string) error {
	return conflictErr("pair %q is signed out of iCloud; sign in first", name)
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
func (b *daemonBackend) SignOut(ctx context.Context, name string) (api.Pair, error) {
	d, err := b.lookup(name)
	if err != nil {
		return api.Pair{}, err
	}
	if b.onb == nil {
		return api.Pair{}, fmt.Errorf("%w: this daemon cannot sign out", api.ErrUnavailable)
	}
	if !d.pair.OwnRemote || d.pair.Provider != "icloud" {
		return api.Pair{}, conflictErr("%s", advancedLoginRefusal(d.pair))
	}
	if d.isSignedOut() {
		return b.pair(d), nil
	}
	d.signingOut.Store(true) // no new check or first sync can start from here on
	defer d.signingOut.Store(false)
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
	b.onb.log.Info("signed out of iCloud", "pair", name)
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
	d.sw.st.SignedOut, d.sw.st.Paused = true, true
	d.sw.st.SignedOutID, d.sw.st.LoginID = "", ""
	if id != "" {
		d.sw.st.SignedOutID = appleIDHash(id)
	}
	if err := d.sw.write(d.s.Status()); err != nil {
		return fmt.Errorf("signed out, but this could not be saved (a restart may show the old state): %w", err)
	}
	return nil
}

// noteLoginID keeps the hash of the Apple ID of a sign-in that starts while
// signed out. A pair that syncs as a whole cannot take another account: its
// sync records could not be reset, so that is refused before anything is written.
func (b *daemonBackend) noteLoginID(d *pairDaemon, id string) error {
	if !d.isSignedOut() {
		return nil
	}
	h := appleIDHash(id)
	d.sw.mu.Lock()
	same := d.sw.st.SignedOutID != "" && d.sw.st.SignedOutID == h
	d.sw.mu.Unlock()
	if !same {
		if st, err := (units.Store{Dir: d.workDir}).Load(); err == nil && st.Mode != units.ModeUnits {
			return badRequest("this folder pair syncs as a whole and was signed in with another Apple ID; sign in with that Apple ID again")
		}
	}
	d.sw.mu.Lock()
	defer d.sw.mu.Unlock()
	d.sw.st.LoginID = h
	_ = d.sw.write(d.s.Status())
	return nil
}

// finishSignIn runs when a sign-in finished for a signed-out pair. The same
// Apple ID resumes syncing. Another one first moves the sync records of every
// switched-on folder aside (see units.ResetForNewAccount) and switches those
// folders off, then queues a new background check for each: nothing is
// deleted, and nothing syncs with the old listings.
func (b *daemonBackend) finishSignIn(d *pairDaemon) error {
	d.sw.mu.Lock()
	same := d.sw.st.LoginID != "" && d.sw.st.LoginID == d.sw.st.SignedOutID
	d.sw.mu.Unlock()
	var was []string
	if !same {
		var rerr error
		err := d.s.RunIdle(b.onb.ctx, func() error { was, rerr = units.ResetForNewAccount(d.workDir); return rerr })
		if err == nil {
			err = rerr
		}
		if err != nil {
			return fmt.Errorf("signed in, but the folders could not be reset for the new Apple ID, so syncing stays stopped: %w", err)
		}
		d.dirs.bump()
		if d.homes != nil && d.hw != nil {
			d.homesChanged()
		}
	}
	d.sw.mu.Lock()
	d.sw.st.SignedOut, d.sw.st.Paused = false, false
	d.sw.signOutNote = ""
	d.sw.st.SignedOutID, d.sw.st.LoginID = "", ""
	d.sw.st.AuthOKAt = time.Now()
	_ = d.sw.write(d.s.Status()) // logs its own failure
	d.sw.mu.Unlock()
	d.s.Resume()
	if d.pair.HomeMode {
		for _, key := range was {
			if _, pr, m, _, err := b.foldersTarget(d.pair.Name); err == nil {
				err = b.queueCheck(b.onb.ctx, d, pr, m, key, api.CheckRequest{})
				if err != nil {
					b.onb.log.Warn("cannot queue the new check", "pair", d.pair.Name, "folder", key, "error", err.Error())
				}
			}
		}
	}
	b.publishState(d)
	return nil
}
