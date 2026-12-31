package engine

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Engine moves bytes between a local folder and a cloud folder. Nothing that
// calls it sees an engine-specific flag, exit code or log line.
type Engine interface {
	// Sync runs one two-way sync. It returns an error only when the engine
	// could not run at all or the request is invalid; every run that started
	// returns a Result.
	Sync(ctx context.Context, req Request) (Result, error)
	// PreviewLink is the read-only first step of linking a pair (FR-10).
	PreviewLink(ctx context.Context, req LinkRequest) (Preview, error)
	// ApplyLink performs the first link described by a Preview.
	ApplyLink(ctx context.Context, req LinkRequest, p Preview) (Result, error)
	// RepairListings repairs interrupted-run state in workDir (D-026). The
	// caller holds the pair lock and checks RepairSupported first.
	RepairListings(workDir string) error
	// RepairSupported reports whether RepairListings is allowed for the engine in use.
	RepairSupported(ctx context.Context) bool
	// Version is the engine's version string.
	Version(ctx context.Context) (string, error)
	// ConfigFile is the engine configuration file in use.
	ConfigFile(ctx context.Context) (string, error)
}

// ErrInnerMount is returned (wrapped, see InnerMountError) when a mount point
// lies inside the local folder. The syncer blocks the pair.
var ErrInnerMount = errors.New("rclonecmd: mount point inside the sync folder")

// InnerMountError lists the offending mount points; errors.Is(err, ErrInnerMount) holds.
type InnerMountError struct {
	Mounts []string
	// Later are those of Mounts that are shortcuts of Windows which the first
	// sync of the folder did not leave out.
	Later []string
}

func (e *InnerMountError) Error() string {
	s := ErrInnerMount.Error() + ": " + strings.Join(e.Mounts, ", ")
	if len(e.Later) > 0 {
		s += " (" + LaterShortcuts(e.Later, remedyEither) + ")"
	}
	return s
}
func (e *InnerMountError) Unwrap() error { return ErrInnerMount }

// ErrAuth and ErrKeyLocked classify an AuthError: only a new sign-in helps, or
// the keyring must be unlocked. Test with errors.Is.
var (
	ErrAuth      = errors.New("engine: sign in needed")
	ErrKeyLocked = errors.New("engine: keyring locked")
)

// AuthError is a call that failed because of the sign-in or the config key.
// Outcome is AuthRequired, KeyMissing or KeyUnavailable.
type AuthError struct {
	Outcome Outcome
	Msg     string
}

func (e *AuthError) Error() string { return e.Msg }

// Is makes errors.Is work with ErrAuth and ErrKeyLocked.
func (e *AuthError) Is(target error) bool {
	if e.Outcome == KeyUnavailable {
		return target == ErrKeyLocked
	}
	return target == ErrAuth
}

// AuthFailure returns the AuthError for o, or nil if o is not a sign-in or key outcome.
func AuthFailure(o Outcome, msg string) *AuthError {
	switch o {
	case AuthRequired, KeyMissing, KeyUnavailable:
		return &AuthError{Outcome: o, Msg: msg}
	}
	return nil
}

// ErrCannotRun marks a permanent failure: the request is invalid or the
// engine cannot be started at all (missing binary, no permission). Retrying
// cannot help; the syncer blocks the pair. Test with errors.Is.
var ErrCannotRun = errors.New("rclonecmd: cannot run rclone")

// ErrAlreadyLinked: the work dir already holds sync state. v0.1 supports the
// first link only (D-030).
var ErrAlreadyLinked = errors.New("rclonecmd: pair already has bisync state; only a first link is supported")

// ErrPreviewStale: the differences changed since the preview was made.
var ErrPreviewStale = errors.New("rclonecmd: the folders changed since the preview; preview again")

// Request describes one sync run. There is deliberately NO resync/link
// field (invariant I1): this type cannot express a resync.
type Request struct {
	Local            string // absolute local folder
	Dest             string // "remote:path" as one argument, or an absolute local path (tests)
	WorkDir          string // engine state dir; created 0700 if missing
	TrashRoot        string // the engine creates a unique run dir inside
	FiltersFile      string // must already exist
	MaxDeletePercent int    // 1..99
	// ForceDeletes lets one run past the delete guard (invariant I4). Only an
	// explicit, user-confirmed action may set it.
	ForceDeletes bool
	// UserStarted marks a run the user asked for ("Sync now"). In folder mode
	// only such a run retries a unit the guard or an access check stopped;
	// automatic runs skip it. It is NOT a resync and changes nothing else.
	UserStarted bool
	// Only narrows a run in folder (units) mode to the top-level folders that
	// contain local changes (D-041): folder names, "" for the files directly
	// in the pair root. Empty means a full cycle: every unit. The units engine
	// honours it only when ForceDeletes is false; whole mode and the rclone
	// runner ignore it. It cannot express a resync or a link.
	Only []string
	// TopLevelOnly (D-048) marks the root unit of a home mode pair: Local is the
	// user's home folder, and the filters file excludes every folder and every
	// hidden entry, so only the visible files directly in Local are ever read.
	// The runner then allows mount points and the trash inside Local (they are
	// hidden and excluded), which it refuses for any other unit.
	TopLevelOnly bool
	// KeepBoth (config conflicts = "keep-both") keeps both versions of a file
	// changed on both sides, side by side. Left false, the newer version wins
	// and the older one is moved to the trash (D-051; invariant I8).
	KeepBoth   bool
	OnProgress func(Progress)
}

// MaxErrorPaths caps Result.ErrorPaths.
const MaxErrorPaths = 1000

// Result is the typed result of a run that started.
type Result struct {
	Outcome                  Outcome
	ExitCode                 int // -1 when killed by a signal
	Message                  string
	Copied, Deleted, Renamed int
	Conflicts                []string
	Skipped                  []string
	WouldDelete              []string // DeleteGuard only: files the run would have deleted (best effort, max 50)
	Errors                   []string
	// ErrorPaths are the pair-relative files that rclone's error lines name
	// (the JSON log's object field), clean and de-duplicated, max MaxErrorPaths.
	ErrorPaths []string
	// Blocked is set with Outcome PartlyBlocked: the units that need the user
	// (the others finished OK).
	Blocked []BlockedUnit
	// Recheck: what stopped the run can be put right on either side, so an
	// automatic run looks again (names that Windows cannot keep apart).
	Recheck       bool
	InUse         bool       // a file that another program holds open stopped the run; Message says which
	LocalRenamed  []string   // "old -> new" local files renamed by ApplyLink, in order
	LinkStateKept string     // ApplyLink failure only: dir the incomplete state files were moved to
	TrashDir      string     // the run's trash dir (removed again if it stayed empty)
	Transfers     []Transfer // per-file changes, best effort, at most MaxTransfers
	// Log is rclone's log of a run that did not end OK (progress lines left
	// out, the last MaxLogLines kept), so a failure can be diagnosed later.
	Log      []string
	Duration time.Duration
}

// MaxLogLines caps Result.Log.
const MaxLogLines = 1000

// FailedLogName is the file in a failed-* dir that holds rclone's log of the failed first link.
const FailedLogName = "rclone.log"

// Reason is a short version of what rclone said went wrong: its first error
// lines (the "critical error" line first), without the generic "Bisync
// aborted" line. Empty when rclone logged no error.
func (r Result) Reason() string {
	var crit, other []string
	for _, e := range r.Errors {
		low := strings.ToLower(e)
		switch {
		case strings.Contains(low, "bisync aborted"):
		case strings.Contains(low, "critical error"):
			crit = append(crit, e)
		default:
			other = append(other, e)
		}
	}
	all := append(crit, other...)
	if len(all) > 3 {
		all = all[:3]
	}
	out := strings.Join(all, " | ")
	if rs := []rune(out); len(rs) > 400 {
		out = string(rs[:400]) + "..."
	}
	return out
}

// BlockedUnit is a folder unit stopped by the delete guard, a failed access
// check or two items with one name. Folder is "" for the top folder's own files.
type BlockedUnit struct {
	Folder  string
	Outcome Outcome // DeleteGuard, AccessCheckFailed or DuplicateNames
	Reason  string
}

// MaxTransfers caps Result.Transfers per run.
const MaxTransfers = 1000

// Transfer ops.
const (
	OpUpload       = "upload"
	OpDownload     = "download"
	OpDeleteLocal  = "delete-local"
	OpDeleteRemote = "delete-remote"
	OpConflict     = "conflict"
	// OpReplaced: a file changed on both sides and the newer version replaced
	// the older one (D-051). Path is the file; Winner says which side was newer;
	// the older version is in the trash.
	OpReplaced = "replaced"
)

// Sides, for Transfer.Winner and Replace.Newer.
const (
	SideLocal = "local" // this computer
	SideCloud = "cloud"
)

// Transfer is one file change of a run. Path is relative to the sync folder,
// with slashes. For OpConflict, Path is the original file and Copy the
// conflict copy that was created next to it (also relative).
type Transfer struct {
	Op   string
	Path string
	Copy string
	// Winner is SideLocal or SideCloud: the side whose version won a conflict
	// (OpReplaced; also set on an OpConflict whose winner rclone knew but whose
	// loser could not be moved to the trash). "" for a tie.
	Winner string
}

// Progress is a best-effort snapshot of a running sync.
type Progress struct {
	Bytes, TotalBytes         int64
	Transfers, TotalTransfers int
	CurrentFile               string
}

// LinkRequest has the same meaning and validation as Request (no delete guard
// or force fields: a link deletes nothing).
type LinkRequest struct {
	Local, Dest, WorkDir, TrashRoot, FiltersFile string
	TopLevelOnly                                 bool // see Request.TopLevelOnly
	KeepBoth                                     bool // see Request.KeepBoth; the preview and the apply must use the same setting
	// OnProgress, if set, gets rclone's progress during ApplyLink (the stats
	// of the resync); the preview and the comparison do not report any.
	OnProgress func(Progress)
	// Quick makes the comparison look at size and modification time only (no
	// content, no downloads; D-049 d). Preview and apply must use the same
	// setting: the token depends on it.
	Quick bool
	// OnCheck, if set, gets the live counts of the comparison (it must be
	// cheap and safe to call from another goroutine).
	OnCheck func(CheckProgress)
}

// CheckProgress is the live count of a comparison. Total is -1 while the
// files are still being listed.
type CheckProgress struct {
	Checked, Total int
	File           string
}

// Preview is the read-only picture of what a first link will do (FR-10).
type Preview struct {
	OnlyLocal     []string          // will be uploaded
	OnlyRemote    []string          // will be downloaded
	Differ        []string          // on both sides with different content and no usable newer side (equal or unreadable times, or keep-both): local copy renamed, both kept
	Replaced      []Replace         // on both sides with different content: the newer version wins, the older goes to the trash (D-051)
	Same          int               // identical on both sides
	LocalRenames  map[string]string // original local path -> new free name (D-030)
	SizeOnly      bool              // no common hash even with --download
	CreatedRemote bool              // the cloud folder did not exist and was created
	Token         string            // fingerprint of the lists and renames
}

// Replace is one file of Preview.Replaced. Newer is SideLocal or SideCloud.
type Replace struct {
	Path  string
	Newer string
}

// Outcome is the classified result of one run.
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
	// KeyUnavailable: CloudFerry's own rclone config is encrypted and rclone
	// could not get its key (keyring locked, secret service gone, key changed).
	// rclone could not even read the config, so nothing ran and nothing was
	// deleted; it is not an empty cloud. It clears when the keyring is unlocked.
	KeyUnavailable
	// PartlyBlocked is a folder-mode result: some units finished OK and the
	// rest (Result.Blocked) are stopped by the delete guard or a missing
	// folder. Nothing else went wrong.
	PartlyBlocked
	// KeyMissing: the keyring works but the key of CloudFerry's own rclone
	// config is gone (checked with a probe, see rclonecmd.CheckKey). Only a new
	// sign-in helps; nothing ran and nothing was deleted.
	KeyMissing
	// DuplicateNames: a folder holds two items with the same name (Google
	// Drive allows that) and rclone acts on only one of them. The folder stops
	// until the user renames one; what the run did before stays done.
	DuplicateNames
)

var outcomeNames = [...]string{"OK", "Retryable", "Offline", "AuthRequired", "DeleteGuard",
	"LockHeld", "AccessCheckFailed", "NotLinked", "NeedsRepair", "NeedsRelink", "Fatal", "KeyUnavailable", "PartlyBlocked", "KeyMissing", "DuplicateNames"}

func (o Outcome) String() string {
	if o >= 0 && int(o) < len(outcomeNames) {
		return outcomeNames[o]
	}
	return "Unknown"
}
