package gdrive

import "github.com/ArkanArsalan/CloudFerry/internal/provider/rclone"

// Provider is Google Drive: the generic rclone provider plus Google specifics.
type Provider struct{ *rclone.Provider }

// New returns the Google Drive provider.
func New() *Provider { return &Provider{rclone.New()} }

func (*Provider) Name() string { return "gdrive" }

func (*Provider) WebURL(string) string { return "https://drive.google.com/" }

func (*Provider) AuthHelp() string {
	return "The Google Drive sign-in has expired or was revoked. " +
		"Run \"rclone config reconnect <remote>:\" (replace <remote> with your Google Drive remote name) and sign in again."
}

func (*Provider) Label() string       { return "Google Drive" }
func (*Provider) AuthFlow() string    { return "browser" }
func (*Provider) BackendType() string { return "drive" }
func (*Provider) AccountKey() string  { return "root_folder_id" }

func (*Provider) Bin() string { return "Google Drive bin" }

// DeleteArgs overrides a config that would delete for good instead of using the bin.
func (*Provider) DeleteArgs() []string { return []string{"--drive-use-trash=true"} }
