package rclonecmd

import (
	"fmt"
	"os"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// rclone does not see the hidden folder shortcuts of Windows
// (engine.ShortcutNames) but writes through them: a cloud folder of such a name
// lands in the shortcut's target and is deleted from the cloud by the next run.
// A link of a folder that holds one therefore leaves the names out, from its
// first link on (docs/specs/13-windows.md).

// leaveShortcutsOut adds the rules to the filters of a first link whose folder
// holds a shortcut, before anything is compared or copied.
func (r *Runner) leaveShortcutsOut(req engine.LinkRequest) error {
	if r.Shortcuts == nil {
		return nil
	}
	names, err := r.Shortcuts(req.Local)
	if err != nil || len(names) == 0 {
		return err
	}
	old, err := os.ReadFile(req.FiltersFile)
	if err != nil {
		return err
	}
	if engine.HasShortcutRules(old) {
		return nil
	}
	return writeFileAtomic(req.FiltersFile, engine.AddShortcutRules(old))
}

// checkMounts refuses a junction or mounted folder inside local, except the
// shortcuts that the filters of the link leave out.
func (r *Runner) checkMounts(local, filtersFile string) error {
	if r.InnerMounts == nil {
		return nil
	}
	mounts, err := r.InnerMounts(local)
	if err != nil {
		return fmt.Errorf("rclonecmd: reading mount table: %w", err)
	}
	if len(mounts) > 0 && r.Shortcuts != nil {
		filters, err := os.ReadFile(filtersFile)
		if err != nil {
			return err
		}
		if engine.HasShortcutRules(filters) {
			names, err := r.Shortcuts(local)
			if err != nil {
				return err
			}
			mounts = engine.WithoutShortcuts(mounts, local, names)
		}
	}
	if len(mounts) > 0 {
		return &engine.InnerMountError{Mounts: mounts}
	}
	return nil
}

// reportLeftOut names in res what the filters leave out because of a shortcut:
// nothing is skipped in silence.
func reportLeftOut(filtersFile string, res *engine.Result) {
	if b, err := os.ReadFile(filtersFile); err == nil && engine.HasShortcutRules(b) {
		res.Skipped = append(res.Skipped, engine.ShortcutNames()...)
	}
}
