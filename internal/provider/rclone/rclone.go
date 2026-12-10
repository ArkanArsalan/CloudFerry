package rclone

import "time"

// Provider is the generic provider for any remote configured in rclone.
type Provider struct{}

// New returns the generic provider.
func New() *Provider { return &Provider{} }

func (*Provider) Name() string { return "rclone" }

func (*Provider) Dest(remote, remotePath string) string { return remote + ":" + remotePath }

func (*Provider) WebURL(string) string { return "" }

func (*Provider) AuthHelp() string {
	return "The cloud login has expired or was revoked. Run \"rclone config reconnect <remote>:\" to log in again."
}

func (*Provider) Label() string                { return "Cloud" }
func (*Provider) AuthFlow() string             { return "" }
func (*Provider) BackendType() string          { return "" }
func (*Provider) SessionMaxAge() time.Duration { return 0 }
func (*Provider) AccountKey() string           { return "" }
func (*Provider) ExtraIgnores() []string       { return nil }

// Bin is "": the kind of remote is unknown, so a delete may be for good.
func (*Provider) Bin() string { return "" }

func (*Provider) DeleteArgs() []string { return nil }
