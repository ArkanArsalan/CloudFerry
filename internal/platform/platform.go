package platform

import "errors"

// ErrUnsupported is returned by the stub used on operating systems without an implementation.
var ErrUnsupported = errors.New("not supported on this OS yet (v0.1 supports Linux only)")

// Platform is what the operating system provides.
type Platform interface {
	Dirs() (Dirs, error)
	// CheckSyncDir returns nil if path may be used as a sync folder, else an error that says why.
	CheckSyncDir(path string) error
	// InnerMounts lists mount points strictly inside path.
	InnerMounts(path string) ([]string, error)
	// FSType is the filesystem type of the mount holding path.
	FSType(path string) (string, error)
	Service() (ServiceManager, error)
	// Notifier shows desktop notifications.
	Notifier() Notifier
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
}

var current Platform = unsupported{}

// Register sets the implementation for this OS. An implementation package
// calls it from init (build-tagged); it is not imported by this package
// because implementations import platform for Dirs.
func Register(p Platform) { current = p }

// Current is the Platform of this OS, or a stub whose methods return
// ErrUnsupported if none is registered.
func Current() Platform { return current }

type unsupported struct{}

func (unsupported) Dirs() (Dirs, error)                  { return Dirs{}, ErrUnsupported }
func (unsupported) CheckSyncDir(string) error            { return ErrUnsupported }
func (unsupported) InnerMounts(string) ([]string, error) { return nil, ErrUnsupported }
func (unsupported) FSType(string) (string, error)        { return "", ErrUnsupported }
func (unsupported) Service() (ServiceManager, error)     { return nil, ErrUnsupported }
func (unsupported) Notifier() Notifier                   { return unsupportedNotifier{} }

type unsupportedNotifier struct{}

func (unsupportedNotifier) Notify(string, string, Urgency) error { return ErrUnsupported }
