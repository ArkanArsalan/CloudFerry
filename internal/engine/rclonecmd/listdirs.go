package rclonecmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// ErrNotFound is returned by ListEntries when the folder does not exist.
var ErrNotFound = errors.New("rclonecmd: folder not found")

// Entry is one file or folder of a cloud listing.
type Entry struct {
	Name    string
	IsDir   bool
	Size    int64 // -1 when the cloud does not say (folders)
	ModTime time.Time
}

// ListEntries lists the files and folders directly in dest ("remote:path"),
// one level only, read-only (rclone lsjson, never -R). A folder that does not
// exist gives ErrNotFound. Nothing is downloaded or changed. extra are flags of
// the backend that change what is listed.
func (r *Runner) ListEntries(ctx context.Context, dest string, extra ...string) ([]Entry, error) {
	return r.list(ctx, dest, extra...)
}

// list runs rclone lsjson; extra "-R" makes it recursive.
func (r *Runner) list(ctx context.Context, dest string, extra ...string) ([]Entry, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	if dest == "" || strings.HasPrefix(dest, "-") {
		return nil, fmt.Errorf("rclonecmd: invalid destination %q", dest)
	}
	out, errOut, exit, err := r.rcloneRun(ctx, append([]string{"lsjson", "--no-mimetype", dest}, extra...)...)
	if err != nil {
		return nil, err
	}
	switch exit {
	case 0:
	case 3: // directory not found
		return nil, ErrNotFound
	default:
		return nil, signInOr(exit, errOut, fmt.Errorf("rclonecmd: listing the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	return decodeListing(out, slices.Contains(extra, "-R"))
}

// decodeListing reads the output of lsjson. The entries of a recursive listing
// are named by their path.
func decodeListing(out string, recursive bool) ([]Entry, error) {
	var raw []struct {
		Path    string
		Name    string
		Size    int64
		ModTime string
		IsDir   bool
	}
	if err := json.Unmarshal([]byte(out), &raw); err != nil {
		return nil, fmt.Errorf("rclonecmd: unreadable listing: %w", err)
	}
	list := make([]Entry, 0, len(raw))
	for _, e := range raw {
		t, _ := time.Parse(time.RFC3339Nano, e.ModTime)
		if recursive {
			e.Name = e.Path
		}
		list = append(list, Entry{Name: e.Name, IsDir: e.IsDir, Size: e.Size, ModTime: t})
	}
	return list, nil
}

// listError is a failed listing that knows the outcome a run would have had.
type listError struct {
	error
	outcome engine.Outcome
}

func (e *listError) Unwrap() error { return e.error }

// RunOutcome is the outcome of a run that failed as this listing did.
func (e *listError) RunOutcome() engine.Outcome { return e.outcome }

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
		err := signInOr(exit, errOut, fmt.Errorf("rclonecmd: listing the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
		return nil, &listError{err, listStop(exit, errOut).Outcome}
	}
	var names []string
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSuffix(strings.TrimRight(line, "\r"), "/"); name != "" {
			names = append(names, name)
		}
	}
	return names, nil
}

// DirSize returns the total size in bytes of the files in dest (read-only).
func (r *Runner) DirSize(ctx context.Context, dest string) (int64, error) {
	if err := r.check(); err != nil {
		return 0, err
	}
	if dest == "" || strings.HasPrefix(dest, "-") {
		return 0, fmt.Errorf("rclonecmd: invalid destination %q", dest)
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "size", "--json", dest)
	if err != nil {
		return 0, err
	}
	if exit != 0 {
		return 0, signInOr(exit, errOut, fmt.Errorf("rclonecmd: counting the cloud folder failed (exit %d): %s", exit, strings.TrimSpace(errOut)))
	}
	var v struct{ Bytes int64 }
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		return 0, err
	}
	return v.Bytes, nil
}
