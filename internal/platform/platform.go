package platform

import "errors"

// ErrUnsupported is returned by the stub used on operating systems without an implementation.
var ErrUnsupported = errors.New("not supported on this operating system yet")

// Platform is what the operating system provides.
type Platform interface {
	Dirs() (Dirs, error)
	// CheckSyncDir returns nil if path may be used as a sync folder, else an error that says why.
	CheckSyncDir(path string) error
	// InnerMounts lists mount points strictly inside path.
	InnerMounts(path string) ([]string, error)
	// MountPoints is the set of cleaned mount points, read from the mount
	// table only (no call touches the paths). Used to never send a request into
	// a mount that is not synced.
	MountPoints() (map[string]bool, error)
	// FSType is the filesystem type of the mount holding path.
	FSType(path string) (string, error)
	Service() (ServiceManager, error)
	// Notifier shows desktop notifications.
	Notifier() Notifier
	// FileManager installs the file-manager extension (status emblems, right-click actions).
	FileManager() (FileManager, error)
	// Secrets is the credential store (Secret Service on Linux).
	Secrets() Secrets
}

// Urgency of a desktop notification.
type Urgency int

// Notification urgencies.
const (
	UrgencyLow Urgency = iota
	UrgencyNormal
	UrgencyCritical
)

// Notifier shows a desktop notification. Failing (no desktop session, no
// notification service) returns an error and must never crash or block long.
type Notifier interface {
	Notify(title, body string, urgency Urgency) error
}

// ServiceManager controls the background service (autostart) of CloudFerry.
type ServiceManager interface {
	Install(binary string) error
	Uninstall() error
	Status() (string, error)
	// SetEnabled turns starting at login on or off. It never starts or stops
	// the running service (FR-42).
	SetEnabled(bool) error
	IsEnabled() (bool, error)
	// Managed reports whether this process runs as the background service.
	Managed() bool
	// Refresh rewrites the service definition written by Install for binary,
	// without enabling or starting anything. False: there is none of CloudFerry's.
	Refresh(binary string) (bool, error)
	// SetTrayAutostart turns the tray icon at login on or off (FR-47).
	SetTrayAutostart(bool) error
	// RemoveTrayAutostart removes the user's own autostart entry.
	RemoveTrayAutostart() error
}

// FileManagerExt is the content to install: the extension script and its icons by file name.
type FileManagerExt struct {
	Script []byte
	Icons  map[string][]byte
	// Folders is what a menu that lists the synced folders (Windows) shows its
	// entries in; an extension that asks the daemon itself ignores it.
	Folders []SyncedFolder
}

// SyncedFolder is a local folder that is synced right now.
type SyncedFolder struct {
	Path      string
	Except    []string // folders inside Path that are switched off
	FilesOnly bool     // only the files directly in Path (the home folder)
}

// FolderMenu is a FileManager whose menu lists the synced folders: the daemon
// writes it again when they change.
type FolderMenu interface {
	// Sync makes the menu show in exactly these folders and says whether
	// anything had to change. A copy that is not the installed one changes nothing.
	Sync(folders []SyncedFolder) (changed bool, err error)
}

// FileManagerStatus is what is installed now.
type FileManagerStatus struct {
	State   string   // "installed", "not installed" or "outdated"
	Host    bool     // the file manager's Python extension host (nautilus-python) is present
	Foreign []string // files in the way that CloudFerry did not write; never touched
}

// FileManager installs and removes the file-manager extension. It only ever
// writes, replaces or removes files that carry the CloudFerry marker (I7).
type FileManager interface {
	// Install writes the extension and returns the steps the user still has to do.
	Install(FileManagerExt) (steps []string, err error)
	// Uninstall removes the files CloudFerry wrote; skipped lists foreign files left alone.
	Uninstall(FileManagerExt) (removed, skipped []string, err error)
	Status(FileManagerExt) (FileManagerStatus, error)
}

var current Platform = Unsupported{}

// Register sets the implementation for this OS. An implementation package
// calls it from init (build-tagged); it is not imported by this package
// because implementations import platform for Dirs.
func Register(p Platform) { current = p }

// Current is the Platform of this OS, or a stub whose methods return
// ErrUnsupported if none is registered.
func Current() Platform { return current }

// Unsupported answers every call with ErrUnsupported. An implementation embeds
// it for the parts that it does not have.
type Unsupported struct{}

func (Unsupported) Dirs() (Dirs, error)                   { return Dirs{}, ErrUnsupported }
func (Unsupported) CheckSyncDir(string) error             { return ErrUnsupported }
func (Unsupported) MountPoints() (map[string]bool, error) { return nil, ErrUnsupported }
func (Unsupported) InnerMounts(string) ([]string, error)  { return nil, ErrUnsupported }
func (Unsupported) FSType(string) (string, error)         { return "", ErrUnsupported }
func (Unsupported) Service() (ServiceManager, error)      { return nil, ErrUnsupported }
func (Unsupported) Notifier() Notifier                    { return unsupportedNotifier{} }
func (Unsupported) FileManager() (FileManager, error)     { return nil, ErrUnsupported }
func (Unsupported) Secrets() Secrets                      { return unsupportedSecrets{} }

type unsupportedNotifier struct{}

func (unsupportedNotifier) Notify(string, string, Urgency) error { return ErrUnsupported }
