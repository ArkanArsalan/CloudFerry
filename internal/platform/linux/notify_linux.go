package linux

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"time"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

// Notifier shows notifications through the freedesktop notification service,
// by running gdbus (no shell, no extra dependency).
type Notifier struct {
	// Run executes a program with arguments; tests replace it.
	Run func(ctx context.Context, name string, args ...string) error
}

var _ platform.Notifier = (*Notifier)(nil)

// NewNotifier returns a Notifier that runs the real gdbus.
func NewNotifier() *Notifier {
	return &Notifier{Run: func(ctx context.Context, name string, args ...string) error {
		out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%s: %w: %s", name, err, string(out))
		}
		return nil
	}}
}

// notifyArgs is the gdbus argument list for one notification. Every value is
// a separate argv element: there is no shell, so nothing needs escaping.
func notifyArgs(title, body string, urgency platform.Urgency) []string {
	return []string{
		"call", "--session",
		"--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications",
		"--method", "org.freedesktop.Notifications.Notify",
		"CloudFerry", "0", "dialog-information", title, body,
		"[]", "{'urgency': <byte " + strconv.Itoa(int(urgency)) + ">}", "-1",
	}
}

// Notify sends the notification; it returns an error if gdbus is missing or
// there is no session bus.
func (n *Notifier) Notify(title, body string, urgency platform.Urgency) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return n.Run(ctx, "gdbus", notifyArgs(title, body, urgency)...)
}
