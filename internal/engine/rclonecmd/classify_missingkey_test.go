package rclonecmd

import (
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

// Issue #4, spec docs/specs/4-missing-keyring-key.md, test 2.
// Names assumed from the spec: engine.KeyMissing, KeyMissingMessage, and the
// marker text printed by the password command.

const keyMissingMarker = "cloudferry: rclone config key missing (keyring works)"

func TestClassifyKeyMissingVersusKeyUnavailable(t *testing.T) {
	cases := []struct {
		name  string
		lines []string
		want  engine.Outcome
	}{
		{"marker from the password command", []string{
			lvl("error", "Failed to load config file: password command failed: exit status 1"),
			lvl("error", keyMissingMarker)}, engine.KeyMissing},
		{"marker as plain text, listed before the generic line", []string{
			keyMissingMarker, "CRITICAL: Failed to load config file \"/c\": password command failed: exit status 1"}, engine.KeyMissing},
		{"secret not found without the marker", []string{
			lvl("error", "Failed to load config file: password command failed: exit status 1"),
			lvl("error", "cloudferry: cannot read the rclone config key: secret not found")}, engine.KeyUnavailable},
		{"locked keyring text", []string{
			lvl("error", "Failed to load config file: password command failed: exit status 1"),
			lvl("error", "cloudferry: cannot read the rclone config key: secret service unavailable: locked")}, engine.KeyUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newLogState(nil)
			for _, l := range c.lines {
				st.add(l)
			}
			got, msg := classify(1, false, st)
			if got != c.want {
				t.Fatalf("got %v (%s), want %v", got, msg, c.want)
			}
			if c.want == engine.KeyMissing && msg != KeyMissingMessage {
				t.Fatalf("message %q, want KeyMissingMessage", msg)
			}
			if c.want == engine.KeyUnavailable && msg != KeyUnavailableMessage {
				t.Fatalf("message %q, want KeyUnavailableMessage", msg)
			}
		})
	}
	if engine.KeyMissing.String() != "KeyMissing" {
		t.Fatalf("outcome name %q", engine.KeyMissing.String())
	}
}
