package rclonecmd

import (
	"strings"
)

// Outcome is the classified result of one bisync run.
type Outcome int

const (
	OK Outcome = iota
	Retryable
	Offline
	AuthRequired
	DeleteGuard
	LockHeld
	AccessCheckFailed
	NotLinked
	NeedsRepair
	NeedsRelink
	Fatal
)

var outcomeNames = [...]string{"OK", "Retryable", "Offline", "AuthRequired", "DeleteGuard",
	"LockHeld", "AccessCheckFailed", "NotLinked", "NeedsRepair", "NeedsRelink", "Fatal"}

func (o Outcome) String() string {
	if o >= 0 && int(o) < len(outcomeNames) {
		return outcomeNames[o]
	}
	return "Unknown"
}

type sigKind int

const (
	sigDeleteGuard sigKind = iota
	sigLock
	sigNoListings
	sigAccess
	sigRelink
	sigRepair
	sigOffline
	sigAuth
	sigListingErr
	sigInterrupted
	sigCritical
	numSignals
)

// pattern is one log-text signal. text is lower case and matched as a
// substring of the lower-cased message with ANSI codes removed. skipInfo
// ignores info-level lines; except drops lines that also contain that text.
type pattern struct {
	sig      sigKind
	text     string
	skipInfo bool
	except   string
}

// patterns is the single table of log texts (docs/spikes/bisync.md section 3).
// The Offline and Auth rows are UNVERIFIED guesses: they cannot be produced
// with local directories and must be confirmed in the milestone test on a
// real account.
var patterns = []pattern{
	{sig: sigDeleteGuard, text: "too many deletes"},
	{sig: sigDeleteGuard, text: "safety abort"},
	{sig: sigLock, text: "prior lock file found"},
	{sig: sigNoListings, text: "cannot find prior path1 or path2 listings"},
	{sig: sigAccess, text: "access test failed"},
	{sig: sigAccess, text: "failed to find any files named"},
	{sig: sigAccess, text: "check file check failed"},
	{sig: sigAccess, text: "empty current path"},
	{sig: sigAccess, text: "directory not found"},
	{sig: sigRelink, text: "filters file has changed"},
	{sig: sigRelink, text: "filters file md5 hash not found"},
	{sig: sigRelink, text: "out of sync, run --resync"},
	{sig: sigRelink, text: "file name too long"},
	{sig: sigRepair, text: "must run --resync to recover"},
	{sig: sigListingErr, text: "errors while building listings"},
	{sig: sigInterrupted, text: "signal received"},
	{sig: sigInterrupted, text: "attempting to gracefully shutdown"},
	{sig: sigCritical, text: "bisync critical error", except: "cannot find prior"},
	{sig: sigCritical, text: "failed to copy"},
	// UNVERIFIED (offline):
	{sig: sigOffline, text: "no such host", skipInfo: true},
	{sig: sigOffline, text: "dial tcp", skipInfo: true},
	{sig: sigOffline, text: "network is unreachable", skipInfo: true},
	{sig: sigOffline, text: "connection refused", skipInfo: true},
	{sig: sigOffline, text: "i/o timeout", skipInfo: true},
	{sig: sigOffline, text: "tls handshake timeout", skipInfo: true},
	{sig: sigOffline, text: "connection reset", skipInfo: true},
	{sig: sigOffline, text: "unexpected eof", skipInfo: true},
	{sig: sigOffline, text: "temporary failure in name resolution", skipInfo: true},
	{sig: sigOffline, text: "context deadline exceeded", skipInfo: true},
	{sig: sigOffline, text: "status code 500", skipInfo: true},
	{sig: sigOffline, text: "status code 502", skipInfo: true},
	{sig: sigOffline, text: "status code 503", skipInfo: true},
	{sig: sigOffline, text: "status code 504", skipInfo: true},
	{sig: sigOffline, text: "500 internal server error", skipInfo: true},
	{sig: sigOffline, text: "502 bad gateway", skipInfo: true},
	{sig: sigOffline, text: "503 service unavailable", skipInfo: true},
	{sig: sigOffline, text: "504 gateway timeout", skipInfo: true},
	// UNVERIFIED (auth). Bare "401" is too loose for free text, so HTTP forms are used.
	{sig: sigAuth, text: "invalid session token", skipInfo: true},
	{sig: sigAuth, text: "401 unauthorized", skipInfo: true},
	{sig: sigAuth, text: "status code 401", skipInfo: true},
	{sig: sigAuth, text: "error 401", skipInfo: true},
	{sig: sigAuth, text: "trust token", skipInfo: true},
	{sig: sigAuth, text: "authentication failed", skipInfo: true},
	{sig: sigAuth, text: "failed to authenticate", skipInfo: true},
	{sig: sigAuth, text: "two-factor", skipInfo: true},
}

// classify decides the outcome from the exit code, whether this runner
// interrupted the process, and the log signals (D-024 item 4). Priority is
// the order of the checks below.
//
// An interruption never hides a specific outcome (delete guard, access check,
// relink, not linked, lock): it only replaces an otherwise Fatal result.
func classify(exit int, interrupted bool, st *logState) (Outcome, string) {
	out, msg := classifyLog(exit, st)
	if out == Fatal && (interrupted || exit == -1 || exit == 130 || exit == 143 || exit == 137 ||
		st.first[sigInterrupted] > 0) {
		return Retryable, "sync was interrupted; it will be retried"
	}
	return out, msg
}

func classifyLog(exit int, st *logState) (Outcome, string) {
	seen := func(s sigKind) bool { return st.first[s] > 0 }
	switch {
	case exit == 0:
		return OK, "sync completed"
	case seen(sigDeleteGuard):
		return DeleteGuard, "too many deletes: sync stopped, nothing was deleted"
	case seen(sigLock):
		return LockHeld, "another bisync holds the lock file for this pair"
	case seen(sigAccess):
		return AccessCheckFailed, "access check failed or a side is empty or missing: nothing was deleted"
	case seen(sigRelink):
		return NeedsRelink, "bisync state no longer matches (filters changed, out of sync or path too long): re-link needed"
	case seen(sigNoListings) && !(seen(sigCritical) && st.first[sigCritical] < st.first[sigNoListings]):
		return NotLinked, "no previous listings: the pair is not linked"
	case seen(sigOffline):
		return Offline, "the cloud is not reachable"
	case seen(sigAuth):
		return AuthRequired, "authentication with the cloud failed: sign in again"
	case seen(sigRepair) || seen(sigNoListings):
		return NeedsRepair, "bisync needs repair after an error (must run --resync to recover)"
	case seen(sigListingErr):
		return Retryable, "errors while building listings; will retry"
	}
	msg := "rclone failed with exit code " + itoa(exit)
	last := st.lastErrs
	if len(last) == 0 {
		last = st.lastPlain
	}
	if len(last) > 0 {
		msg += ": " + strings.Join(last, " | ")
	}
	return Fatal, msg
}
