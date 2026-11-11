package main

import (
	"bytes"
	"strings"
	"testing"
)

// TestRunStreamsAndExitCodes pins D-020: help the user asked for goes to
// stdout with exit 0 and nothing on stderr; every error goes to stderr with
// exit 2 and nothing on stdout. A command is never silent on both streams.
func TestRunStreamsAndExitCodes(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string // exact; "" means must be empty
		wantStderr string // substring; "" means must be empty
	}{
		{"version", []string{"version"}, 0, "cloudferry dev\n", ""},
		{"version extra", []string{"version", "extra"}, 2, "", `cloudferry version: unexpected argument "extra"`},
		{"version --bogus", []string{"version", "--bogus"}, 2, "", "-bogus"},
		{"version -h", []string{"version", "-h"}, 0, "Usage: cloudferry version\n", ""},
		{"version --help", []string{"version", "--help"}, 0, "Usage: cloudferry version\n", ""},
		{"version -- extra", []string{"version", "--", "extra"}, 2, "", `cloudferry version: unexpected argument "extra"`},
		{"version --", []string{"version", "--"}, 0, "cloudferry dev\n", ""},
		{"help", []string{"help"}, 0, usageText, ""},
		{"help junk", []string{"help", "junk"}, 2, "", `cloudferry help: unexpected argument "junk"`},
		{"help --bogus", []string{"help", "--bogus"}, 2, "", "-bogus"},
		{"help -h", []string{"help", "-h"}, 0, "Usage: cloudferry help\n", ""},
		{"-h", []string{"-h"}, 0, usageText, ""},
		{"--help", []string{"--help"}, 0, usageText, ""},
		{"-h version", []string{"-h", "version"}, 0, usageText, ""},
		{"--bogus", []string{"--bogus"}, 2, "", "-bogus"},
		{"--bogus version", []string{"--bogus", "version"}, 2, "", "-bogus"},
		{"-- version", []string{"--", "version"}, 0, "cloudferry dev\n", ""},
		{"-- only", []string{"--"}, 2, "", usageText},
		{"no args", nil, 2, "", usageText},
		{"bogus", []string{"bogus"}, 2, "", `unknown command "bogus"`},
		{"bogus -h", []string{"bogus", "-h"}, 2, "", `unknown command "bogus"`},
		{"empty string", []string{""}, 2, "", `unknown command ""`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(tt.args, &out, &errb)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if out.String() != tt.wantStdout {
				t.Errorf("stdout = %q, want exactly %q", out.String(), tt.wantStdout)
			}
			if tt.wantStderr == "" {
				if errb.Len() != 0 {
					t.Errorf("stderr = %q, want empty", errb.String())
				}
			} else if !strings.Contains(errb.String(), tt.wantStderr) {
				t.Errorf("stderr = %q, want it to contain %q", errb.String(), tt.wantStderr)
			}
			if out.Len() != 0 && errb.Len() != 0 {
				t.Errorf("output on both streams: stdout=%q stderr=%q", out.String(), errb.String())
			}
			if out.Len() == 0 && errb.Len() == 0 {
				t.Errorf("no output on either stream")
			}
		})
	}
}

// Item 3 of D-020 usability: an error from a subcommand must name the command.
func TestSubcommandErrorsNameTheCommand(t *testing.T) {
	for _, args := range [][]string{{"version", "--bogus"}, {"help", "--bogus"}} {
		var out, errb bytes.Buffer
		run(args, &out, &errb)
		if !strings.Contains(errb.String(), args[0]) {
			t.Errorf("%v: stderr %q does not name the command %q", args, errb.String(), args[0])
		}
	}
}
