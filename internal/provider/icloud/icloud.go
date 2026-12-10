package icloud

import (
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/provider/rclone"
)

// Provider is iCloud Drive: the generic rclone provider plus iCloud specifics.
type Provider struct{ *rclone.Provider }

// New returns the iCloud provider.
func New() *Provider { return &Provider{rclone.New()} }

func (*Provider) Name() string { return "icloud" }

func (*Provider) WebURL(string) string { return "https://www.icloud.com/iclouddrive/" }

func (*Provider) AuthHelp() string {
	return "iCloud logins expire about every 30 days, and Apple may ask for a new two-factor code. " +
		"Run \"rclone config reconnect <remote>:\" (replace <remote> with your iCloud remote name) and sign in again."
}

func (*Provider) Label() string                { return "iCloud Drive" }
func (*Provider) AuthFlow() string             { return "apple_id" }
func (*Provider) BackendType() string          { return "iclouddrive" }
func (*Provider) SessionMaxAge() time.Duration { return 30 * 24 * time.Hour }
func (*Provider) AccountKey() string           { return "apple_id" }

func (*Provider) Bin() string { return "iCloud trash (Recently Deleted)" }
