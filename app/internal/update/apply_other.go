//go:build !windows

package update

import "errors"

// detectSetup: CloudFerry's Windows installer installs nothing here.
func detectSetup(string) (Kind, bool) { return "", false }

func launchSetup(string, ...string) (<-chan error, error) {
	return nil, errors.New("the Windows installer runs only on Windows")
}
