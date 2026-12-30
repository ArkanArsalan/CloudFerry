package rclonecmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
)

// ClearStaleLock removes bisync lock files (*.lck) in workDir that a dead
// rclone left behind (D-024 item 6). A lock is removed only when its PID is
// not alive, or is alive but its command line does not contain "rclone",
// "bisync" and workDir. A live bisync on this workdir, an unreadable or
// unparsable lock, an unreadable command line and any platform without a
// process check all leave the file alone.
//
// The caller MUST hold CloudFerry's own lock for this pair, so no run of ours
// is starting at the same time. Sync calls this before starting rclone.
func (r *Runner) ClearStaleLock(workDir string) (removed bool, err error) {
	locks, err := filepath.Glob(filepath.Join(globEscape(workDir), "*.lck"))
	if err != nil {
		return false, err
	}
	for _, lock := range locks {
		b, rerr := os.ReadFile(lock)
		if rerr != nil {
			continue
		}
		pid := lockPID(b)
		if pid <= 0 {
			continue
		}
		if pidAlive(pid) {
			cmdline, ok := pidCmdline(pid)
			if !ok || isBisyncOn(cmdline, workDir) {
				continue // live bisync, or cannot tell: leave it
			}
		}
		if rmErr := os.Remove(lock); rmErr == nil {
			removed = true
		} else if !errors.Is(rmErr, os.ErrNotExist) {
			err = rmErr
		}
	}
	return removed, err
}

// lockPID reads the PID of a bisync lock file. rclone 1.75.2 writes it as a
// JSON string ("PID":"341706"); a number is accepted too. 0 means unreadable.
func lockPID(b []byte) int {
	var info struct{ PID json.RawMessage }
	if json.Unmarshal(b, &info) != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(string(info.PID)), `"`))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func isBisyncOn(cmdline, workDir string) bool {
	return strings.Contains(cmdline, "rclone") && strings.Contains(cmdline, "bisync") && strings.Contains(cmdline, workDir)
}

func globEscape(p string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(p)
}

// RepairListings undoes the listing change of a run that failed with "Must
// run --resync to recover" (D-026): in workDir each *.lst-err is renamed back
// to *.lst (replacing it) and the matching *.lst-new is removed. Nothing else
// is touched and no *.lst is ever deleted except by being replaced with the
// older listing bisync itself set aside. Not a resync; deletes no user data.
// The caller holds the pair lock and must check RepairSupported first.
func (r *Runner) RepairListings(workDir string) error {
	errs, err := filepath.Glob(filepath.Join(globEscape(workDir), "*.lst-err"))
	if err != nil {
		return err
	}
	for _, e := range errs {
		base := strings.TrimSuffix(e, "-err")
		if err := fsutil.Replace(e, base); err != nil {
			return err
		}
		if err := os.Remove(base + "-new"); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// repairVersions are the rclone versions covered by an end-to-end test of
// RepairListings (D-026). Any other version is not repaired.
var repairVersions = map[string]bool{"v1.75.2": true}

// RepairSupported reports whether RepairListings is allowed for this version.
func RepairSupported(version string) bool { return repairVersions[version] }

// Version returns the first line of `rclone version`, cached after the first success.
func (r *Runner) Version(ctx context.Context) (string, error) {
	r.verMu.Lock()
	defer r.verMu.Unlock()
	if r.version != "" {
		return r.version, nil
	}
	if err := r.check(); err != nil {
		return "", permanent(err)
	}
	args := []string{"version"}
	if r.RcloneConfig != "" {
		args = append([]string{"--config", r.RcloneConfig}, args...)
	}
	cmd := exec.CommandContext(ctx, r.RclonePath, r.withKey(args)...)
	cmd.Env = buildEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	line, _, _ := strings.Cut(string(out), "\n")
	line = strings.TrimSpace(line)
	if f := strings.Fields(line); len(f) >= 2 && f[0] == "rclone" {
		line = f[1] // "rclone v1.75.2" -> "v1.75.2"
	}
	r.version = line
	return line, nil
}

// RepairSupported reports whether RepairListings is allowed for the rclone in use.
func (r *Runner) RepairSupported(ctx context.Context) bool {
	v, err := r.Version(ctx)
	return err == nil && RepairSupported(v)
}
