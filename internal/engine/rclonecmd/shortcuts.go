package rclonecmd

import (
	"bytes"
	"fmt"
	"os"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// rclone does not see the hidden folder shortcuts of Windows but writes through
// them: a cloud folder of such a name lands in the shortcut's target and is
// deleted from the cloud by the next run. A link of a folder that holds some
// therefore leaves their names out (engine.SetShortcutRules), from its first
// link on (docs/specs/13-windows.md).

// leaveShortcutsOut lists the shortcuts that are in the folder now at the start
// of the filters of a first link, before anything is compared or copied.
func (r *Runner) leaveShortcutsOut(req engine.LinkRequest) error {
	if r.Shortcuts == nil {
		return nil
	}
	names, err := r.Shortcuts(req.Local)
	if err != nil {
		return err
	}
	old, err := os.ReadFile(req.FiltersFile)
	if err != nil {
		return err
	}
	if content := engine.SetShortcutRules(old, names); !bytes.Equal(content, old) {
		return writeFileAtomic(req.FiltersFile, content)
	}
	return nil
}

// checkMounts refuses a junction or mounted folder inside local, except the
// shortcuts that are there now and that the filters of the link leave out.
func (r *Runner) checkMounts(local, filtersFile string) error {
	if r.InnerMounts == nil {
		return nil
	}
	mounts, err := r.InnerMounts(local)
	if err != nil {
		return fmt.Errorf("rclonecmd: reading mount table: %w", err)
	}
	var later []string
	if len(mounts) > 0 && r.Shortcuts != nil {
		filters, err := os.ReadFile(filtersFile)
		if err != nil {
			return err
		}
		found, err := r.Shortcuts(local)
		if err != nil {
			return err
		}
		mounts = engine.WithoutShortcuts(mounts, local, found, engine.ShortcutRuleNames(filters))
		later = engine.ShortcutsAmong(mounts, local, found)
	}
	if len(mounts) > 0 {
		return &engine.InnerMountError{Mounts: mounts, Later: later}
	}
	return nil
}

// reportLeftOut names in res what the filters leave out because of a shortcut:
// nothing is skipped in silence.
func reportLeftOut(filtersFile string, res *engine.Result) {
	if b, err := os.ReadFile(filtersFile); err == nil {
		res.Skipped = append(res.Skipped, engine.ShortcutRuleNames(b)...)
	}
}
