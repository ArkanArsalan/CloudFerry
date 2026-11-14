package provider

import (
	"sort"

	"github.com/ArkanArsalan/CloudFerry/internal/provider/icloud"
	"github.com/ArkanArsalan/CloudFerry/internal/provider/rclone"
)

// Provider describes a cloud backend: how to address it and what to tell the
// user about it. Moving bytes is the Engine's job, not the provider's.
type Provider interface {
	Name() string                          // "icloud", "rclone"
	Dest(remote, remotePath string) string // "remote:path"
	WebURL(remotePath string) string       // for "Open in cloud (web)"; "" if none
	AuthHelp() string                      // one paragraph shown when AuthRequired
}

var registry = map[string]Provider{}

func register(p Provider) { registry[p.Name()] = p }

func init() {
	register(rclone.New())
	register(icloud.New())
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
