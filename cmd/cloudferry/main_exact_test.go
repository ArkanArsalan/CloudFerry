package main

import (
	"bytes"
	"testing"
)

// TestFlagErrorStderrExact pins the exact stderr of flag errors so a
// duplicated or stray line (for example the FlagSet printing its own copy)
// is caught.
func TestFlagErrorStderrExact(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{"version --bogus", []string{"version", "--bogus"}, "cloudferry version: flag provided but not defined: -bogus\n"},
		{"help --bogus", []string{"help", "--bogus"}, "cloudferry help: flag provided but not defined: -bogus\n"},
		{"version -x -y reports first only", []string{"version", "-x", "-y"}, "cloudferry version: flag provided but not defined: -x\n"},
		{"--bogus", []string{"--bogus"}, "cloudferry: flag provided but not defined: -bogus\n\n" + usageText},
		{"--bogus version", []string{"--bogus", "version"}, "cloudferry: flag provided but not defined: -bogus\n\n" + usageText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := run(tt.args, &out, &errb); code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
			if out.Len() != 0 {
				t.Errorf("stdout = %q, want empty", out.String())
			}
			if errb.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want exactly %q", errb.String(), tt.wantStderr)
			}
		})
	}
}
