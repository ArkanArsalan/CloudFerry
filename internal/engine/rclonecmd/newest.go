package rclonecmd

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/fsutil"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// trashLosers finishes "newest version wins" (D-051, invariant I8) after a
// bisync run. rclone (--conflict-resolve newer --conflict-loser num) keeps the
// newer file under its own name and renames the older one to
// <name>.conflictN<ext> ON BOTH SIDES: when the older version was the cloud
// file, rclone has also downloaded it, so the local copy holds the loser's
// content whichever side lost. That local copy is moved into this run's trash
// directory under the original path (the layout --backup-dir1 uses, so
// "trash list" and "trash restore" see it). The renamed cloud copy is then removed in the same
// run (deleteCloudCopy); if that fails the next sync removes it.
//
// The loser is never removed before it is saved: until the move succeeds both
// copies exist, and the move itself never overwrites. Anything unexpected (no
// known winner = a tie, an unusual copy name, a missing local copy, a name
// already in the trash) leaves the conflict copy where it is, as plain
// keep-both would. Only a run that ended OK is processed.
func (r *Runner) trashLosers(req engine.Request, res *engine.Result) {
	// Only after a clean run: with two items of one name (DuplicateNames) no
	// cloud copy is removed, and both versions of a conflict stay.
	if req.KeepBoth || res.Outcome != engine.OK || res.TrashDir == "" {
		return
	}
	tr := trash.Trash{Root: req.TrashRoot}
	runID := filepath.Base(res.TrashDir)
	moved := map[string]bool{}
	var gone []string // cloud copies removed in this run
	for i, t := range res.Transfers {
		if t.Op != engine.OpConflict || t.Winner == "" || t.Copy == "" || !conflictCopyRe.MatchString(t.Copy) ||
			path.Dir(t.Copy) != path.Dir(t.Path) || !filepath.IsLocal(filepath.FromSlash(t.Copy)) {
			continue
		}
		src := filepath.Join(req.Local, filepath.FromSlash(t.Copy))
		fi, serr := os.Stat(src)
		if err := tr.Move(runID, t.Path, src); err != nil {
			continue
		}
		moved[t.Path] = true
		if serr == nil && r.deleteCloudCopy(req.Dest, t.Copy, fi.Size()) {
			gone = append(gone, t.Copy)
		}
		res.Transfers[i] = engine.Transfer{Op: engine.OpReplaced, Path: t.Path, Winner: t.Winner}
	}
	dropFromListings(req.WorkDir, gone)
	if len(moved) == 0 {
		return
	}
	kept := res.Conflicts[:0:0]
	for _, c := range res.Conflicts {
		if !moved[c] {
			kept = append(kept, c)
		}
	}
	res.Conflicts = kept
}

// deleteCloudCopy removes the renamed cloud copy (exactly <dest>/<copy>) right
// after the loser's content was saved in the trash, so the next sync does not
// see "many deletes" for a normal newest-wins result (I3/I8: only a copy whose
// size equals the trashed file is removed). bisync's prior listings still hold
// the copy; the next run then sees it gone on both sides, which is no change
// (checked against real rclone). Any failure leaves the copy for the next sync.
func (r *Runner) deleteCloudCopy(dest, copyRel string, size int64) bool {
	target := dest
	if !strings.HasSuffix(target, "/") && !strings.HasSuffix(target, ":") {
		target += "/"
	}
	target += copyRel
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	out, err := r.rcloneOut(ctx, "lsjson", target)
	if err != nil {
		return false
	}
	var ents []struct {
		Size  int64
		IsDir bool
	}
	if json.Unmarshal(out, &ents) != nil || len(ents) != 1 || ents[0].IsDir || ents[0].Size != size {
		return false
	}
	_, err = r.rcloneOut(ctx, "deletefile", target)
	return err == nil
}

// dropFromListings removes the given paths from bisync's two prior listings in
// workdir. Without this bisync counts every missing entry as a delete on Path1
// (the local side) even though it is gone on both sides, and the delete guard
// stops a normal newest-wins run (observed with real rclone). A listing that
// cannot be read, parsed or rewritten is left as it is: the worst case is a
// guard prompt, never a lost file.
func dropFromListings(workdir string, paths []string) {
	if len(paths) == 0 {
		return
	}
	drop := map[string]bool{}
	for _, p := range paths {
		drop[p] = true
	}
	for _, pat := range []string{"*.path1.lst", "*.path2.lst"} {
		files, _ := filepath.Glob(filepath.Join(fsutil.GlobEscape(workdir), pat))
		for _, f := range files {
			b, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			var out []string
			for _, line := range strings.SplitAfter(string(b), "\n") {
				if q := strings.IndexByte(line, '"'); strings.HasPrefix(line, "- ") && q > 0 {
					if name, err := strconv.Unquote(strings.TrimSpace(line[q:])); err == nil && drop[name] {
						continue
					}
				}
				out = append(out, line)
			}
			tmp := f + ".cf-tmp"
			if os.WriteFile(tmp, []byte(strings.Join(out, "")), 0o600) != nil || fsutil.Replace(tmp, f) != nil {
				os.Remove(tmp)
			}
		}
	}
}

func (r *Runner) rcloneOut(ctx context.Context, args ...string) ([]byte, error) {
	a := args
	if r.RcloneConfig != "" {
		a = append(a[:len(a):len(a)], "--config", r.RcloneConfig)
	}
	cmd := exec.CommandContext(ctx, r.RclonePath, r.withKey(a)...)
	cmd.Env = buildEnv(os.Environ())
	return cmd.Output()
}
