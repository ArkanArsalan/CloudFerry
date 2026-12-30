//go:build !windows

package bridge

import (
	"fmt"
	"os/exec"
)

// openTarget runs xdg-open without a shell and does not wait for it.
func openTarget(target string) error {
	cmd := exec.Command("xdg-open", target)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot open it: %w", err)
	}
	go cmd.Wait()
	return nil
}
