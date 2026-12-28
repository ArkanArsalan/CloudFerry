package rclonecmd

// One-off file work of the Cloud tab (FR-45): list a tree and copy with
// progress. Every call is started by the user; none of them is a sync.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Transfer is the progress of one Copy call.
type Transfer struct {
	Bytes   int64
	Files   int
	Current string
}

// ListTree lists every file and folder below dest, read-only. Entry.Name is the
// slash path relative to dest. A dest that does not exist gives ErrNotFound.
// extra are as for ListEntries.
func (r *Runner) ListTree(ctx context.Context, dest string, extra ...string) ([]Entry, error) {
	return r.list(ctx, dest, append([]string{"-R"}, extra...)...)
}

// CopyOpts says how Copy treats the destination.
type CopyOpts struct {
	Dir bool // src is a folder
	// Immutable refuses to change a file that exists at the destination (uploads
	// and cloud copies). Without it (downloads to a fresh local path) rclone
	// writes straight into dst, so a stopped call leaves no file of its own.
	Immutable bool
	// Replace overwrites a cloud file (an edited copy going back).
	Replace bool
}

// Copy copies the file or folder src to the path dst; one side may be local.
// CloudFerry's own marker files are never copied.
func (r *Runner) Copy(ctx context.Context, src, dst string, o CopyOpts, onProgress func(Transfer)) error {
	if err := r.check(); err != nil {
		return err
	}
	for _, p := range []string{src, dst} {
		if p == "" || strings.HasPrefix(p, "-") {
			return fmt.Errorf("rclonecmd: invalid path %q", p)
		}
	}
	cmd := "copyto"
	if o.Dir {
		cmd = "copy"
	}
	args := []string{cmd, src, dst, "--use-json-log", "--stats", "500ms", "--stats-log-level", "NOTICE"}
	if o.Dir {
		args = append(args, "--create-empty-src-dirs", "--exclude", ".cloudferry-*", "--exclude", ".cloudferry-*/**")
	}
	switch {
	case o.Immutable:
		args = append(args, "--immutable")
	case o.Replace: // not --inplace: a stopped upload must not cut the file short
		args = append(args, "--ignore-times")
	default:
		args = append(args, "--inplace", "--ignore-times")
	}
	var onErr func(string)
	if onProgress != nil {
		onErr = func(line string) {
			if t, ok := parseTransfer(line); ok {
				onProgress(t)
			}
		}
	}
	_, errOut, exit, err := r.rcloneTap(ctx, nil, onErr, args...)
	if err != nil {
		return err
	}
	if exit != 0 {
		return signInOr(exit, errOut, fmt.Errorf("rclonecmd: copying failed (exit %d): %s", exit, errorLines(errOut)))
	}
	return nil
}

// parseTransfer reads the stats of one line of rclone's JSON log.
func parseTransfer(line string) (Transfer, bool) {
	var l struct {
		Stats *struct {
			Bytes        int64
			Transfers    int
			Transferring []struct{ Name string }
		}
	}
	if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &l) != nil || l.Stats == nil {
		return Transfer{}, false
	}
	t := Transfer{Bytes: l.Stats.Bytes, Files: l.Stats.Transfers}
	if len(l.Stats.Transferring) > 0 {
		t.Current = l.Stats.Transferring[0].Name
	}
	return t, true
}

// errorLines is the last few error lines of a JSON log.
func errorLines(stderr string) string {
	var out []string
	for _, line := range strings.Split(stderr, "\n") {
		plain, _ := parseLogLine(line)
		if plain = strings.TrimSpace(plain); plain != "" && !strings.HasPrefix(plain, "INFO") && !strings.HasPrefix(plain, "NOTICE") {
			out = append(out, plain)
		}
	}
	return strings.Join(out[max(0, len(out)-3):], " | ")
}

// RemoteType is the backend type of a configured remote ("" if there is none).
// It reads names and types only, never the config's settings.
func (r *Runner) RemoteType(ctx context.Context, name string) (string, error) {
	if err := r.check(); err != nil {
		return "", err
	}
	out, errOut, exit, err := r.rcloneRun(ctx, "listremotes", "--long")
	if err != nil {
		return "", err
	}
	if exit != 0 {
		return "", fmt.Errorf("rclonecmd: listing the remotes failed (exit %d): %s", exit, strings.TrimSpace(errOut))
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) >= 2 && f[0] == name+":" {
			return f[1], nil
		}
	}
	return "", nil
}

// MoveFile renames or moves one file on the same remote. Unless caseOnly (only
// the capitals of the name change) an existing destination is never replaced.
func (r *Runner) MoveFile(ctx context.Context, src, dst string, caseOnly bool) error {
	args := []string{"moveto", src, dst, "--retries", "1"}
	if !caseOnly {
		args = append(args, "--ignore-existing")
	}
	return r.change(ctx, "moving the file", []string{src, dst}, args)
}

// DeleteFile moves one cloud file to the cloud's recycle bin.
// flags are the provider's DeleteArgs.
func (r *Runner) DeleteFile(ctx context.Context, path string, flags ...string) error {
	return r.change(ctx, "deleting the file", []string{path}, append([]string{"deletefile", path}, flags...))
}

// DeleteDir moves a cloud folder and its contents to the cloud's recycle bin.
func (r *Runner) DeleteDir(ctx context.Context, path string, flags ...string) error {
	return r.change(ctx, "deleting the folder", []string{path}, append([]string{"purge", path}, flags...))
}

// change runs one rclone command on "remote:path" targets; the root of a
// remote is never a target.
func (r *Runner) change(ctx context.Context, what string, targets, args []string) error {
	if err := r.check(); err != nil {
		return err
	}
	for _, t := range targets {
		remote, p, ok := strings.Cut(t, ":")
		if !ok || remote == "" || strings.HasPrefix(t, "-") || strings.Trim(p, "/.") == "" {
			return fmt.Errorf("rclonecmd: invalid path %q", t)
		}
	}
	_, errOut, exit, err := r.rcloneRun(ctx, args...)
	if err != nil {
		return err
	}
	if exit != 0 {
		return signInOr(exit, errOut, fmt.Errorf("rclonecmd: %s failed (exit %d): %s", what, exit, strings.TrimSpace(errOut)))
	}
	return nil
}
