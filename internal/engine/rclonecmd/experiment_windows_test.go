package rclonecmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/ArkanArsalan/CloudFerry/internal/testutil"
)

// Experiment, removed by the next commit: would spelling rules in the link of a
// plain folder lose an edit made here during the link?
func TestWindowsExperimentLinkRulesInAPlainFolder(t *testing.T) {
	for _, rules := range []bool{false, true} {
		t.Run(fmt.Sprintf("rules=%v", rules), func(t *testing.T) {
			experimentLinkRules = rules
			t.Cleanup(func() { experimentLinkRules = false })
			e := newWinNames(t)
			e.dest = ":local,case_sensitive=true:" + e.cloud
			put(t, e.local, "a.txt")
			others(e, 8)
			e.mirror()
			p := e.preview()
			dir := t.TempDir()
			b, err := json.Marshal(renaming{Rclone: e.exe, From: filepath.Join(e.local, "a.txt"),
				To: filepath.Join(e.local, "A.txt"), Content: "EDITED DURING THE LINK"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "renaming.json"), b, 0o600); err != nil {
				t.Fatal(err)
			}
			e.r.RclonePath = testutil.SelfAs(t, dir, "renaming")
			res := e.apply(p)
			t.Logf("%v %q", res.Outcome, res.Message)
			t.Logf("local %v\ncloud %v\ntrash %v", listTree(t, e.local), listTree(t, e.cloud), listTree(t, e.trash))
			t.Fail() // print the logs
		})
	}
}
