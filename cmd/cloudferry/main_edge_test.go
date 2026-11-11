package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunEdgeCases(t *testing.T) {
	long := strings.Repeat("x", 1<<20)
	tests := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"version with extra arg is rejected", []string{"version", "extra"}, 2, "", "unexpected argument"},
		{"version with unknown flag is rejected", []string{"version", "--bogus"}, 2, "", "flag provided but not defined"},
		{"version -h", []string{"version", "-h"}, 0, "Usage: cloudferry version", ""},
		{"unknown flag", []string{"--bogus"}, 2, "", "flag provided but not defined"},
		{"unknown flag before command", []string{"--bogus", "version"}, 2, "", "Usage: cloudferry"},
		{"-h", []string{"-h"}, 0, "Usage: cloudferry", ""},
		{"--help", []string{"--help"}, 0, "Usage: cloudferry", ""},
		{"help with junk", []string{"help", "junk", "--x"}, 2, "", "unexpected argument"},
		{"help with extra arg", []string{"help", "junk"}, 2, "", "unexpected argument"},
		{"empty string command", []string{""}, 2, "", `unknown command ""`},
		{"uppercase VERSION", []string{"VERSION"}, 2, "", `unknown command "VERSION"`},
		{"mixed case Help", []string{"Help"}, 2, "", `unknown command "Help"`},
		{"unicode command", []string{"версия"}, 2, "", "unknown command"},
		{"spaces in command", []string{"version "}, 2, "", `unknown command "version "`},
		{"space inside command", []string{"my cmd"}, 2, "", `unknown command "my cmd"`},
		{"double dash then version", []string{"--", "version"}, 0, "cloudferry dev\n", ""},
		{"very long argument", []string{long}, 2, "", "unknown command"},
		{"newline in command", []string{"ver\nsion"}, 2, "", "unknown command"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errb bytes.Buffer
			code := run(tt.args, &out, &errb)
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if tt.wantStdout == "" && out.Len() != 0 {
				t.Errorf("stdout = %q, want empty", out.String())
			}
			if !strings.Contains(out.String(), tt.wantStdout) {
				t.Errorf("stdout = %q, want %q", out.String(), tt.wantStdout)
			}
			if tt.wantStderr == "" && errb.Len() != 0 {
				t.Errorf("stderr = %q, want empty", errb.String())
			}
			if !strings.Contains(errb.String(), tt.wantStderr) {
				t.Errorf("stderr too short/mismatch (len %d), want %q", errb.Len(), tt.wantStderr)
			}
		})
	}
}

func TestVersionOverride(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "9.9.9-test"
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 || out.String() != "cloudferry 9.9.9-test\n" || errb.Len() != 0 {
		t.Errorf("got code=%d out=%q err=%q", code, out.String(), errb.String())
	}
}
