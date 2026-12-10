package onedrive

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/ArkanArsalan/CloudFerry/internal/provider/rclone"
)

// Provider is OneDrive: the generic rclone provider plus OneDrive specifics.
type Provider struct{ *rclone.Provider }

// New returns the OneDrive provider.
func New() *Provider { return &Provider{rclone.New()} }

func (*Provider) Name() string { return "onedrive" }

func (*Provider) WebURL(string) string { return "https://onedrive.live.com/" }

func (*Provider) AuthHelp() string {
	return "The OneDrive sign-in has expired or was revoked. " +
		"Run \"rclone config reconnect <remote>:\" (replace <remote> with your OneDrive remote name) and sign in again."
}

func (*Provider) Label() string       { return "OneDrive" }
func (*Provider) AuthFlow() string    { return "browser" }
func (*Provider) BackendType() string { return "onedrive" }
func (*Provider) AccountKey() string  { return "drive_id" }

// ExtraIgnores are the names OneDrive refuses to store, in any capitals.
func (*Provider) ExtraIgnores() []string {
	names := []string{".lock", "CON", "PRN", "AUX", "NUL"}
	for _, port := range []string{"COM", "LPT"} {
		for i := 0; i <= 9; i++ {
			names = append(names, fmt.Sprintf("%s%d", port, i))
		}
	}
	names = append(names, "desktop.ini", "~$*", "*_vti_*")
	for i, n := range names {
		names[i] = anyCase(n)
	}
	return names
}

// anyCase turns each ASCII letter of a pattern into a class of both cases
// ("con" -> "[Cc][Oo][Nn]"): rclone's filters and path.Match are case-sensitive.
func anyCase(pattern string) string {
	var b strings.Builder
	for _, r := range pattern {
		if up, low := unicode.ToUpper(r), unicode.ToLower(r); up != low {
			b.WriteString("[" + string(up) + string(low) + "]")
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (*Provider) Bin() string { return "OneDrive recycle bin" }

// DeleteArgs overrides a config that would skip the recycle bin.
func (*Provider) DeleteArgs() []string { return []string{"--onedrive-hard-delete=false"} }
