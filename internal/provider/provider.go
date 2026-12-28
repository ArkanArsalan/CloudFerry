package provider

import (
	"sort"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/provider/gdrive"
	"github.com/ArkanArsalan/CloudFerry/internal/provider/icloud"
	"github.com/ArkanArsalan/CloudFerry/internal/provider/onedrive"
	"github.com/ArkanArsalan/CloudFerry/internal/provider/rclone"
)

// Provider describes a cloud backend: how to address it and what to tell the
// user about it. Moving bytes is the Engine's job, not the provider's.
type Provider interface {
	Name() string                          // "icloud", "onedrive", "gdrive", "rclone"
	Dest(remote, remotePath string) string // "remote:path"
	WebURL(remotePath string) string       // for "Open in cloud (web)"; "" if none
	AuthHelp() string                      // one paragraph shown when AuthRequired

	Label() string                // name shown to the user
	AuthFlow() string             // in-app sign-in: AuthAppleID, AuthBrowser or "" (none)
	BackendType() string          // rclone backend type; "" if not fixed
	SessionMaxAge() time.Duration // how long a sign-in lasts; 0 if it has no fixed end
	AccountKey() string           // rclone config key that identifies the account; "" if unknown
	ExtraIgnores() []string       // names the cloud cannot store, on top of the defaults
	// Bin names the cloud's recycle bin; "" if deleting there is for good (or
	// unknown), and then the app does not offer delete.
	Bin() string
	// DeleteArgs are rclone flags that make sure a delete goes to that bin.
	DeleteArgs() []string
}

// Values of Provider.AuthFlow.
const (
	AuthAppleID = "apple_id"
	AuthBrowser = "browser"
)

var registry = map[string]Provider{}

func register(p Provider) { registry[p.Name()] = p }

func init() {
	register(rclone.New())
	register(icloud.New())
	register(onedrive.New())
	register(gdrive.New())
}

// Get returns the provider with that name.
func Get(name string) (Provider, bool) {
	p, ok := registry[name]
	return p, ok
}

// Names lists the registered provider names, sorted.
func Names() []string {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
