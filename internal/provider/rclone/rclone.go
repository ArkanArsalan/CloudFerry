package rclone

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
