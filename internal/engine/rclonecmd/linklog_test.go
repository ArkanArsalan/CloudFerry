package rclonecmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/engine"
)

func TestLogKeepsTailWithoutStats(t *testing.T) {
	st := newLogState(nil)
	st.add(`{"level":"info","msg":"stats","stats":{"bytes":1}}`)
	for i := 0; i < engine.MaxLogLines+250; i++ {
		st.add(fmt.Sprintf("line %d", i))
	}
	if len(st.log) > engine.MaxLogLines || st.log[len(st.log)-1] != fmt.Sprintf("line %d", engine.MaxLogLines+249) {
		t.Fatalf("log len %d, last %q", len(st.log), st.log[len(st.log)-1])
	}
	for _, l := range st.log {
		if strings.Contains(l, `"stats"`) {
			t.Fatal("a progress line is in the log")
		}
	}
}

// The failed-* dir gets rclone's log even when rclone left no listing files.
func TestKeepFailedLinkStateWritesLog(t *testing.T) {
	w := t.TempDir()
	dir, err := keepFailedLinkState(engine.LinkRequest{WorkDir: w, FiltersFile: filepath.Join(t.TempDir(), "f")}, []string{"ERROR : x: permission denied"})
	if err != nil || dir == "" {
		t.Fatalf("%q %v", dir, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, engine.FailedLogName)); !strings.Contains(string(b), "permission denied") {
		t.Errorf("log: %q", b)
	}
	if d, err := keepFailedLinkState(engine.LinkRequest{WorkDir: t.TempDir(), FiltersFile: filepath.Join(t.TempDir(), "f")}, nil); d != "" || err != nil {
		t.Errorf("nothing to keep: %q %v", d, err)
	}
}
