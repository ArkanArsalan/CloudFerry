package linux

import (
	"context"
	"reflect"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/platform"
)

func TestNotifierArgv(t *testing.T) {
	var name string
	var args []string
	n := &Notifier{Run: func(_ context.Context, nm string, a ...string) error { name, args = nm, a; return nil }}
	title, body := `Title "q" $(x)`, "Body; rm -rf /\nline2"
	if err := n.Notify(title, body, platform.UrgencyCritical); err != nil {
		t.Fatal(err)
	}
	want := []string{"call", "--session", "--dest", "org.freedesktop.Notifications",
		"--object-path", "/org/freedesktop/Notifications",
		"--method", "org.freedesktop.Notifications.Notify",
		"CloudFerry", "0", "dialog-information", title, body, "[]", "{'urgency': <byte 2>}", "-1"}
	if name != "gdbus" || !reflect.DeepEqual(args, want) {
		t.Fatalf("got %s %q\nwant gdbus %q", name, args, want)
	}
}
