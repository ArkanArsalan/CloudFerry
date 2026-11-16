package rclonecmd

import (
	"path"
	"path/filepath"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
	"github.com/ArkanArsalan/CloudFerry/internal/trash"
)

// trashLosers finishes "newest version wins" (D-051, invariant I8) after a
// bisync run. rclone (--conflict-resolve newer --conflict-loser num) keeps the
// newer file under its own name and renames the older one to
// <name>.conflictN<ext> ON BOTH SIDES: when the older version was the cloud
// file, rclone has also downloaded it, so the local copy holds the loser's
// content whichever side lost. That local copy is moved into this run's trash
// directory under the original path (the layout --backup-dir1 uses, so
// "trash list" and "trash restore" see it). The next sync then sees the renamed
// copy as deleted here and removes the cloud copy.
//
// The loser is never removed before it is saved: until the move succeeds both
// copies exist, and the move itself never overwrites. Anything unexpected (no
// known winner = a tie, an unusual copy name, a missing local copy, a name
// already in the trash) leaves the conflict copy where it is, as plain
// keep-both would. Only a run that ended OK is processed.
func trashLosers(req engine.Request, res *engine.Result) {
	if req.KeepBoth || res.Outcome != engine.OK || res.TrashDir == "" {
		return
	}
	tr := trash.Trash{Root: req.TrashRoot}
	runID := filepath.Base(res.TrashDir)
	moved := map[string]bool{}
	for i, t := range res.Transfers {
		if t.Op != engine.OpConflict || t.Winner == "" || t.Copy == "" || !conflictCopyRe.MatchString(t.Copy) ||
			path.Dir(t.Copy) != path.Dir(t.Path) || !filepath.IsLocal(filepath.FromSlash(t.Copy)) {
			continue
		}
		src := filepath.Join(req.Local, filepath.FromSlash(t.Copy))
		if err := tr.Move(runID, t.Path, src); err != nil {
			continue
		}
		moved[t.Path] = true
		res.Transfers[i] = engine.Transfer{Op: engine.OpReplaced, Path: t.Path, Winner: t.Winner}
	}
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
