package main

// Sign-in and keyring errors of cloud calls outside a sync (FR-44). Nothing
// here touches a file on either side.

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/api"
	"github.com/ArkanArsalan/CloudFerry/internal/config"
	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/rclonecmd"
	"github.com/ArkanArsalan/CloudFerry/internal/engine/units"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

const (
	signInThenCheck = "Sign in again, then check again"
	unlockThenCheck = "Unlock your keyring, then check again"

	unfinishedSignInReason = "The sign-in did not finish. Sign in again; nothing syncs until then."

	authRequiredText  = "the cloud wants you to sign in again. Nothing was changed."
	keyMissingText    = "CloudFerry's saved sign-in can no longer be opened because its key was removed from your keyring; sign in again. Nothing was changed."
	keyringLockedText = "your keyring is locked: unlock it (log in to the desktop session or unlock the Secret Service), then try again. Nothing was changed."
)

// authFail is why the pair needs a new sign-in although no sync said so.
type authFail struct {
	outcome engine.Outcome // AuthRequired or KeyMissing
	reason  string
}

// canSignIn reports whether the app can sign this pair in itself.
func canSignIn(p config.Pair) bool {
	pr, ok := provider.Get(p.Provider)
	return p.OwnRemote && ok && pr.AuthFlow() != ""
}

// cloudName is the provider's name inside a sentence ("iCloud", "OneDrive").
func cloudName(providerName string) string {
	if pr, ok := provider.Get(providerName); ok {
		return strings.TrimSuffix(pr.Label(), " Drive")
	}
	return "the cloud"
}

func signedOutText(providerName string) string {
	return "Signed out of " + cloudName(providerName) + ". Your files are still here."
}

// authFailureOf returns the sign-in or key failure in err (also in a failed
// first link), or nil.
func authFailureOf(err error) *engine.AuthError {
	var ae *engine.AuthError
	if errors.As(err, &ae) {
		return ae
	}
	var le *units.LinkError
	if errors.As(err, &le) && le.Err == nil {
		return engine.AuthFailure(le.Result.Outcome, le.Error())
	}
	return nil
}

// flagAuth puts the pair in auth-required and notifies once. A locked keyring
// sets no flag: unlocking is enough.
func (b *daemonBackend) flagAuth(d *pairDaemon, o engine.Outcome) {
	if o == engine.KeyUnavailable || d.sw == nil {
		return
	}
	f := &authFail{outcome: o, reason: rclonecmd.AuthRequiredMessage}
	if o == engine.KeyMissing {
		f.reason = rclonecmd.KeyMissingMessage
	}
	d.sw.mu.Lock()
	old := d.sw.authFail
	d.sw.authFail = f
	d.sw.mu.Unlock()
	if old != nil && old.outcome == o {
		return
	}
	d.dirs.bump() // a cached listing must not look like a working sign-in
	st := d.s.Status()
	st.State, st.Outcome, st.Reason = syncer.StateAuthRequired, o.String(), f.reason
	d.sw.rules.onStatus(d.pair.Name, st)
	b.publishState(d)
}

// signInWorks drops the flag after a cloud call worked and tells the app.
func (b *daemonBackend) signInWorks(d *pairDaemon) {
	if d.clearAuthFail() {
		b.publishState(d)
	}
}

// clearAuthFail drops the flag: the sign-in was seen to work. It reports
// whether there was one.
func (d *pairDaemon) clearAuthFail() bool {
	if d.sw == nil {
		return false
	}
	d.sw.mu.Lock()
	was := d.sw.authFail
	d.sw.authFail = nil
	d.sw.mu.Unlock()
	if was != nil {
		d.sw.rules.onStatus(d.pair.Name, d.s.Status()) // a later failure notifies again
	}
	return was != nil
}

// signInError turns a sign-in or key failure of a cloud call into its API
// error and flags the pair; any other error is returned unchanged.
func (b *daemonBackend) signInError(d *pairDaemon, err error) error {
	ae := authFailureOf(err)
	if ae == nil {
		return err
	}
	b.flagAuth(d, ae.Outcome)
	var le *units.LinkError
	if errors.As(err, &le) && len(le.Result.LocalRenamed) > 0 {
		return err // something did change: the message says what
	}
	switch ae.Outcome {
	case engine.KeyUnavailable:
		return fmt.Errorf("%w: %s", api.ErrKeyringLocked, keyringLockedText)
	case engine.KeyMissing:
		return fmt.Errorf("%w: %s", api.ErrAuthRequired, keyMissingText)
	}
	return fmt.Errorf("%w: %s", api.ErrAuthRequired, authRequiredText)
}

// signInResult applies signInError to the error a backend method returns.
func (b *daemonBackend) signInResult(name string, err *error) {
	if *err == nil {
		return
	}
	if d := b.find(name); d != nil {
		*err = b.signInError(d, *err)
	}
}

// stopForSignIn flags the pair and drops the checks and first syncs that still
// wait: they would fail the same way. It returns their note. Folders that are
// on stay on.
func (b *daemonBackend) stopForSignIn(d *pairDaemon, ae *engine.AuthError) string {
	note := signInThenCheck
	if ae.Outcome == engine.KeyUnavailable {
		note = unlockThenCheck
	}
	for _, j := range d.checks.dropQueued(note) {
		if j.key != "" && !j.existed {
			j.m.AbandonCheck(j.key)
		}
	}
	d.links.dropQueued(note)
	b.flagAuth(d, ae.Outcome)
	return note
}

// dropQueued removes the checks that have not started and returns them.
func (q *checkQueue) dropQueued(note string) (dropped []*checkJob) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, j := range q.jobs {
		if j.state == checkQueued {
			dropped = append(dropped, j)
		}
	}
	for _, j := range dropped {
		q.removeLocked(j)
		q.setNoteLocked(j.key, note)
		j.cancel()
	}
	return dropped
}

// dropQueued removes the first syncs the worker has not taken.
func (q *linkQueue) dropQueued(note string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.jobs[:0:0]
	for _, j := range q.jobs {
		if j.taken {
			kept = append(kept, j)
			continue
		}
		q.setNoteLocked(j.key, note)
		delete(q.tokens, j.key)
		delete(q.quick, j.key)
		j.cancel()
	}
	q.jobs = kept
}
