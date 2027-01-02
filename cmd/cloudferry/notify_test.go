package main

import (
	"sync"
	"testing"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/platform"
	"github.com/ArkanArsalan/CloudFerry/internal/syncer"
)

type fakeNotifier struct {
	mu   sync.Mutex
	sent []string // titles
	err  error
}

func (f *fakeNotifier) Notify(title, body string, _ platform.Urgency) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, title+" | "+body)
	return f.err
}

func (f *fakeNotifier) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.sent) }

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newRules() (*notifyRules, *fakeNotifier, *clock) {
	f, c := &fakeNotifier{}, &clock{time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)}
	return newNotifyRules(f, c.now), f, c
}

// Test 1b: the rate limiter.
func TestNotifyRateLimit(t *testing.T) {
	r, f, c := newRules()
	conflict := func() { r.onEvent("p", "conflict", engine.Transfer{Path: "a.txt"}) }
	conflict()
	c.add(9 * time.Minute)
	conflict() // same pair and kind within 10 minutes: dropped
	if f.count() != 1 {
		t.Fatalf("second identical notification was not dropped: %d", f.count())
	}
	r.send("p", "other", notifyInterval, "t", "b", platform.UrgencyLow) // a different kind goes out
	r.onEvent("q", "conflict", engine.Transfer{Path: "a.txt"})          // a different pair goes out
	if f.count() != 3 {
		t.Fatalf("different kind or pair was dropped: %d", f.count())
	}
	c.add(2 * time.Minute)
	conflict() // 11 minutes after the first
	if f.count() != 4 {
		t.Fatalf("notification after the interval was dropped: %d", f.count())
	}
}

// Test 2: the daemon's notification rules.
func TestNotifyRules(t *testing.T) {
	r, f, c := newRules()
	st := func(s syncer.State, outcome string, wd ...string) syncer.Status {
		return syncer.Status{State: s, Outcome: outcome, WouldDelete: wd, Reason: "why"}
	}
	r.onEvent("p", "conflict", engine.Transfer{Path: "x"})
	r.onEvent("p", "transfer", engine.Transfer{Path: "y"})
	if f.count() != 1 {
		t.Fatalf("conflict: %d notifications", f.count())
	}
	// routine successful syncs: none
	for _, s := range []syncer.State{syncer.StateIdle, syncer.StateSyncing, syncer.StateIdle} {
		r.onStatus("p", st(s, "ok"))
	}
	if f.count() != 1 {
		t.Fatalf("idle/syncing notified: %d", f.count())
	}
	// guard: one, with the file count, even if reported again
	g := st(syncer.StateBlocked, engine.DeleteGuard.String(), "a", "b", "c")
	r.onStatus("p", g)
	r.onStatus("p", g)
	if f.count() != 2 || !contains(f.sent[1], "3 file(s)") {
		t.Fatalf("guard: %q", f.sent)
	}
	// backoff for 31 minutes: one, and not again until recovery
	r.onStatus("p", st(syncer.StateBackoff, "error"))
	for i := 0; i < 31; i++ {
		c.add(time.Minute)
		r.onStatus("p", st(syncer.StateBackoff, "error"))
		r.onStatus("p", st(syncer.StateSyncing, ""))
	}
	if f.count() != 3 {
		t.Fatalf("31 minutes of backoff: %d notifications, want 3 in total", f.count())
	}
	for i := 0; i < 40; i++ {
		c.add(time.Minute)
		r.onStatus("p", st(syncer.StateOffline, "offline"))
	}
	if f.count() != 3 {
		t.Fatalf("repeated before recovery: %d", f.count())
	}
	r.onStatus("p", st(syncer.StateIdle, "ok")) // recovery
	r.onStatus("p", st(syncer.StateBackoff, "error"))
	c.add(31 * time.Minute)
	r.onStatus("p", st(syncer.StateBackoff, "error"))
	if f.count() != 4 {
		t.Fatalf("after recovery: %d", f.count())
	}
	r.onStatus("p", st(syncer.StateAuthRequired, "auth"))
	if f.count() != 5 {
		t.Fatalf("auth-required: %d", f.count())
	}
	r.onStatus("q", st(syncer.StateBlocked, "access-check-failed"))
	if f.count() != 6 {
		t.Fatalf("blocked: %d", f.count())
	}
	var off *notifyRules
	off.onStatus("p", g)
	off.onEvent("p", "conflict", engine.Transfer{})
}

// Test 3a: the sign-in age warning, once a day.
func TestAuthExpiryWarning(t *testing.T) {
	r, f, c := newRules()
	ok := c.t.Add(-24 * 24 * time.Hour)
	idle := syncer.Status{State: syncer.StateIdle}
	r.checkAuthAge("p", "icloud", ok, idle)
	if f.count() != 0 {
		t.Fatal("warned at 24 days")
	}
	c.add(2 * 24 * time.Hour) // 26 days
	r.checkAuthAge("p", "icloud", ok, idle)
	r.checkAuthAge("p", "icloud", ok, idle)
	r.checkAuthAge("p", "rclone", ok, idle) // only iCloud
	if f.count() != 1 || !contains(f.sent[0], "Your iCloud sign-in for p may expire in a few days. "+onWindows("Run `cloudferry login p` to renew it.", "Open CloudFerry to see what to do.")) {
		t.Fatalf("got %q", f.sent)
	}
	c.add(23 * time.Hour)
	r.checkAuthAge("p", "icloud", ok, idle)
	if f.count() != 1 {
		t.Fatal("warned twice within a day")
	}
	c.add(2 * time.Hour)
	r.checkAuthAge("p", "icloud", ok, idle)
	if f.count() != 2 {
		t.Fatalf("no warning on the next day: %d", f.count())
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
