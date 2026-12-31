// Package api is the public client side of the CloudFerry daemon API
// (docs/API.md): the JSON types and a client for the unix socket. It uses only
// the standard library so other programs (the desktop app) can import it.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Pair states as written in Pair.State (docs/API.md).
const (
	StatePaused = "paused"
)

// Pair is one sync pair as the API shows it. JSON names are pinned by docs/API.md.
type Pair struct {
	Name        string     `json:"name"`
	Local       string     `json:"local"`
	Remote      string     `json:"remote"`
	Provider    string     `json:"provider"`
	Linked      bool       `json:"linked"`
	HomeMode    bool       `json:"home_mode,omitempty"` // the local side is the user's home folder (D-048)
	Paused      bool       `json:"paused"`
	State       string     `json:"state"`
	Reason      string     `json:"reason"`
	Outcome     string     `json:"outcome"`
	LastSync    *time.Time `json:"last_sync"`
	LastAttempt *time.Time `json:"last_attempt"`
	NextRetry   *time.Time `json:"next_retry"`
	Pending     int        `json:"pending"`
	Conflicts   []string   `json:"conflicts"`
	WouldDelete []string   `json:"would_delete"`
	Skipped     []string   `json:"skipped"`
	Unreadable  []string   `json:"unreadable"`
	WebURL      string     `json:"web_url"`
	AuthHelp    string     `json:"auth_help"`
	// AuthAgeDays is the whole days since the cloud sign-in was last confirmed; null if unknown.
	AuthAgeDays *int `json:"auth_age_days"`
	// SignedOut: the user signed out of iCloud (D-053); State is then "auth-required".
	SignedOut bool `json:"signed_out,omitempty"`
	// OwnKey: a Google Drive pair uses the user's own Google key. The key
	// itself is never returned.
	OwnKey bool `json:"own_key,omitempty"`
	// ProviderLabel is the cloud's name ("iCloud Drive", "OneDrive"); AuthFlow
	// is its in-app sign-in: "apple_id", "browser" or "" (FR-43).
	ProviderLabel string `json:"provider_label,omitempty"`
	AuthFlow      string `json:"auth_flow,omitempty"`
	// CanSignIn: the app can sign this pair in itself (FR-44).
	CanSignIn bool `json:"can_sign_in,omitempty"`
	// CloudFolder is the iCloud folder the pair uses (config remote_path);
	// CloudFolderNote is set while a rename needs the user (D-054).
	CloudFolder     string `json:"cloud_folder,omitempty"`
	CloudFolderNote string `json:"cloud_folder_note,omitempty"`
}

// CloudFolderRequest is the body of cloud-folder/rename and cloud-folder/switch (D-054).
type CloudFolderRequest struct {
	Name string `json:"name"`
}

// Normalize makes nil lists encode as [] instead of null.
func (p *Pair) Normalize() {
	for _, l := range []*[]string{&p.Conflicts, &p.WouldDelete, &p.Skipped, &p.Unreadable} {
		if *l == nil {
			*l = []string{}
		}
	}
}

// Data of the event kinds (docs/API.md). "state" carries a Pair.
type (
	// ProgressData is the data of a "progress" event.
	ProgressData struct {
		Bytes      int64  `json:"bytes"`
		TotalBytes int64  `json:"total_bytes"`
		Transfers  int    `json:"transfers"`
		File       string `json:"file"`
		// Folder and Phase are set while a home folder is first linked in the
		// background (Phase "link"): Folder is the home folder, "" for the files
		// directly in the home folder. Both are empty for a normal sync.
		Folder string `json:"folder,omitempty"`
		Phase  string `json:"phase,omitempty"`
		// Job is the CloudJob id of a Cloud tab transfer (Phase "transfer").
		Job string `json:"job,omitempty"`
	}
	// TransferData is the data of a "transfer" event.
	TransferData struct {
		Op   string `json:"op"`
		Path string `json:"path"`
	}
	// ConflictData is the data of a "conflict" event.
	ConflictData struct {
		Path string `json:"path"`
		Copy string `json:"copy"`
	}
	// ErrorData is the data of an "error" event.
	ErrorData struct {
		Message string `json:"message"`
	}
)

// FileState is one answer of GET /v1/files/status.
type FileState struct {
	Path  string `json:"path"`
	State string `json:"state"` // synced, syncing, pending, conflict, error, off, ignored, outside
	// Pair is the pair the path lies in, "" if it is outside every one.
	Pair string `json:"pair,omitempty"`
}

// FilesData is the data of a "files" event: paths whose state may have
// changed (with their parent folders up to the pair folder), absolute. All is
// true, and Paths empty, when there are too many to list.
type FilesData struct {
	Pair  string   `json:"pair"`
	Paths []string `json:"paths"`
	All   bool     `json:"all,omitempty"`
}

// MaxFileStatusPaths is how many paths one GET /v1/files/status may ask for.
const MaxFileStatusPaths = 1000

// SocketPath is where the daemon listens inside the runtime directory.
func SocketPath(runtimeDir string) string { return filepath.Join(runtimeDir, "daemon.sock") }

// Event is one line of the event stream (docs/API.md). Data is the kind's JSON.
type Event struct {
	Seq  int64           `json:"seq"`
	Time time.Time       `json:"time"`
	Pair string          `json:"pair"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// HistoryEntry is one history row (docs/API.md).
type HistoryEntry struct {
	ID      int64     `json:"id"`
	Time    time.Time `json:"time"`
	Pair    string    `json:"pair"`
	Kind    string    `json:"kind"`
	Op      string    `json:"op"`
	Path    string    `json:"path"`
	Message string    `json:"message"`
}

// HistoryFilter selects history entries. Zero fields match everything.
type HistoryFilter struct {
	Pair   string `json:"pair"`
	Kind   string `json:"kind"`
	Q      string `json:"q"`      // case-insensitive (ASCII) substring of path or message
	Before int64  `json:"before"` // only entries with id < Before (paging); 0 = from the newest
	Limit  int    `json:"limit"`  // default 50, at most 500
}

// HistoryPage is the answer of GET /v1/history. NextBefore is null on the last page.
type HistoryPage struct {
	Entries    []HistoryEntry `json:"entries"`
	NextBefore *int64         `json:"next_before"`
}

// Conflict is one conflict copy that still exists (GET /v1/conflicts). The
// size and time fields describe the two files now; the times are null if the
// original no longer exists.
type Conflict struct {
	Pair          string     `json:"pair"`
	Path          string     `json:"path"`
	Copy          string     `json:"copy"`
	Time          time.Time  `json:"time"`
	OriginalSize  int64      `json:"original_size"`
	OriginalMTime *time.Time `json:"original_mtime"`
	CopySize      int64      `json:"copy_size"`
	CopyMTime     *time.Time `json:"copy_mtime"`
}

// Values of ResolveRequest.Keep.
const (
	KeepOriginal = "original"
	KeepCopy     = "copy"
	KeepBoth     = "both"
)

// ResolveRequest is the body of POST /v1/conflicts/resolve.
type ResolveRequest struct {
	Pair string `json:"pair"`
	Path string `json:"path"`
	Copy string `json:"copy"`
	Keep string `json:"keep"`
}

// Config is the effective configuration (GET /v1/config). It holds no secrets.
type Config struct {
	ConfigPath string       `json:"config_path"`
	Daemon     ConfigDaemon `json:"daemon"`
	Pairs      []ConfigPair `json:"pairs"`
}

// ConfigDaemon is the daemon part of Config.
type ConfigDaemon struct {
	Notifications bool   `json:"notifications"`
	AutoStart     bool   `json:"auto_start"`  // a clean check starts the first sync by itself (D-052)
	RcloneMode    string `json:"rclone_mode"` // "own" (CloudFerry's own rclone config) or "advanced" (rclone's)
	// RcloneConfigEncrypted is set in own mode only: whether CloudFerry's rclone
	// config is encrypted (key in the credential store). false also when the
	// config does not exist yet or there is no keyring.
	RcloneConfigEncrypted *bool `json:"rclone_config_encrypted,omitempty"`
}

// ConfigPair is one pair of Config, with every default applied. Durations are
// in seconds; TrashRetention is "forever" or like "30d".
type ConfigPair struct {
	Name             string   `json:"name"`
	Local            string   `json:"local"`
	Remote           string   `json:"remote"`
	Provider         string   `json:"provider"`
	Debounce         int      `json:"debounce"`
	MaxWait          int      `json:"max_wait"`
	PollInterval     int      `json:"poll_interval"`
	MaxDeletePercent int      `json:"max_delete_percent"`
	TrashRetention   string   `json:"trash_retention"`
	Ignore           []string `json:"ignore"`
	// Conflicts is "newest" or "keep-both" (D-051).
	Conflicts string `json:"conflicts"`
}

// TrashItem is one file in a pair's local trash (GET /v1/trash).
type TrashItem struct {
	Pair    string    `json:"pair"`
	RunID   string    `json:"run_id"`
	RunTime time.Time `json:"run_time"`
	Path    string    `json:"path"`
	Size    int64     `json:"size"`
}

// RestoreRequest is the body of POST /v1/trash/restore.
type RestoreRequest struct {
	Pair  string `json:"pair"`
	RunID string `json:"run_id"`
	Path  string `json:"path"`
}

// RestoreResult is its answer.
type RestoreResult struct {
	RestoredAs string `json:"restored_as"`
}

// Health is the answer of GET /v1/health.
type Health struct {
	Version string `json:"version"`
	PID     int    `json:"pid"`
}

// DaemonInfo is the "daemon" part of Status.
type DaemonInfo struct {
	Version string    `json:"version"`
	PID     int       `json:"pid"`
	Started time.Time `json:"started"`
}

// Status is the answer of GET /v1/status.
type Status struct {
	Daemon DaemonInfo `json:"daemon"`
	Pairs  []Pair     `json:"pairs"`
	// SetupNeeded is true while no folder is configured: the app then starts
	// its first-run flow.
	SetupNeeded bool `json:"setup_needed"`
}

// AddPairRequest is the body of POST /v1/pairs (CloudFerry's own rclone config).
type AddPairRequest struct {
	Name       string `json:"name"`
	Local      string `json:"local"`
	RemotePath string `json:"remote_path"`
	// HomeMode (D-048): the pair's local side is the user's home folder; Local
	// must be empty. Folders are switched on one by one (home-folders), files
	// directly in the home folder through home-files.
	HomeMode bool `json:"home_mode,omitempty"`
	// Provider is "icloud" (default), "onedrive" or "gdrive".
	Provider string `json:"provider,omitempty"`
}

// ProviderRequest is the body of POST /v1/pairs/{name}/provider (switch cloud).
type ProviderRequest struct {
	Provider string `json:"provider"`
}

// ProviderKeyRequest is the body of PUT /v1/pairs/{name}/provider-key: the
// user's own Google key. Both empty removes it.
type ProviderKeyRequest struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

// LoginStartRequest is the body of POST /v1/pairs/{name}/login/start. The
// password is handed to rclone and never kept by the daemon.
type LoginStartRequest struct {
	AppleID  string `json:"apple_id"`
	Password string `json:"password"`
}

// LoginContinueRequest is the body of POST /v1/pairs/{name}/login/continue:
// the State of the previous answer and the user's answer to its Question.
type LoginContinueRequest struct {
	State  string `json:"state"`
	Answer string `json:"answer"`
}

// LoginQuestion is a question rclone asks while signing in (for example the 2FA code).
type LoginQuestion struct {
	Name    string `json:"name"`
	Help    string `json:"help"`
	Secret  bool   `json:"secret"`
	Default string `json:"default"`
}

// LoginStep is the answer of both login endpoints: either Done, or a Question
// to answer through login/continue with this State. Error says why the
// previous answer was not accepted (for example a wrong code).
type LoginStep struct {
	Done     bool           `json:"done"`
	State    string         `json:"state,omitempty"`
	Question *LoginQuestion `json:"question,omitempty"`
	Error    string         `json:"error,omitempty"`
	// ErrorCode is the machine code of Error: apple_busy, bad_password,
	// bad_code, account_check, offline, adp or other.
	ErrorCode string `json:"error_code,omitempty"`
	// Waiting: the browser sign-in is running; BrowserURL is the local page to
	// open. Ask again with login/continue and State "browser".
	Waiting    bool   `json:"waiting,omitempty"`
	BrowserURL string `json:"browser_url,omitempty"`
}

// LinkRename is one planned rename of the first link: the local copy of Path
// becomes LocalBecomes (both versions are kept).
type LinkRename struct {
	Path         string `json:"path"`
	LocalBecomes string `json:"local_becomes"`
}

// LinkReplace is one file that changed on both sides at a folder's first sync
// (D-051): the newer version wins and the older one goes to the trash. Newer is
// "local" (this computer) or "cloud".
type LinkReplace struct {
	Path  string `json:"path"`
	Newer string `json:"newer"`
}

// LinkPreview is the answer of POST /v1/pairs/{name}/link/preview. Each list
// holds at most LinkListMax entries; the *_count fields are the real totals.
type LinkPreview struct {
	Local         string       `json:"local"`
	Remote        string       `json:"remote"`
	Uploads       []string     `json:"uploads"`
	UploadCount   int          `json:"upload_count"`
	Downloads     []string     `json:"downloads"`
	DownloadCount int          `json:"download_count"`
	Renames       []LinkRename `json:"renames"`
	RenameCount   int          `json:"rename_count"`
	// Replaced are the files whose newer version wins (D-051); Renames only
	// holds the ones kept twice (equal times, or conflicts = "keep-both").
	Replaced      []LinkReplace `json:"replaced"`
	ReplacedCount int           `json:"replaced_count"`
	Identical     int           `json:"identical"`
	CreatedRemote bool          `json:"created_remote"`
	SizeOnly      bool          `json:"size_only"`
	Token         string        `json:"token"`
}

// Clean reports whether a check needs no decision (D-052): nothing is replaced
// by a newer version, nothing is kept twice, the comparison was not size-only
// and the check was a full one (mode "full"). Uploads, downloads and identical
// files are fine.
func (p LinkPreview) Clean(mode string) bool {
	return p.ReplacedCount == 0 && p.RenameCount == 0 && !p.SizeOnly && mode == "full"
}

// Reason says in plain words why a check is not clean ("" if it is clean).
func (p LinkPreview) Reason(mode string) string {
	var parts []string
	if p.ReplacedCount > 0 {
		parts = append(parts, fmt.Sprintf("%d %s would be replaced by a newer version", p.ReplacedCount, plural(p.ReplacedCount)))
	}
	if p.RenameCount > 0 {
		parts = append(parts, fmt.Sprintf("%d %s kept twice", p.RenameCount, plural(p.RenameCount)))
	}
	if mode != "full" {
		parts = append(parts, "quick check")
	} else if p.SizeOnly {
		parts = append(parts, "compared by size only")
	}
	return strings.Join(parts, ", ")
}

func plural(n int) string {
	if n == 1 {
		return "file"
	}
	return "files"
}

// LinkListMax caps each list of a LinkPreview.
const LinkListMax = 200

// LinkApplyRequest is the body of POST /v1/pairs/{name}/link/apply: the token of a preview that was shown.
type LinkApplyRequest struct {
	Token string `json:"token"`
}

// FolderInfo is one top-level folder of a pair (FR-39).
type FolderInfo struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Where   string `json:"where"`          // "local", "cloud", "both" or "none" (only remembered)
	State   string `json:"state"`          // "on", "off", "new" (not decided yet, not synced) or "missing" (on, but absent on one side)
	Reason  string `json:"reason"`         // why, for "new" and "missing"
	Outcome string `json:"outcome"`        // result of the folder's last sync, "" if none
	Home    bool   `json:"home,omitempty"` // a home folder (D-046): synced in place from the user's home folder
}

// HomeFolderInfo is one folder of the user's home folder that can be synced (D-046).
type HomeFolderInfo struct {
	Name string `json:"name"`
	// State: "off", "check_queued", "checking", "checked" (waits for the user's
	// Start, D-049), "queued", "linking" (first sync in the background) or "on".
	State     string `json:"state"`
	Reason    string `json:"reason"`         // why an "off" folder cannot be switched on now, "" if it can (hard refusal only)
	Note      string `json:"note,omitempty"` // a soft hint; the folder can still be switched on (D-048)
	Outcome   string `json:"outcome"`        // result of the folder's last sync, "" if none
	Where     string `json:"where"`          // "local", "cloud" (made on another device) or "both" (D-048)
	SizeBytes int64  `json:"size_bytes"`     // size on this computer; -1 while still being counted (D-048)
	Suggested bool   `json:"suggested"`      // pre-selected in setup: Desktop, Documents, Pictures, Music, Videos, Downloads, Projects (D-048)
	// Progress is the last known progress of the first link while State is "linking".
	Progress *ProgressData `json:"progress,omitempty"`
	// Check is the background check (D-049) while State is "check_queued",
	// "checking" or "checked".
	Check *CheckInfo `json:"check,omitempty"`
	// QuickOffered: the folder is large (over 5 GB) and exists on both sides,
	// so a quick check (size and date only) is offered (D-049).
	QuickOffered bool `json:"quick_offered,omitempty"`
}

// CheckInfo is the state of a folder's background check (D-049): the
// comparison with the cloud that comes before its first sync.
type CheckInfo struct {
	Mode    string `json:"mode"`    // "full" (compares content) or "quick" (size and date only)
	Checked int    `json:"checked"` // files compared so far
	Total   int    `json:"total"`   // files to compare; -1 while still listing
	File    string `json:"file"`    // file being compared now, "" if none
	// QueuePos is 1 for the check that runs next, 2 for the one after, ...;
	// 0 while checking or checked.
	QueuePos int `json:"queue_pos,omitempty"`
	// Result is the outcome once State is "checked": what Start will do.
	// Start = POST .../apply with Result.Token.
	Result *LinkPreview `json:"result,omitempty"`
}

// CheckRequest is the body of POST .../home-folders/{f}/check and .../home-files/check.
type CheckRequest struct {
	Mode string `json:"mode,omitempty"` // "full" (default) or "quick" (only when quick_offered)
}

// HomeRootFiles is the state of the visible files directly in the home folder
// (synced with the files directly in the cloud folder, D-048).
type HomeRootFiles struct {
	State     string        `json:"state"` // same values as HomeFolderInfo.State
	Count     int           `json:"count"`
	SizeBytes int64         `json:"size_bytes"`
	Outcome   string        `json:"outcome"`
	Note      string        `json:"note,omitempty"`     // why the last attempt to switch it on ended (failed or stopped)
	Progress  *ProgressData `json:"progress,omitempty"` // while State is "linking"
	Check     *CheckInfo    `json:"check,omitempty"`    // while checking or checked (D-049)
}

// HomeFolderList is the answer of GET /v1/pairs/{name}/home-folders.
type HomeFolderList struct {
	Mode      string           `json:"mode"` // "whole" or "units"; home folders need "units"
	HomeMode  bool             `json:"home_mode"`
	Folders   []HomeFolderInfo `json:"folders"`
	RootFiles *HomeRootFiles   `json:"root_files,omitempty"` // home mode only
}

// FolderList is the answer of GET /v1/pairs/{name}/folders.
type FolderList struct {
	Mode    string       `json:"mode"` // "whole" or "units"
	Folders []FolderInfo `json:"folders"`
}

// FoldersEnableRequest is the body of POST /v1/pairs/{name}/folders/enable:
// the folders to leave off; every other folder is switched on.
type FoldersEnableRequest struct {
	Off []string `json:"off"`
}

// FoldersEnableResult says what enabling folder mode did.
type FoldersEnableResult struct {
	Linked    []string `json:"linked"`     // folders that are on now
	Off       []string `json:"off"`        // folders left off
	WholeKept string   `json:"whole_kept"` // where the old whole-pair sync state was kept ("" if none)
}

// FoldersDisableRequest is the body of POST /v1/pairs/{name}/folders/disable:
// every folder that is off or new must be named; it becomes part of the whole sync.
type FoldersDisableRequest struct {
	IncludeOff []string `json:"include_off"`
}

// FoldersDisableResult says what going back to a whole pair did.
type FoldersDisableResult struct {
	Included  []string `json:"included"`   // off or new folders that are part of the whole sync now
	UnitsKept string   `json:"units_kept"` // where the folder-mode state was kept ("" if none)
}

// FolderOffRequest is the body of POST /v1/pairs/{name}/folders/{folder}/off.
type FolderOffRequest struct {
	RemoveLocal bool `json:"remove_local"`
}

// FolderOffResult says what switching a folder off did.
type FolderOffResult struct {
	RemovedLocal bool   `json:"removed_local"` // the local folder was moved into the pair's trash
	TrashRun     string `json:"trash_run"`     // that trash run's id
	Unblocked    bool   `json:"unblocked"`     // the pair was blocked by the delete guard because of this folder and is normal again
	Warning      string `json:"warning"`
}

// Error is the body of every non-2xx answer.
type Error struct {
	Error ErrorBody `json:"error"`
}

// ErrorBody is {"code": ..., "message": ...}.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Error codes.
const (
	CodeNotFound    = "not_found"
	CodeBadRequest  = "bad_request"
	CodeConflict    = "conflict"
	CodeExists      = "exists"    // a name is taken; nothing is overwritten
	CodeProtected   = "protected" // a locked cloud entry
	CodeUnavailable = "unavailable"
	CodeInternal    = "internal"
	// CodeRenameUnsupported: the cloud cannot rename a folder in one step (D-054); switching is offered.
	CodeRenameUnsupported = "rename_unsupported"
	// CodeAuthRequired: the pair has to sign in again (FR-44).
	CodeAuthRequired = "auth_required"
	// CodeKeyringLocked: unlock the keyring, then try again.
	CodeKeyringLocked = "keyring_locked"
	// The browser sign-in (FR-43): not finished in time (500), not approved
	// (400), its port in use (409), cancelled (409).
	CodeBrowserTimeout = "browser_timeout"
	CodeBrowserDenied  = "browser_denied"
	CodePortBusy       = "port_busy"
	CodeCancelled      = "cancelled"
	// Google Drive needs the user's own Google key (D-077), both 400: there is
	// none, or Google did not accept it.
	CodeGoogleKeyRequired = "google_key_required"
	CodeGoogleKeyRefused  = "google_key_refused"
)

// GoogleKeyGuideURL is rclone's guide for making one's own Google key.
const GoogleKeyGuideURL = "https://rclone.org/drive/#making-your-own-client-id"

// Sentinel errors a Backend returns (wrapped with %w and a plain-English
// message); the server maps them to API codes.
var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("conflict")
	ErrExists     = errors.New("already exists")
	ErrProtected  = errors.New("protected")
	ErrBadRequest = errors.New("bad request")
	// ErrUnavailable: the feature cannot be used right now (for example the history store).
	ErrUnavailable = errors.New("unavailable")
	// ErrRenameUnsupported: see CodeRenameUnsupported.
	ErrRenameUnsupported = errors.New("rename unsupported")
	// ErrAuthRequired and ErrKeyringLocked: see their codes.
	ErrAuthRequired  = errors.New("sign in required")
	ErrKeyringLocked = errors.New("keyring locked")
	// ErrNoDaemon is returned by Client when nobody answers on the socket.
	ErrNoDaemon = errors.New("cloudferry is not running")
)

// APIError is an error answer seen by the Client. errors.Is matches it with
// the sentinel of its code.
type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("%s (HTTP %d)", e.Code, e.HTTPStatus)
	}
	return e.Message
}

// Is lets errors.Is(err, ErrNotFound) work on a client error.
func (e *APIError) Is(target error) bool {
	switch target {
	case ErrNotFound:
		return e.Code == CodeNotFound
	case ErrConflict:
		return e.Code == CodeConflict
	case ErrExists:
		return e.Code == CodeExists
	case ErrProtected:
		return e.Code == CodeProtected
	case ErrBadRequest:
		return e.Code == CodeBadRequest
	case ErrUnavailable:
		return e.Code == CodeUnavailable
	case ErrRenameUnsupported:
		return e.Code == CodeRenameUnsupported
	case ErrAuthRequired:
		return e.Code == CodeAuthRequired
	case ErrKeyringLocked:
		return e.Code == CodeKeyringLocked
	}
	return false
}

// CloudListing is the answer of GET /v1/pairs/{name}/cloud/list: one level of
// the pair's whole iCloud Drive (read-only, FR-38).
type CloudListing struct {
	Path        string `json:"path"`         // as asked, relative to the root of the drive ("" = root)
	CloudFolder string `json:"cloud_folder"` // the pair's iCloud folder (remote_path)
	// InsideCloudFolder: Path is the cloud folder or below it.
	InsideCloudFolder bool         `json:"inside_cloud_folder"`
	Entries           []CloudEntry `json:"entries"`
	// LocalDir is the synced folder on this computer that mirrors Path; "" if none.
	LocalDir string `json:"local_dir"`
	// Bin names the cloud's recycle bin; "" means delete is not offered.
	Bin string `json:"bin"`
}

// CloudEntry is one file or folder of a CloudListing.
type CloudEntry struct {
	Name    string    `json:"name"`
	IsDir   bool      `json:"is_dir"`
	Size    int64     `json:"size"` // bytes; -1 if the cloud does not say
	ModTime time.Time `json:"mod_time"`
	// Sync: "cloud_folder" for the pair's iCloud folder itself (listing its
	// parent); "on" or "off" for a folder directly inside the cloud folder;
	// "" everywhere else.
	Sync string `json:"sync"`
	// Locked says why the entry cannot be renamed, moved or deleted:
	// LockedCloudFolder, LockedSyncedFolder, LockedMarker, LockedGoogleDoc or "".
	Locked string `json:"locked"`
	// GoogleDoc: a Google Docs, Sheets or Slides file. It exists only in Google
	// Drive; Name is without the export extension and Size is -1.
	GoogleDoc bool `json:"google_doc"`
}

// CloudPathMax is the longest cloud path the API accepts.
const CloudPathMax = 1024

// CheckCloudPath checks a path for GET cloud/list: "" (the root) or a clean
// relative slash path. The error wraps ErrBadRequest.
func CheckCloudPath(p string) error {
	bad := func(why string) error { return fmt.Errorf("%w: path %q %s", ErrBadRequest, p, why) }
	if p == "" {
		return nil
	}
	if len(p) > CloudPathMax {
		return bad("is too long")
	}
	if strings.HasPrefix(p, "/") {
		return bad("must be relative to the root of iCloud Drive")
	}
	if strings.HasPrefix(p, "-") {
		return bad("must not start with -")
	}
	for _, r := range p {
		if r == '\\' || r < 0x20 || r == 0x7f {
			return bad("has a backslash or control character")
		}
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "":
			return bad("has an empty part")
		case ".", "..":
			return bad("has a . or .. part")
		}
	}
	return nil
}
