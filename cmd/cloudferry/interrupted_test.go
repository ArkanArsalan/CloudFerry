package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The Windows setup leaves update.pending beside the programs when it was cut
// off. "cloudferry run" then refuses, whoever starts it.
func TestRunRefusesWhileTheSetupIsCutOff(t *testing.T) {
	e := newTestEnv(t)
	dir := t.TempDir()
	if err := refuseCutOff(dir); err != nil {
		t.Fatalf("without the marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "update.pending"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := mayRun
	mayRun = func() error { return refuseCutOff(dir) }
	t.Cleanup(func() { mayRun = old })

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // a daemon that starts all the same ends at once
	var out, errb strings.Builder
	code := runDaemon(ctx, []string{"--config", e.cfg}, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "was interrupted, so syncing is stopped until the setup has run again") {
		t.Fatalf("exit %d: %s%s", code, out.String(), errb.String())
	}
}
