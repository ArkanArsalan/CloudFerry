package rclonecmd

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// ListNames returns the names of the files and folders directly in dest
// ("remote:path"), read-only. A dest that does not exist has none.
func (r *Runner) ListNames(ctx context.Context, dest string) ([]string, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if dest == "" || strings.HasPrefix(dest, "-") {
		return nil, fmt.Errorf("rclonecmd: invalid destination %q", dest)
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "lsf", dest)
	if err != nil {
		return nil, err
	}
	switch exit {
	case 0:
	case 3: // directory not found
		return nil, nil
	default:
		return nil, signInOr(exit, errOut, fmt.Errorf("rclonecmd: listing the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSuffix(strings.TrimRight(line, "\r"), "/"); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// CanDirMove reports whether the backend of remote ("name:") renames a
// directory in one server-side step (rclone feature DirMove).
func (r *Runner) CanDirMove(ctx context.Context, remote string) (bool, error) {
	if err := r.check(); err != nil {
		return false, err
	}
	if remote == "" || strings.HasPrefix(remote, "-") {
		return false, fmt.Errorf("rclonecmd: invalid remote %q", remote)
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "backend", "features", remote)
	if err != nil {
		return false, err
	}
	if exit != 0 {
		return false, signInOr(exit, errOut, fmt.Errorf("rclonecmd: asking the cloud for its features failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	var v struct{ Features map[string]any }
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return false, fmt.Errorf("rclonecmd: unreadable features answer: %w", err)
	}
	b, _ := v.Features["DirMove"].(bool)
	return b, nil
}

// MoveDir renames the directory src to dst ("remote:old" to "remote:new") on
// the same remote. No rclone flag forbids the copy+delete fallback, so the
// caller must have checked CanDirMove; as a second guard the transfer limit
// of 1 byte, enforced hard, stops a fallback before any bulk copy (a real
// DirMove transfers nothing). The caller verifies the result afterwards.
func (r *Runner) MoveDir(ctx context.Context, src, dst string) error {
	if err := r.check(); err != nil {
		return err
	}
	for _, p := range []string{src, dst} {
		if p == "" || strings.HasPrefix(p, "-") || !strings.Contains(p, ":") {
			return fmt.Errorf("rclonecmd: invalid path %q", p)
		}
	}
	_, errOut, exit, err := r.rcloneRun(ctx, "moveto", src, dst, "--max-transfer", "1B", "--cutoff-mode", "hard", "--retries", "1")
	if err != nil {
		return err
	}
	if exit != 0 {
		return signInOr(exit, errOut, fmt.Errorf("rclonecmd: moving the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	return nil
}

// MakeDir creates the directory dest ("remote:path"); an existing one is fine.
func (r *Runner) MakeDir(ctx context.Context, dest string) error {
	if err := r.check(); err != nil {
		return err
	}
	if dest == "" || strings.HasPrefix(dest, "-") || !strings.Contains(dest, ":") {
		return fmt.Errorf("rclonecmd: invalid destination %q", dest)
	}
	_, errOut, exit, err := r.rcloneRun(ctx, "mkdir", dest)
	if err != nil {
		return err
	}
	if exit != 0 {
		return signInOr(exit, errOut, fmt.Errorf("rclonecmd: creating the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	return nil
}
