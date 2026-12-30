package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A compaction stopped at any of its steps still keeps every other writer out,
// and a crash there leaves a journal with every entry.
func TestCrashInsideCompaction(t *testing.T) {
	for _, step := range compactSteps {
		t.Run(step, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "j", "p.jsonl")
			c := startChild(t, "crash", "JQ_PATH="+p, "JQ_STEP="+step)
			t.Cleanup(func() { c.cmd.Process.Kill() }) // only the child of this test
			c.waitLine(t, "at "+step)
			if j, err := Open(p); !errors.Is(err, ErrLocked) {
				if err == nil {
					j.Close()
				}
				t.Fatalf("second writer during the compaction: %v", err)
			}
			c.kill()
			j := openT(t, p)
			defer j.Close()
			if j.Damaged() || j.PendingCount() != 50 || j.Mark() != 50 {
				t.Fatalf("damaged=%v pending=%d mark=%d", j.Damaged(), j.PendingCount(), j.Mark())
			}
			if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
				t.Errorf("a half done compaction is left: %v", err)
			}
		})
	}
}
