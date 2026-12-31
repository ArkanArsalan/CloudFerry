package bridge

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The line in app.log proves that the window's page runs (the Windows smoke test
// looks for it): only the page calls GetStatus.
func TestPageIsLoggedOnce(t *testing.T) {
	var out bytes.Buffer
	log.SetOutput(&out)
	defer log.SetOutput(os.Stderr)
	s := New(filepath.Join(t.TempDir(), "none.sock"), &rec{})
	for range 3 {
		_, _ = s.GetStatus()
	}
	if got := strings.Count(out.String(), pageRuns); got != 1 {
		t.Errorf("%d lines in %q", got, out.String())
	}
}
