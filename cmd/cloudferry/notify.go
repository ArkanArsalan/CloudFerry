package main

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/provider"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

// Notification timing (FR-21, FR-22).
const (
	notifyInterval = 10 * time.Minute   // at most one notification per pair per kind
	offlineAfter   = 30 * time.Minute   // backoff/offline this long is "persistent"
	authWarnLead   = 5 * 24 * time.Hour // warn this long before a session ends
	authWarnEvery  = 24 * time.Hour
)

// asyncNotifier shows notifications without blocking the caller.
type asyncNotifier struct {
	n   platform.Notifier
	log *slog.Logger
}

func (a asyncNotifier) Notify(title, body string, u platform.Urgency) error {
	go func() {
		if err := a.n.Notify(title, body, u); err != nil {
			a.log.Debug("cannot show a desktop notification", "error", err.Error())
		}
	}()
	return nil
}

// notifyRules decides when the daemon notifies the user. It never notifies
// for a routine successful sync. Safe for concurrent use; a nil *notifyRules
// does nothing (notifications switched off).
type notifyRules struct {
	n   platform.Notifier
	now func() time.Time
	// ownConfig: signing in again is done in the app (CloudFerry's own rclone config).
	ownConfig bool

	mu    sync.Mutex
	sent  map[string]time.Time // pair|kind -> last time sent
	kind  map[string]string    // pair -> kind of the last notable state ("" = none)
	since map[string]time.Time // pair -> start of the current backoff/offline stretch
	told  map[string]bool      // pair -> offline notification already sent for this stretch
}

func newNotifyRules(n platform.Notifier, now func() time.Time) *notifyRules {
	return &notifyRules{n: n, now: now, sent: map[string]time.Time{}, kind: map[string]string{},
		since: map[string]time.Time{}, told: map[string]bool{}}
}

// send shows the notification unless the same pair and kind was shown less
// than every ago.
func (r *notifyRules) send(pair, kind string, every time.Duration, title, body string, u platform.Urgency) {
	r.mu.Lock()
	key := pair + "|" + kind
	now := r.now()
	if last, ok := r.sent[key]; ok && now.Sub(last) < every {
		r.mu.Unlock()
		return
	}
	r.sent[key] = now
	r.mu.Unlock()
	_ = r.n.Notify(title, body, u)
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}

// onStatus handles a pair state: it notifies when the pair enters a state
// the user must know about, and when it has been offline for too long.
func (r *notifyRules) onStatus(pair string, st syncer.Status) {
	if r == nil {
		return
	}
	switch st.State {
	case syncer.StateSyncing, syncer.StatePending, syncer.StatePaused, syncer.StateUnlinked:
		return // transient or user-chosen: neither a transition nor a recovery
	}
	now := r.now()
	kind := ""
	switch st.State {
	case syncer.StateBlocked:
		kind = "blocked"
		if st.Outcome == engine.DeleteGuard.String() {
			kind = "guard"
		}
	case syncer.StateAuthRequired:
		kind = "auth"
	case syncer.StateAttention:
		kind = "folder"
	}

	r.mu.Lock()
	prev := r.kind[pair]
	r.kind[pair] = kind
	var offline bool
	switch st.State {
	case syncer.StateBackoff, syncer.StateOffline:
		if r.since[pair].IsZero() {
			r.since[pair] = now
		}
		if now.Sub(r.since[pair]) > offlineAfter && !r.told[pair] {
			r.told[pair], offline = true, true
		}
	default: // idle, blocked, auth-required, error: the stretch is over
		delete(r.since, pair)
		delete(r.told, pair)
	}
	r.mu.Unlock()

	switch {
	case offline:
		r.send(pair, "offline", notifyInterval, "CloudFerry: "+pair+" is not syncing",
			fmt.Sprintf("Pair %s could not sync for more than 30 minutes (%s). Your files are safe; syncing continues to retry.", pair, clip(st.Reason, 150)),
			platform.UrgencyNormal)
	case kind != "" && kind != prev:
		switch kind {
		case "guard":
			r.send(pair, kind, notifyInterval, "CloudFerry: sync stopped to protect your files",
				fmt.Sprintf("Pair %s would delete %d file(s). Nothing was deleted. If that is intended, run `cloudferry sync --confirm-deletes %s`.", pair, len(st.WouldDelete), pair),
				platform.UrgencyCritical)
		case "auth":
			body := fmt.Sprintf("Pair %s needs you to sign in to the cloud again. Syncing is stopped; nothing was deleted. See `cloudferry status %s`.", pair, pair)
			if r.ownConfig {
				body = fmt.Sprintf("Pair %s needs you to sign in to the cloud again. Syncing is stopped; nothing was deleted. Open CloudFerry to sign in again.", pair)
			}
			r.send(pair, kind, notifyInterval, "CloudFerry: sign in again", body,
				platform.UrgencyCritical)
		case "folder":
			after := " The other folders keep syncing; nothing was deleted."
			// A same-name stop comes after a run that may have applied deletes.
			if slices.ContainsFunc(st.Blocked, func(u engine.BlockedUnit) bool { return u.Outcome == engine.DuplicateNames }) {
				after = " The other folders keep syncing."
			}
			r.send(pair, kind, notifyInterval, "CloudFerry: a folder of "+pair+" needs you", clip(st.Reason, 200)+after, platform.UrgencyNormal)
		default:
			r.send(pair, kind, notifyInterval, "CloudFerry: "+pair+" is blocked",
				fmt.Sprintf("Pair %s stopped syncing: %s", pair, clip(st.Reason, 200)),
				platform.UrgencyNormal)
		}
	}
}

// onEvent handles the syncer's events; only a conflict notifies.
func (r *notifyRules) onEvent(pair, kind string, data any) {
	if r == nil || kind != "conflict" {
		return
	}
	if t, ok := data.(engine.Transfer); ok {
		r.send(pair, "conflict", notifyInterval, "CloudFerry: conflict in "+pair,
			fmt.Sprintf("%s was changed on both sides. Both versions were kept.", t.Path), platform.UrgencyNormal)
	}
}

// onNameClash tells the user about two names rclone cannot tell apart.
func (r *notifyRules) onNameClash(pair, dir, name, msg string) {
	if r == nil {
		return
	}
	r.send(pair, "nameclash|"+dir+"|"+name, 24*time.Hour, "CloudFerry: two files look the same in "+pair, msg, platform.UrgencyNormal)
}

// authExpiring reports whether a sign-in of this provider is about to end.
func authExpiring(providerName string, authOK, now time.Time) (provider.Provider, bool) {
	p, ok := provider.Get(providerName)
	if !ok || p.SessionMaxAge() == 0 || authOK.IsZero() {
		return nil, false
	}
	return p, now.Sub(authOK) > p.SessionMaxAge()-authWarnLead
}

// checkAuthAge warns once a day when a sign-in with a fixed lifetime is about
// to end (FR-22b). authOK is zero if unknown: then there is no warning.
func (r *notifyRules) checkAuthAge(pair, providerName string, authOK time.Time, st syncer.Status) {
	if r == nil || st.State == syncer.StateAuthRequired {
		return
	}
	if p, expiring := authExpiring(providerName, authOK, r.now()); expiring {
		name := strings.TrimSuffix(p.Label(), " Drive")
		body := fmt.Sprintf("Your %s sign-in for %s may expire in a few days. Run `cloudferry login %s` to renew it.", name, pair, pair)
		if r.ownConfig {
			body = fmt.Sprintf("Your %s sign-in for %s may expire in a few days. Open CloudFerry to sign in again.", name, pair)
		}
		r.send(pair, "authwarn", authWarnEvery, "CloudFerry: sign-in expires soon", body, platform.UrgencyNormal)
	}
}

// The three notifications of a folder's first sync (D-049 e): the check is
// done and needs the user's Start, the first sync finished, or it stopped with
// an error. Nothing is shown for any other step. Plain words only.

const stepNotifyEvery = time.Minute

func notifyName(key string) string {
	if key == "" {
		return "Home files"
	}
	return key
}

// onCheckDone tells the user that a check waits for the Start; reason says
// why it was not started by itself ("" if auto-start is off).
func (r *notifyRules) onCheckDone(pair, key, reason string) {
	if r == nil {
		return
	}
	n := notifyName(key)
	body := n + " checked: review and press Start."
	if reason != "" {
		body = n + " checked (" + reason + "): review and press Start."
	}
	r.send(pair, "checked|"+key, stepNotifyEvery, "CloudFerry: "+n+" checked", body, platform.UrgencyNormal)
}

// onAutoStarted tells the user that a clean check started the first sync by itself (D-052).
func (r *notifyRules) onAutoStarted(pair, key string) {
	if r == nil {
		return
	}
	n := notifyName(key)
	r.send(pair, "checked|"+key, stepNotifyEvery, "CloudFerry: "+n+" is syncing", n+" is syncing (checked, nothing to decide).", platform.UrgencyNormal)
}

// onFirstSyncDone tells the user that the first sync of a folder finished.
func (r *notifyRules) onFirstSyncDone(pair, key string) {
	if r == nil {
		return
	}
	n := notifyName(key)
	r.send(pair, "synced|"+key, stepNotifyEvery, "CloudFerry: "+n+" is synced", n+" is synced.", platform.UrgencyNormal)
}

// onStopped tells the user that a check or first sync stopped with an error.
func (r *notifyRules) onStopped(pair, key, reason string) {
	if r == nil {
		return
	}
	n := notifyName(key)
	r.send(pair, "stopped|"+key, stepNotifyEvery, "CloudFerry: "+n+" stopped",
		fmt.Sprintf("%s stopped: %s. Nothing was deleted.", n, plainReason(reason)), platform.UrgencyNormal)
}

var plainWords = strings.NewReplacer("rclonecmd: ", "", "rclone", "the sync tool", "Rclone", "The sync tool", "bisync", "sync")

// plainReason is a short reason without internal words.
func plainReason(s string) string {
	s = strings.TrimRight(clip(plainWords.Replace(s), 120), ". ")
	return strings.ReplaceAll(s, "\n", " ")
}
