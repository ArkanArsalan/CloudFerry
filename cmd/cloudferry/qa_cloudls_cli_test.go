package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
)

// SAFETY: temp HOME/XDG dirs only; no rclone and no daemon is started.
func TestCloudLsCLIPairSelection(t *testing.T) {
	e := newTestEnv(t)
	runCLI := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(args, &out, &errb)
		return code, out.String(), errb.String()
	}
	// one pair: it is picked; with no daemon running the answer says so (exit 1)
	code, _, stderr := runCLI("cloud", "ls", "--config", e.cfg)
	if code != 1 || !strings.Contains(stderr, "not running") {
		t.Fatalf("one pair, no daemon: code=%d stderr=%q", code, stderr)
	}
	// unknown subcommand
	if code, _, _ := runCLI("cloud", "rm", "--config", e.cfg); code != 2 {
		t.Fatalf("cloud rm should be a usage error, got %d", code)
	}
	// two pairs: --pair is required
	body := fmt.Sprintf("[daemon]\nrclone_config = %q\n\n", e.rc)
	for _, n := range []string{"a", "b"} {
		body += fmt.Sprintf("[[pair]]\nname = %q\nlocal = %q\nprovider = \"icloud\"\nremote = \"testremote\"\nremote_path = %q\n\n", n, e.local+"/"+n, "CF"+n)
	}
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = runCLI("cloud", "ls", "--config", e.cfg)
	if code != 2 || !strings.Contains(stderr, "--pair") {
		t.Fatalf("two pairs without --pair: code=%d stderr=%q", code, stderr)
	}
	code, _, stderr = runCLI("cloud", "ls", "--config", e.cfg, "--pair", "nope")
	if code != 1 {
		t.Fatalf("unknown pair: code=%d stderr=%q", code, stderr)
	}
}
