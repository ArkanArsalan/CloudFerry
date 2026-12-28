package rclonecmd

import (
	"context"
	"path/filepath"
	"strings"
)

// Two folders of one name (Google Drive). The run of a folder cannot see its
// sibling, and rclone works in one of the two without saying so, so these are
// looked for from above.

// TwinName is the reason to stop for a folder that dest lists twice, "" if the
// cloud of dest cannot hold two of one name.
func (r *Runner) TwinName(dest, name string) string {
	place := r.duplicatePlace(dest)
	if place == "" {
		return ""
	}
	return DuplicateNamesMessage(name, place, false)
}

// TwinPath is the reason to stop for a "remote:path" dest of which any part
// exists twice, "" if none does. It lists one level per part, from the top of
// the remote, and nothing for a cloud that cannot hold two of one name.
func (r *Runner) TwinPath(ctx context.Context, dest string) (string, error) {
	place := r.duplicatePlace(dest)
	remote, rel, ok := strings.Cut(dest, ":")
	if place == "" || !ok || filepath.IsAbs(dest) {
		return "", nil
	}
	parent := remote + ":"
	if strings.HasPrefix(rel, "/") {
		parent += "/"
	}
	var walked []string
	for _, part := range strings.Split(rel, "/") {
		if part == "" {
			continue
		}
		names, err := r.ListDirs(ctx, parent)
		// The cloud behind a remote of the user's own is not known and may not
		// allow listing that high: that part stays unchecked.
		if err != nil && place != anyCloudFolder {
			return "", err
		}
		walked = append(walked, part)
		n := 0
		for _, name := range names {
			if name == part {
				n++
			}
		}
		if n > 1 {
			return r.TwinName(dest, strings.Join(walked, "/")), nil
		}
		if len(walked) > 1 {
			parent += "/"
		}
		parent += part
	}
	return "", nil
}
