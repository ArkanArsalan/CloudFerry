// Package api is the public client side of the CloudFerry daemon API
// (docs/API.md): the JSON types and a client for the unix socket. It uses only
// the standard library so other programs (the desktop app) can import it.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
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
	RcloneMode    string `json:"rclone_mode"` // "own" (CloudFerry's own rclone config) or "advanced" (rclone's)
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
	CodeUnavailable = "unavailable"
	CodeInternal    = "internal"
)

// Sentinel errors a Backend returns (wrapped with %w and a plain-English
// message); the server maps them to API codes.
var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("conflict")
	ErrBadRequest = errors.New("bad request")
	// ErrUnavailable: the feature cannot be used right now (for example the history store).
	ErrUnavailable = errors.New("unavailable")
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
	case ErrBadRequest:
		return e.Code == CodeBadRequest
	case ErrUnavailable:
		return e.Code == CodeUnavailable
	}
	return false
}
