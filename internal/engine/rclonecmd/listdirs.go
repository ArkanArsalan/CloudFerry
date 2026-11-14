package rclonecmd

import (
	"context"
	"fmt"
	"strings"
)

// ListDirs returns the names of the top-level folders of dest ("remote:path"
// or an absolute path), read-only, with the same isolated config and
// environment as every other call. A dest that does not exist has none.
func (r *Runner) ListDirs(ctx context.Context, dest string) ([]string, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if dest == "" || strings.HasPrefix(dest, "-") {
		return nil, fmt.Errorf("rclonecmd: invalid destination %q", dest)
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "lsf", "--dirs-only", dest)
	if err != nil {
		return nil, err
	}
	switch exit {
	case 0:
	case 3: // directory not found
		return nil, nil
	default:
		return nil, fmt.Errorf("rclonecmd: listing the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut))
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSuffix(strings.TrimRight(line, "\r"), "/"); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}
