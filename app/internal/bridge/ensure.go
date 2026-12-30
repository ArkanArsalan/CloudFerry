//go:build !windows

package bridge

import (
	"context"
	"log"
	"os/exec"
	"time"
)

// Runner runs a command without a shell; tests replace it.
type Runner func(ctx context.Context, name string, args ...string) error

// ExecRunner is the real Runner.
func ExecRunner(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run()
}

// EnsureDaemon pings the daemon once and, if nobody answers, asks the per-user
// systemd unit that the package installs to start (once, 10 s limit). Errors
// are only logged: without the unit the "not running" screen stays. It never
// installs a unit or starts the daemon any other way.
func EnsureDaemon(s *Service, run Runner) {
	if _, err := s.client.Status(); err == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := run(ctx, "systemctl", "--user", "start", "cloudferry.service"); err != nil {
		log.Printf("could not start cloudferry.service: %v", err)
	}
}
