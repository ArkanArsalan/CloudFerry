package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // substring; empty means stdout must be empty
		wantStderr string // substring; empty means stderr must be empty
	}{
		{"version", []string{"version"}, 0, "cloudferry dev", ""},
		{"help", []string{"help"}, 0, "Usage: cloudferry", ""},
		{"no args", nil, 2, "", "Usage: cloudferry"},
		{"unknown command", []string{"bogus"}, 2, "", "unknown command \"bogus\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(tt.args, &out, &errb)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			check := func(stream, got, want string) {
				if want == "" {
					if got != "" {
						t.Errorf("%s = %q, want empty", stream, got)
					}
				} else if !strings.Contains(got, want) {
					t.Errorf("%s = %q, want it to contain %q", stream, got, want)
				}
			}
			check("stdout", out.String(), tt.wantStdout)
			check("stderr", errb.String(), tt.wantStderr)
		})
	}
}
