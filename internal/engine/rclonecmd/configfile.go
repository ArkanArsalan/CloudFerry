package rclonecmd

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// ConfigFile returns the rclone config file rclone will use: RcloneConfig if
// set, else the answer of `rclone config file`, run in the same scrubbed
// environment as every other call (D-024 item 3).
func (r *Runner) ConfigFile(ctx context.Context) (string, error) {
	if err := r.check(); err != nil {
		return "", err
	}
	if r.RcloneConfig != "" {
		return r.RcloneConfig, nil
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "config", "file")
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", fmt.Errorf("rclonecmd: `rclone config file` failed (exit %d): %s", exit, strings.TrimSpace(errOut))
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	if !filepath.IsAbs(last) {
		return "", fmt.Errorf("rclonecmd: cannot understand the output of `rclone config file`: %q", out)
	}
	return filepath.Clean(last), nil
}
